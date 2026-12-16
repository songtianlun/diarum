package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestSanitizeUsername(t *testing.T) {
	long := strings.Repeat("a", maxUsernameLength+10)
	cases := map[string]string{
		"alice":                     "alice",
		"  Alice.B-c_d  ":           "Alice.B-c_d",
		"alice@example.com":         "alice",
		"@example.com":              "user",
		"":                          "user",
		"   ":                       "user",
		"<script>alert(1)</script>": "scriptalert1script",
		"a b/c\\d'e\"f;g":           "abcdefg",
		"..--__":                    "user",
		".hidden.":                  "hidden",
		"张伟":                        "张伟",
		long:                        strings.Repeat("a", maxUsernameLength),
	}
	for input, want := range cases {
		if got := SanitizeUsername(input); got != want {
			t.Errorf("SanitizeUsername(%q) = %q, want %q", input, got, want)
		}
	}
	if got := truncateRunes("abc", 0); got != "" {
		t.Errorf("truncateRunes to nothing = %q", got)
	}
}

func TestCreateFirstUser(t *testing.T) {
	s := newTestStore(t)
	if has, err := s.HasUsers(); err != nil || has {
		t.Fatalf("HasUsers on a new store = %v, %v", has, err)
	}
	first, err := s.CreateFirstUser("root", "root@example.com", "hash")
	if err != nil {
		t.Fatalf("CreateFirstUser: %v", err)
	}
	if first.Role != RoleAdmin {
		t.Fatalf("the first account must be the admin, got %q", first.Role)
	}
	if has, err := s.HasUsers(); err != nil || !has {
		t.Fatalf("HasUsers = %v, %v", has, err)
	}
	// Once anyone exists the door is shut, whatever name is asked for.
	if user, err := s.CreateFirstUser("mallory", "mallory@example.com", "hash"); !errors.Is(err, ErrRegistrationClosed) {
		t.Fatalf("second CreateFirstUser = %v, %v; want ErrRegistrationClosed", user, err)
	}
	var count int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("users = %d, %v", count, err)
	}
	// Ordinary creation is unaffected and yields plain users.
	second, err := s.CreateUser("bob", "bob@example.com", "hash")
	if err != nil || second.Role != RoleUser {
		t.Fatalf("CreateUser after the first = %+v, %v", second, err)
	}
}

