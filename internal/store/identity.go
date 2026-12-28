package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// ErrRegistrationClosed is returned by CreateFirstUser once an account exists.
var ErrRegistrationClosed = errors.New("registration is closed")

// maxUsernameLength bounds usernames derived from an identity provider;
// maxEmailLength is the longest address SMTP allows.
const (
	maxUsernameLength = 64
	maxEmailLength    = 254
)

// migrateIdentitySchema adds the table that links accounts to identities at
// an external sign-in provider. An identity is the provider's issuer plus
// its subject: the one pair a provider promises never to reuse, unlike a
// username or an email address. Every step is idempotent.
func migrateIdentitySchema(db *sql.DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS user_identities (
			issuer TEXT NOT NULL,
			subject TEXT NOT NULL,
			owner TEXT NOT NULL,
			created TEXT NOT NULL,
			PRIMARY KEY (issuer, subject),
			FOREIGN KEY(owner) REFERENCES users(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_user_identities_owner ON user_identities(owner)`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			return err
		}
	}
	return nil
}

// insertUser adds an account and returns its ID. The first account becomes
// the admin; everyone after it is a plain user. One statement keeps that
// check and the insert atomic. With onlyIfEmpty the insert is skipped, and
// ErrRegistrationClosed returned, when an account already exists.
func insertUser(db execer, username, email, passwordHash string, onlyIfEmpty bool) (string, error) {
	id, err := GenerateID()
	if err != nil {
		return "", err
	}
	tokenKey, err := GenerateTokenKey()
	if err != nil {
		return "", err
	}
	now := nowString()
	query := `INSERT INTO users(avatar, created, email, emailVisibility, id, lastLoginAlertSentAt, lastResetSentAt, lastVerificationSentAt, name, passwordHash, tokenKey, updated, username, verified, role)
		SELECT '', ?, ?, false, ?, '', '', '', '', ?, ?, ?, ?, false, CASE WHEN EXISTS(SELECT 1 FROM users) THEN ? ELSE ? END`
	if onlyIfEmpty {
		query += ` WHERE NOT EXISTS(SELECT 1 FROM users)`
	}
	result, err := db.Exec(query, now, email, id, passwordHash, tokenKey, now, username, RoleUser, RoleAdmin)
	if err != nil {
		return "", err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return "", ErrRegistrationClosed
	}
	return id, nil
}

// CreateFirstUser creates an account only while there are none, so an
// installation with registration closed can still be given its first
// (admin) account. It returns ErrRegistrationClosed once any account exists.
func (s *Store) CreateFirstUser(username, email, passwordHash string) (*User, error) {
	id, err := insertUser(s.DB, username, email, passwordHash, true)
	if err != nil {
		return nil, err
	}
	return s.GetUserByID(id)
}

// GetUserByExternalIdentity returns the account linked to subject at issuer,
// or ErrNotFound.
func (s *Store) GetUserByExternalIdentity(issuer, subject string) (*User, error) {
	var owner string
	if err := s.DB.QueryRow(`SELECT owner FROM user_identities WHERE issuer = ? AND subject = ?`, issuer, subject).Scan(&owner); err != nil {
		return nil, err
	}
	return s.GetUserByID(owner)
}

// CreateUserForIdentity creates an account for someone signing in through an
// external provider for the first time and links it to that identity.
//
// The account has no password hash, so it can never be signed in to with a
// password. The preferred username is tidied and, if taken, numbered; the
// email is kept only when no other account has it, so signing in through a
// provider can never shadow or take over an existing account.
func (s *Store) CreateUserForIdentity(ctx context.Context, issuer, subject, preferredUsername, email string) (*User, error) {
	if issuer == "" || subject == "" {
		return nil, errors.New("issuer and subject are required")
	}
	base := SanitizeUsername(preferredUsername)
	if email = strings.TrimSpace(email); len(email) > maxEmailLength {
		email = ""
	}
	var id string
	err := s.Transaction(ctx, func(tx *sql.Tx) error {
		username, err := freeUsername(tx, base)
		if err != nil {
			return err
		}
		if email != "" {
			var taken bool
			if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM users WHERE lower(email) = lower(?) OR lower(username) = lower(?))`, email, email).Scan(&taken); err != nil {
				return err
			}
			if taken {
				email = ""
			}
		}
		if id, err = insertUser(tx, username, email, "", false); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO user_identities(issuer, subject, owner, created) VALUES(?, ?, ?, ?)`, issuer, subject, id, nowString())
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.GetUserByID(id)
}

// freeUsername returns base, or base with the lowest free number appended.
// A candidate is skipped when it matches another account's username or
// email regardless of case: sign-in looks accounts up by either, and "ROOT"
// beside "root" would pass for the admin. If the first thousand are all
// taken, a random suffix is used rather than refusing the person.
func freeUsername(tx *sql.Tx, base string) (string, error) {
	taken := func(candidate string) (bool, error) {
		var exists bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM users WHERE lower(username) = lower(?) OR lower(email) = lower(?))`, candidate, candidate).Scan(&exists)
		return exists, err
	}
	numbered := func(suffix string) string {
		return truncateRunes(base, maxUsernameLength-len(suffix)) + suffix
	}
	for n := 1; n <= 1000; n++ {
		candidate := base
		if n > 1 {
			candidate = numbered(fmt.Sprintf("-%d", n))
		}
		used, err := taken(candidate)
		if err != nil {
			return "", err
		}
		if !used {
			return candidate, nil
		}
	}
	for attempt := 0; attempt < 5; attempt++ {
		random, err := GenerateID()
		if err != nil {
			return "", err
		}
		candidate := numbered("-" + truncateRunes(random, 8))
		used, err := taken(candidate)
		if err != nil {
			return "", err
		}
		if !used {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no free username for %q", base)
}

// SanitizeUsername turns a name supplied by an identity provider into a
// username: the part before any "@", reduced to letters, digits, ".", "_"
// and "-", at most maxUsernameLength characters. It never returns an empty
// string, and never something that reads as an email address.
func SanitizeUsername(name string) string {
	name = strings.TrimSpace(name)
	if at := strings.Index(name, "@"); at >= 0 {
		name = name[:at]
	}
	var b strings.Builder
	scripts := map[string]bool{}
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
			if script := scriptOf(r); script != "" {
				scripts[script] = true
			}
		}
	}
	kept := b.String()
	// A name mixing alphabets is the classic look-alike ("аdmin" with a
	// Cyrillic "а"); keep only its ASCII part. Names written entirely in
	// one alphabet, Latin or not, are left alone.
	if len(scripts) > 1 {
		kept = strings.Map(func(r rune) rune {
			if r > unicode.MaxASCII {
				return -1
			}
			return r
		}, kept)
	}
	out := strings.Trim(truncateRunes(kept, maxUsernameLength), ".-_")
	if out == "" {
		return "user"
	}
	return out
}