func TestCreateUserForIdentity(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const issuer = "https://sso.example.com/realms/home"

	if _, err := s.GetUserByExternalIdentity(issuer, "sub-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("lookup of an unknown identity: %v", err)
	}
	for _, pair := range [][2]string{{"", "sub"}, {issuer, ""}} {
		if _, err := s.CreateUserForIdentity(ctx, pair[0], pair[1], "x", ""); err == nil {
			t.Errorf("identity %q/%q accepted", pair[0], pair[1])
		}
	}

	alice, err := s.CreateUserForIdentity(ctx, issuer, "sub-1", "alice@corp.example", " alice@example.com ")
	if err != nil {
		t.Fatalf("CreateUserForIdentity: %v", err)
	}
	if alice.Username != "alice" || alice.Email != "alice@example.com" || alice.PasswordHash != "" {
		t.Fatalf("account = %+v", alice)
	}
	if alice.Role != RoleAdmin {
		t.Fatalf("the first account is the admin however it signs in, got %q", alice.Role)
	}
	found, err := s.GetUserByExternalIdentity(issuer, "sub-1")
	if err != nil || found.ID != alice.ID {
		t.Fatalf("lookup = %+v, %v", found, err)
	}

	// The same subject at another issuer is a different person.
	if _, err := s.GetUserByExternalIdentity("https://other.example.com", "sub-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("subject matched across issuers: %v", err)
	}

	// A second person preferring a taken name gets a numbered one, and an
	// email someone already has is not recorded: nothing they claim can
	// shadow or merge with an existing account.
	impostor, err := s.CreateUserForIdentity(ctx, issuer, "sub-2", "alice", "ALICE@example.com")
	if err != nil {
		t.Fatalf("second identity: %v", err)
	}
	if impostor.ID == alice.ID || impostor.Username != "alice-2" || impostor.Email != "" || impostor.Role != RoleUser {
		t.Fatalf("second account = %+v", impostor)
	}
	third, err := s.CreateUserForIdentity(ctx, issuer, "sub-3", "alice", "")
	if err != nil || third.Username != "alice-3" {
		t.Fatalf("third account = %+v, %v", third, err)
	}

	// An identity links to one account only.
	if _, err := s.CreateUserForIdentity(ctx, issuer, "sub-1", "alice-again", ""); err == nil {
		t.Fatal("an identity was linked twice")
	}
	if _, err := s.GetUserByIdentity("alice-again"); !errors.Is(err, ErrNotFound) {
		t.Fatal("the failed link left an account behind")
	}

	// A username that is someone's email, or an email that is someone's
	// username, would be found by the password sign-in lookup; neither is
	// handed out.
	if _, err := s.CreateUser("carol@example.com", "c@example.com", "hash"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser("dave", "dave", "hash"); err != nil {
		t.Fatal(err)
	}
	shadow, err := s.CreateUserForIdentity(ctx, issuer, "sub-4", "dave", "carol@example.com")
	if err != nil {
		t.Fatalf("fourth identity: %v", err)
	}
	if shadow.Username != "dave-2" || shadow.Email != "" {
		t.Fatalf("shadowing account = %+v", shadow)
	}

	// Long names stay within the limit once numbered.
	long := strings.Repeat("n", maxUsernameLength)
	if _, err := s.CreateUserForIdentity(ctx, issuer, "sub-5", long, ""); err != nil {
		t.Fatal(err)
	}
	numbered, err := s.CreateUserForIdentity(ctx, issuer, "sub-6", long, "")
	if err != nil || len([]rune(numbered.Username)) != maxUsernameLength || !strings.HasSuffix(numbered.Username, "-2") {
		t.Fatalf("numbered long name = %+v, %v", numbered, err)
	}

	// Deleting an account takes its identities with it.
	if _, err := s.DB.Exec(`DELETE FROM users WHERE id = ?`, alice.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetUserByExternalIdentity(issuer, "sub-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("identity outlived its account: %v", err)
	}
}

func TestFreeUsernameFallsBack(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if err := s.Transaction(ctx, func(tx *sql.Tx) error {
		for n := 1; n <= 1000; n++ {
			name := "bob"
			if n > 1 {
				name = fmt.Sprintf("bob-%d", n)
			}
			if _, err := insertUser(tx, name, "", "", false); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Squatting every numbered name does not lock the real bob out.
	user, err := s.CreateUserForIdentity(ctx, "https://sso.example.com", "sub", "bob", "")
	if err != nil || !strings.HasPrefix(user.Username, "bob-") || len(user.Username) != len("bob-")+8 {
		t.Fatalf("with every numbered name taken: %+v, %v", user, err)
	}
}

func TestLookAlikeUsernames(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.CreateUser("root", "root@example.com", "hash"); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"ROOT":  "ROOT-2", // case alone does not make a different name
		"аdmin": "dmin",   // Cyrillic а among Latin letters
		"Rооt":  "Rt",     // Cyrillic о
		"张伟":    "张伟",     // one alphabet throughout is left alone
		"Иван":  "Иван",
	}
	n := 0
	for preferred, want := range cases {
		n++
		user, err := s.CreateUserForIdentity(ctx, "https://sso.example.com", fmt.Sprintf("sub-%d", n), preferred, "")
		if err != nil || user.Username != want {
			t.Errorf("%q became %+v, %v; want %q", preferred, user, err, want)
		}
	}
	long := strings.Repeat("e", maxEmailLength) + "@example.com"
	user, err := s.CreateUserForIdentity(ctx, "https://sso.example.com", "sub-long", "longmail", long)
	if err != nil || user.Email != "" {
		t.Fatalf("an over-long email was kept: %+v, %v", user, err)
	}
}

func TestIdentityLinks(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const oldIssuer, newIssuer = "https://old.example.com/realms/home", "https://sso.example.com/realms/home"
	alice, err := s.CreateUserForIdentity(ctx, oldIssuer, "sub-a", "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUserForIdentity(ctx, oldIssuer, "sub-b", "bob", ""); err != nil {
		t.Fatal(err)
	}
	links, err := s.ListIdentities()
	if err != nil || len(links) != 2 || links[0].Username != "alice" || links[0].Issuer != oldIssuer {
		t.Fatalf("links = %+v, %v", links, err)
	}

	// The provider moved: every link follows.
	if moved, err := s.MoveIssuer(ctx, oldIssuer, newIssuer); err != nil || moved != 2 {
		t.Fatalf("MoveIssuer = %d, %v", moved, err)
	}
	if found, err := s.GetUserByExternalIdentity(newIssuer, "sub-a"); err != nil || found.ID != alice.ID {
		t.Fatalf("after the move: %+v, %v", found, err)
	}
	for _, pair := range [][2]string{{"", newIssuer}, {newIssuer, newIssuer}, {"https://never.example.com", newIssuer}} {
		if _, err := s.MoveIssuer(ctx, pair[0], pair[1]); err == nil {
			t.Errorf("MoveIssuer(%q, %q) accepted", pair[0], pair[1])
		}
	}
	// A subject already linked under the target issuer stops the whole move.
	if _, err := s.CreateUserForIdentity(ctx, oldIssuer, "sub-a", "stray", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MoveIssuer(ctx, oldIssuer, newIssuer); err == nil {
		t.Fatal("a conflicting move succeeded")
	}
	if found, err := s.GetUserByExternalIdentity(oldIssuer, "sub-a"); err != nil || found.Username != "stray" {
		t.Fatalf("the failed move changed something: %+v, %v", found, err)
	}

	// alice was re-created at the provider and got a new subject; the admin
	// hands her her diary back.
	if previous, err := s.LinkIdentity(ctx, alice.ID, newIssuer, "sub-a-new"); err != nil || previous != "" {
		t.Fatalf("LinkIdentity = %q, %v", previous, err)
	}
	stray, _ := s.GetUserByExternalIdentity(oldIssuer, "sub-a")
	if previous, err := s.LinkIdentity(ctx, alice.ID, oldIssuer, "sub-a"); err != nil || previous != stray.ID {
		t.Fatalf("relinking a taken subject = %q, %v", previous, err)
	}
	if found, err := s.GetUserByExternalIdentity(newIssuer, "sub-a-new"); err != nil || found.ID != alice.ID {
		t.Fatalf("relinked = %+v, %v", found, err)
	}
	if _, err := s.LinkIdentity(ctx, alice.ID, "", "x"); err == nil {
		t.Error("an empty issuer was linked")
	}
	if _, err := s.LinkIdentity(ctx, "no-such-user", newIssuer, "sub-z"); err == nil {
		t.Error("a link to a missing account was made")
	}
}

func TestIdentitySchemaErrors(t *testing.T) {
	// Running the migration again changes nothing.
	s := newTestStore(t)
	if err := migrateIdentitySchema(s.DB); err != nil {
		t.Fatalf("second migration: %v", err)
	}

	// A closed database surfaces as an error everywhere.
	closed := newTestStore(t)
	_ = closed.DB.Close()
	if err := migrateIdentitySchema(closed.DB); err == nil {
		t.Error("migration on a closed database succeeded")
	}
	if _, err := closed.HasUsers(); err == nil {
		t.Error("HasUsers on a closed database succeeded")
	}
	if _, err := closed.CreateFirstUser("a", "a@example.com", "hash"); err == nil {
		t.Error("CreateFirstUser on a closed database succeeded")
	}
	if _, err := closed.CreateUser("a", "a@example.com", "hash"); err == nil {
		t.Error("CreateUser on a closed database succeeded")
	}
	if _, err := closed.CreateUserForIdentity(context.Background(), "https://sso.example.com", "sub", "a", ""); err == nil {
		t.Error("CreateUserForIdentity on a closed database succeeded")
	}
	if _, err := closed.ListIdentities(); err == nil {
		t.Error("ListIdentities on a closed database succeeded")
	}
	if _, err := closed.LinkIdentity(context.Background(), "id", "https://sso.example.com", "sub"); err == nil {
		t.Error("LinkIdentity on a closed database succeeded")
	}
	if _, err := closed.MoveIssuer(context.Background(), "https://a.example.com", "https://b.example.com"); err == nil {
		t.Error("MoveIssuer on a closed database succeeded")
	}
}