// scriptOf names the alphabet of a letter, for the scripts look-alikes are
// usually drawn from; other characters return "".
func scriptOf(r rune) string {
	for name, table := range map[string]*unicode.RangeTable{"latin": unicode.Latin, "cyrillic": unicode.Cyrillic, "greek": unicode.Greek, "armenian": unicode.Armenian} {
		if unicode.Is(table, r) {
			return name
		}
	}
	if unicode.IsLetter(r) {
		return "other"
	}
	return ""
}

func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

// HasUsers reports whether any account exists.
func (s *Store) HasUsers() (bool, error) {
	var exists bool
	err := s.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM users)`).Scan(&exists)
	return exists, err
}

// Identity is one link between an account and a provider's subject.
type Identity struct {
	Issuer   string `json:"issuer"`
	Subject  string `json:"subject"`
	Owner    string `json:"owner"`
	Username string `json:"username"`
	Created  string `json:"created"`
}

// ListIdentities returns every link, oldest first.
func (s *Store) ListIdentities() ([]Identity, error) {
	rows, err := s.DB.Query(`SELECT i.issuer, i.subject, i.owner, u.username, i.created FROM user_identities i JOIN users u ON u.id = i.owner ORDER BY i.created, u.username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Identity{}
	for rows.Next() {
		var identity Identity
		if err := rows.Scan(&identity.Issuer, &identity.Subject, &identity.Owner, &identity.Username, &identity.Created); err != nil {
			return nil, err
		}
		out = append(out, identity)
	}
	return out, rows.Err()
}

// LinkIdentity ties subject at issuer to the account userID, replacing any
// link that subject had. It is how an admin hands someone back their diary
// after the provider gave them a new subject (the person was deleted and
// re-created there). It reports which account, if any, held the link before.
func (s *Store) LinkIdentity(ctx context.Context, userID, issuer, subject string) (previousOwner string, err error) {
	if issuer == "" || subject == "" {
		return "", errors.New("issuer and subject are required")
	}
	err = s.Transaction(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRow(`SELECT owner FROM user_identities WHERE issuer = ? AND subject = ?`, issuer, subject).Scan(&previousOwner); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, err := tx.Exec(`INSERT INTO user_identities(issuer, subject, owner, created) VALUES(?, ?, ?, ?)
			ON CONFLICT(issuer, subject) DO UPDATE SET owner = excluded.owner`, issuer, subject, userID, nowString())
		return err
	})
	return previousOwner, err
}

// MoveIssuer rewrites every link from one issuer to another, for when the
// provider moves to a new address but keeps its subjects. It fails, changing
// nothing, if any subject is already linked under the new issuer.
func (s *Store) MoveIssuer(ctx context.Context, from, to string) (moved int64, err error) {
	if from == "" || to == "" || from == to {
		return 0, errors.New("two different issuers are required")
	}
	err = s.Transaction(ctx, func(tx *sql.Tx) error {
		result, err := tx.Exec(`UPDATE user_identities SET issuer = ? WHERE issuer = ?`, to, from)
		if err != nil {
			return err
		}
		if moved, err = result.RowsAffected(); err != nil {
			return err
		}
		// Nothing to move almost always means a mistyped issuer.
		if moved == 0 {
			return fmt.Errorf("no links under %q", from)
		}
		return nil
	})
	return moved, err
}
