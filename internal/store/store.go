package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	aws "github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	awstypes "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/songtianlun/diarum/internal/imaging"
	"github.com/songtianlun/diarum/internal/logger"

	_ "modernc.org/sqlite"
)

const (
	DatabaseName             = "diarum.db"
	LegacyDatabaseName       = "data.db"
	DefaultMediaCollectionID = "media"
)

var ErrNotFound = sql.ErrNoRows

type Store struct {
	DB                *sql.DB
	DataDir           string
	MediaCollectionID string
	AuthSecret        []byte
	LegacyS3          *LegacyS3Config
	legacyS3Client    *awss3.Client
	// SnapshotInterval is the autosave coalescing window for diary history;
	// zero snapshots every change.
	SnapshotInterval time.Duration
	now              func() time.Time
	variants         variantWorker
	// mediaMu serialises trash state changes (restore, purge), so a purge
	// never deletes the files of an image being restored at the same time.
	mediaMu sync.Mutex
	// MediaEvent, when set, is told about media changes the store makes on
	// its own, such as restoring a trashed image an entry uses again.
	MediaEvent func(action string, media *Media, detail map[string]any)
	// diaryWrites counts diary writes per owner (owner -> *atomic.Int64), so
	// DiaryFingerprint changes even when two writes share a timestamp.
	diaryWrites sync.Map
	// publicKeys remembers which object key holds each S3 file (media ID +
	// "/" + file name -> publicKeyEntry) for MediaPublicURL.
	publicKeys sync.Map
	// SystemImageS3, when set, resolves an admin-managed system S3 service
	// for a user's images: the connection with Prefix set to that user's
	// image folder. upload asks for a service a new image may go to (it must
	// be offered for images); otherwise any configured service is returned,
	// so images already stored there stay reachable.
	// The ID returned is the service meant (an empty id names the default).
	SystemImageS3 func(id, owner string, upload bool) (cfg *LegacyS3Config, resolvedID string, ok bool)
}

// MediaTargetSystemPrefix marks media stored on a system S3 service:
// Media.S3Target is this prefix followed by the service ID.
const MediaTargetSystemPrefix = "system:"

type LegacyS3Config struct {
	Enabled        bool   `json:"enabled"`
	Bucket         string `json:"bucket"`
	Region         string `json:"region"`
	Endpoint       string `json:"endpoint"`
	AccessKey      string `json:"accessKey"`
	Secret         string `json:"secret"`
	ForcePathStyle bool   `json:"forcePathStyle"`
	// Prefix is the folder media objects are stored under; "" is the root.
	Prefix string `json:"prefix,omitempty"`
	// PublicURL, when set, is where the bucket root can be read publicly
	// (a CDN or custom domain); images are then linked there directly.
	PublicURL string `json:"publicUrl,omitempty"`
}

type User struct {
	ID              string `json:"id"`
	Username        string `json:"username"`
	Email           string `json:"email"`
	EmailVisibility bool   `json:"emailVisibility"`
	Name            string `json:"name"`
	Avatar          string `json:"avatar"`
	PasswordHash    string `json:"-"`
	TokenKey        string `json:"-"`
	Verified        bool   `json:"verified"`
	// Role is RoleUser or RoleAdmin; only admins may open the admin console.
	Role                   string `json:"role"`
	LastLoginAlertSentAt   string `json:"lastLoginAlertSentAt"`
	LastResetSentAt        string `json:"lastResetSentAt"`
	LastVerificationSentAt string `json:"lastVerificationSentAt"`
	Created                string `json:"created"`
	Updated                string `json:"updated"`
}

type Diary struct {
	ID      string `json:"id"`
	Date    string `json:"date"`
	Content string `json:"content"`
	Mood    string `json:"mood"`
	Weather string `json:"weather"`
	Owner   string `json:"owner"`
	Tags    string `json:"-"`
	Created string `json:"created"`
	Updated string `json:"updated"`
}

type Media struct {
	ID      string   `json:"id"`
	File    string   `json:"file"`
	Name    string   `json:"name"`
	Alt     string   `json:"alt"`
	Diary   []string `json:"diary"`
	Owner   string   `json:"owner"`
	Created string   `json:"created"`
	Updated string   `json:"updated"`
	// Date is the image's own date: the day of the first entry it was used
	// in, at midnight ("2026-09-28 00:00:00.000Z"); empty until linked.
	Date string `json:"date"`
	// Storage is where the file was uploaded to: local, s3 or unknown.
	Storage string `json:"storage"`
	// Deleted is when the image was moved to the trash; empty if it is not
	// in the trash. The other Delete* fields describe that move.
	Deleted       string `json:"deleted,omitempty"`
	DeletedBy     string `json:"deletedBy,omitempty"`
	DeleteReason  string `json:"deleteReason,omitempty"`
	DeleteTrigger string `json:"deleteTrigger,omitempty"`
	// S3Prefix is the bucket folder the file was uploaded under ("" for the
	// bucket root); only meaningful when Storage is s3.
	S3Prefix string `json:"-"`
	// S3Target is the S3 connection the file was uploaded to: "" for the
	// owner's own (custom) S3, or MediaTargetSystemPrefix + a system S3
	// service ID. Only meaningful when Storage is s3.
	S3Target string `json:"-"`
	// Live is the file name of the clip that makes the image a live photo
	// (photo.live.mp4, stored beside it); empty for a plain still.
	Live string `json:"live,omitempty"`
	// Poster is the file name of a video's poster frame (clip.poster.jpg,
	// stored beside it); empty for images and videos without one.
	Poster string `json:"poster,omitempty"`
}

// IsVideo reports whether the media is a video rather than an image.
func (m *Media) IsVideo() bool {
	return m != nil && imaging.IsVideo(m.File)
}

// InTrash reports whether the image has been moved to the trash.
func (m *Media) InTrash() bool {
	return m != nil && m.Deleted != ""
}

type Conversation struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Owner   string `json:"owner"`
	Created string `json:"created"`
	Updated string `json:"updated"`
}

type Message struct {
	ID                string   `json:"id"`
	Conversation      string   `json:"conversation"`
	Role              string   `json:"role"`
	Content           string   `json:"content"`
	ReferencedDiaries []string `json:"referenced_diaries"`
	Owner             string   `json:"owner"`
	Created           string   `json:"created"`
	Updated           string   `json:"updated"`
}

type MediaWithExpand struct {
	Media
	Expand map[string]any `json:"expand,omitempty"`
}

func Open(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}

	newPath := filepath.Join(dataDir, DatabaseName)
	oldPath := filepath.Join(dataDir, LegacyDatabaseName)
	newExists := fileExists(newPath)
	oldExists := fileExists(oldPath)

	if !newExists {
		tempPath := filepath.Join(dataDir, DatabaseName+".tmp")
		_ = os.Remove(tempPath)

		db, err := openSQLite(tempPath)
		if err != nil {
			return nil, err
		}
		if err := createSchema(db); err != nil {
			db.Close()
			_ = os.Remove(tempPath)
			return nil, err
		}
		if oldExists {
			logger.Info("[Store] legacy database detected, starting migration: source=%s target=%s", oldPath, newPath)
			backupDir, err := backupLegacyData(dataDir, oldPath)
			if err != nil {
				logger.Error("[Store] legacy database backup failed: source=%s err=%v", oldPath, err)
				db.Close()
				_ = os.Remove(tempPath)
				return nil, err
			}
			logger.Info("[Store] legacy database backup completed: path=%s", backupDir)
			if err := migrateLegacyData(db, oldPath); err != nil {
				logger.Error("[Store] legacy database migration failed: source=%s target=%s err=%v", oldPath, newPath, err)
				db.Close()
				_ = os.Remove(tempPath)
				return nil, err
			}
			logger.Info("[Store] legacy database migration completed: source=%s target=%s", oldPath, newPath)
		}
		if err := ensureRuntimeMetadata(db, dataDir, oldPath); err != nil {
			db.Close()
			_ = os.Remove(tempPath)
			return nil, err
		}
		if err := db.Close(); err != nil {
			_ = os.Remove(tempPath)
			return nil, err
		}
		if err := os.Rename(tempPath, newPath); err != nil {
			_ = os.Remove(tempPath)
			return nil, err
		}
	}

	db, err := openSQLite(newPath)
	if err != nil {
		return nil, err
	}
	if err := createSchema(db); err != nil {
		db.Close()
		return nil, err
	}
	if err := ensureRuntimeMetadata(db, dataDir, oldPath); err != nil {
		db.Close()
		return nil, err
	}

	mediaCollectionID, _ := getMeta(db, "legacy.media_collection_id")
	if mediaCollectionID == "" {
		mediaCollectionID = DefaultMediaCollectionID
	}
	authSecretHex, _ := getMeta(db, "auth.secret")
	authSecret, err := hex.DecodeString(authSecretHex)
	if err != nil || len(authSecret) == 0 {
		authSecret = []byte(authSecretHex)
	}
	legacyS3, _ := getLegacyS3Config(db)
	appStore := &Store{
		DB:                db,
		DataDir:           dataDir,
		MediaCollectionID: mediaCollectionID,
		AuthSecret:        authSecret,
		LegacyS3:          legacyS3,
		SnapshotInterval:  DefaultDiarySnapshotInterval,
	}
	if err := appStore.initLegacyS3Client(); err != nil {
		logger.Warn("[Store] legacy S3 client init failed: %v", err)
	}
	if err := appStore.BackfillMediaDates(); err != nil {
		logger.Warn("[Store] media date backfill failed: %v", err)
	}
	if err := appStore.backfillMediaStorage(); err != nil {
		logger.Warn("[Store] media storage backfill failed: %v", err)
	}
	if err := appStore.BackfillDiaryImages(); err != nil {
		logger.Warn("[Store] diary image backfill failed: %v", err)
	}

	return appStore, nil
}

func openSQLite(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func createSchema(db *sql.DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS migration_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS users (
			avatar TEXT DEFAULT '' NOT NULL,
			created TEXT NOT NULL,
			email TEXT DEFAULT '' NOT NULL,
			emailVisibility BOOLEAN DEFAULT FALSE NOT NULL,
			id TEXT PRIMARY KEY NOT NULL,
			lastLoginAlertSentAt TEXT DEFAULT '' NOT NULL,
			lastResetSentAt TEXT DEFAULT '' NOT NULL,
			lastVerificationSentAt TEXT DEFAULT '' NOT NULL,
			name TEXT DEFAULT '' NOT NULL,
			passwordHash TEXT NOT NULL,
			tokenKey TEXT NOT NULL,
			updated TEXT NOT NULL,
			username TEXT NOT NULL,
			verified BOOLEAN DEFAULT FALSE NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_username ON users(username)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_email ON users(email) WHERE email != ''`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_tokenKey ON users(tokenKey)`,
		`CREATE TABLE IF NOT EXISTS diaries (
			content TEXT DEFAULT '' NOT NULL,
			created TEXT NOT NULL,
			date TEXT DEFAULT '' NOT NULL,
			id TEXT PRIMARY KEY NOT NULL,
			mood TEXT DEFAULT '' NOT NULL,
			owner TEXT DEFAULT '' NOT NULL,
			updated TEXT NOT NULL,
			weather TEXT DEFAULT '' NOT NULL,
			tags JSON DEFAULT '[]' NOT NULL,
			FOREIGN KEY(owner) REFERENCES users(id) ON DELETE CASCADE
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_diaries_date_owner ON diaries(date, owner)`,
		`CREATE INDEX IF NOT EXISTS idx_diaries_owner_date ON diaries(owner, date)`,
		// Earlier states of diary entries. Keyed by owner and day rather than a
		// foreign key to diaries, so history outlives a deleted entry and the
		// entry can be restored from it.
		`CREATE TABLE IF NOT EXISTS diary_revisions (
			content TEXT DEFAULT '' NOT NULL,
			created TEXT NOT NULL,
			date TEXT NOT NULL,
			diary TEXT DEFAULT '' NOT NULL,
			id TEXT PRIMARY KEY NOT NULL,
			mood TEXT DEFAULT '' NOT NULL,
			owner TEXT NOT NULL,
			saved TEXT DEFAULT '' NOT NULL,
			weather TEXT DEFAULT '' NOT NULL,
			FOREIGN KEY(owner) REFERENCES users(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_diary_revisions_owner_date ON diary_revisions(owner, date, created)`,
		`CREATE TABLE IF NOT EXISTS tags (
			created TEXT NOT NULL,
			id TEXT PRIMARY KEY NOT NULL,
			name TEXT DEFAULT '' NOT NULL,
			owner TEXT DEFAULT '' NOT NULL,
			updated TEXT NOT NULL,
			FOREIGN KEY(owner) REFERENCES users(id) ON DELETE CASCADE
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_tags_name_owner ON tags(name, owner)`,
		`CREATE TABLE IF NOT EXISTS media (
			alt TEXT DEFAULT '' NOT NULL,
			created TEXT NOT NULL,
			file TEXT DEFAULT '' NOT NULL,
			id TEXT PRIMARY KEY NOT NULL,
			name TEXT DEFAULT '' NOT NULL,
			owner TEXT DEFAULT '' NOT NULL,
			updated TEXT NOT NULL,
			diary JSON DEFAULT '[]' NOT NULL,
			FOREIGN KEY(owner) REFERENCES users(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_media_owner_created ON media(owner, created)`,
		`CREATE TABLE IF NOT EXISTS user_settings (
			created TEXT NOT NULL,
			encrypted BOOLEAN DEFAULT FALSE NOT NULL,
			id TEXT PRIMARY KEY NOT NULL,
			key TEXT DEFAULT '' NOT NULL,
			updated TEXT NOT NULL,
			user TEXT DEFAULT '' NOT NULL,
			value JSON DEFAULT NULL,
			FOREIGN KEY(user) REFERENCES users(id) ON DELETE CASCADE
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_user_settings_user_key ON user_settings(user, key)`,
		`CREATE INDEX IF NOT EXISTS idx_user_settings_key ON user_settings(key)`,
		`CREATE TABLE IF NOT EXISTS ai_conversations (
			created TEXT NOT NULL,
			id TEXT PRIMARY KEY NOT NULL,
			owner TEXT DEFAULT '' NOT NULL,
			title TEXT DEFAULT '' NOT NULL,
			updated TEXT NOT NULL,
			FOREIGN KEY(owner) REFERENCES users(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_conversations_owner ON ai_conversations(owner)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_conversations_updated ON ai_conversations(updated)`,
		`CREATE TABLE IF NOT EXISTS ai_messages (
			content TEXT DEFAULT '' NOT NULL,
			conversation TEXT DEFAULT '' NOT NULL,
			created TEXT NOT NULL,
			id TEXT PRIMARY KEY NOT NULL,
			owner TEXT DEFAULT '' NOT NULL,
			referenced_diaries JSON DEFAULT NULL,
			role TEXT DEFAULT '' NOT NULL,
			updated TEXT NOT NULL,
			FOREIGN KEY(owner) REFERENCES users(id) ON DELETE CASCADE,
			FOREIGN KEY(conversation) REFERENCES ai_conversations(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_messages_conversation ON ai_messages(conversation)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_messages_owner ON ai_messages(owner)`,
		`INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES(1, datetime('now'))`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			return err
		}
	}
	if err := migrateAdminSchema(db); err != nil {
		return err
	}
	if err := migrateMediaSchema(db); err != nil {
		return err
	}
	if err := migrateDaysSchema(db); err != nil {
		return err
	}
	if err := migrateCheckinSchema(db); err != nil {
		return err
	}
	if err := migrateIdentitySchema(db); err != nil {
		return err
	}
	return migrateHolidaySchema(db)
}

func migrateLegacyData(db *sql.DB, oldPath string) error {
	if !isLegacyDataDB(oldPath) {
		logger.Warn("[Store] legacy migration skipped: source is not a legacy database: path=%s", oldPath)
		return nil
	}

	quotedPath := strings.ReplaceAll(oldPath, "'", "''")
	if _, err := db.Exec("ATTACH DATABASE '" + quotedPath + "' AS legacy"); err != nil {
		return fmt.Errorf("attach legacy database: %w", err)
	}
	defer db.Exec("DETACH DATABASE legacy")

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	copyStatements := []struct {
		table     string
		statement string
	}{
		{"users", `INSERT OR IGNORE INTO users(avatar, created, email, emailVisibility, id, lastLoginAlertSentAt, lastResetSentAt, lastVerificationSentAt, name, passwordHash, tokenKey, updated, username, verified)
		 SELECT avatar, created, email, emailVisibility, id, lastLoginAlertSentAt, lastResetSentAt, lastVerificationSentAt, name, passwordHash, tokenKey, updated, username, verified FROM legacy.users`,
		},
		{"diaries", `INSERT OR IGNORE INTO diaries(content, created, date, id, mood, owner, updated, weather, tags)
		 SELECT content, created, date, id, mood, owner, updated, weather, COALESCE(tags, '[]') FROM legacy.diaries`,
		},
		{"tags", `INSERT OR IGNORE INTO tags(created, id, name, owner, updated)
		 SELECT created, id, name, owner, updated FROM legacy.tags`,
		},
		{"media", `INSERT OR IGNORE INTO media(alt, created, file, id, name, owner, updated, diary)
		 SELECT alt, created, file, id, name, owner, updated, COALESCE(diary, '[]') FROM legacy.media`,
		},
		{"user_settings", `INSERT OR IGNORE INTO user_settings(created, encrypted, id, key, updated, user, value)
		 SELECT created, encrypted, id, key, updated, user, value FROM legacy.user_settings`,
		},
		{"ai_conversations", `INSERT OR IGNORE INTO ai_conversations(created, id, owner, title, updated)
		 SELECT created, id, owner, title, updated FROM legacy.ai_conversations`,
		},
		{"ai_messages", `INSERT OR IGNORE INTO ai_messages(content, conversation, created, id, owner, referenced_diaries, role, updated)
		 SELECT content, conversation, created, id, owner, referenced_diaries, role, updated FROM legacy.ai_messages`,
		},
	}
	totalCopied := int64(0)
	for _, copyStatement := range copyStatements {
		result, err := tx.Exec(copyStatement.statement)
		if err != nil {
			if isMissingLegacyTableError(err) {
				logger.Warn("[Store] legacy migration skipped table: table=%s err=%v", copyStatement.table, err)
				continue
			}
			return fmt.Errorf("copy legacy %s: %w", copyStatement.table, err)
		}
		rowsCopied, _ := result.RowsAffected()
		totalCopied += rowsCopied
		logger.Info("[Store] legacy migration copied rows: table=%s rows=%d", copyStatement.table, rowsCopied)
	}

	mediaCollectionID := lookupLegacyCollectionID(tx, "media")
	if mediaCollectionID == "" {
		mediaCollectionID = DefaultMediaCollectionID
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO migration_meta(key, value) VALUES('legacy.media_collection_id', ?)`, mediaCollectionID); err != nil {
		return err
	}
	legacyS3, err := loadLegacyS3ConfigFromAttachedDB(tx)
	if err != nil {
		logger.Warn("[Store] failed to load legacy S3 settings during migration: %v", err)
	} else if legacyS3 != nil {
		legacyS3JSON, marshalErr := json.Marshal(legacyS3)
		if marshalErr == nil {
			if _, err := tx.Exec(`INSERT OR REPLACE INTO migration_meta(key, value) VALUES('legacy.s3', ?)`, string(legacyS3JSON)); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO migration_meta(key, value) VALUES('migration.source', 'legacy')`); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO migration_meta(key, value) VALUES('migration.completed_at', ?)`, nowString()); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit legacy migration: %w", err)
	}
	logger.Info("[Store] legacy migration committed: rows=%d mediaCollectionID=%s", totalCopied, mediaCollectionID)
	return nil
}

func lookupLegacyCollectionID(tx *sql.Tx, name string) string {
	var id string
	_ = tx.QueryRow(`SELECT id FROM legacy._collections WHERE name = ?`, name).Scan(&id)
	return id
}

func isMissingLegacyTableError(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such table") || strings.Contains(msg, "no such column")
}

func ensureRuntimeMetadata(db *sql.DB, dataDir, oldPath string) error {
	secret, _ := getMeta(db, "auth.secret")
	if secret == "" {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return err
		}
		if err := setMeta(db, "auth.secret", hex.EncodeToString(raw)); err != nil {
			return err
		}
	}
	mediaCollectionID, _ := getMeta(db, "legacy.media_collection_id")
	if mediaCollectionID == "" && fileExists(oldPath) && isLegacyDataDB(oldPath) {
		legacy, err := openSQLite(oldPath)
		if err == nil {
			var id string
			if scanErr := legacy.QueryRow(`SELECT id FROM _collections WHERE name = 'media'`).Scan(&id); scanErr == nil && id != "" {
				_ = setMeta(db, "legacy.media_collection_id", id)
			}
			legacy.Close()
		}
	}
	mediaCollectionID, _ = getMeta(db, "legacy.media_collection_id")
	if mediaCollectionID == "" {
		return setMeta(db, "legacy.media_collection_id", DefaultMediaCollectionID)
	}
	legacyS3Raw, _ := getMeta(db, "legacy.s3")
	if legacyS3Raw == "" && fileExists(oldPath) && isLegacyDataDB(oldPath) {
		legacyS3, err := loadLegacyS3ConfigFromPath(oldPath)
		if err == nil && legacyS3 != nil {
			if payload, marshalErr := json.Marshal(legacyS3); marshalErr == nil {
				_ = setMeta(db, "legacy.s3", string(payload))
			}
		}
	}
	legacyS3, err := getLegacyS3Config(db)
	if err != nil {
		return err
	}
	return ensureImageUploadSettings(db, dataDir, legacyS3)
}

func ensureImageUploadSettings(db *sql.DB, dataDir string, legacyS3 *LegacyS3Config) error {
	rows, err := db.Query(`SELECT id FROM users`)
	if err != nil {
		return err
	}
	userIDs := make([]string, 0)
	for rows.Next() {
		var userID string
		if err := rows.Scan(&userID); err != nil {
			rows.Close()
			return err
		}
		userIDs = append(userIDs, userID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}

	defaultLocalPath := filepath.Join(dataDir, "storage", DefaultMediaCollectionID)
	for _, userID := range userIDs {
		if err := insertUserSettingIfMissing(db, userID, "image_upload.local.path", defaultLocalPath, false); err != nil {
			return err
		}
		if legacyS3 != nil {
			if err := insertUserSettingIfMissing(db, userID, "image_upload.s3.bucket", legacyS3.Bucket, false); err != nil {
				return err
			}
			if err := insertUserSettingIfMissing(db, userID, "image_upload.s3.region", legacyS3.Region, false); err != nil {
				return err
			}
			if err := insertUserSettingIfMissing(db, userID, "image_upload.s3.endpoint", legacyS3.Endpoint, false); err != nil {
				return err
			}
			if err := insertUserSettingIfMissing(db, userID, "image_upload.s3.access_key", legacyS3.AccessKey, true); err != nil {
				return err
			}
			if err := insertUserSettingIfMissing(db, userID, "image_upload.s3.secret", legacyS3.Secret, true); err != nil {
				return err
			}
			if err := insertUserSettingIfMissing(db, userID, "image_upload.s3.force_path_style", legacyS3.ForcePathStyle, false); err != nil {
				return err
			}
		}

		provider, err := getUserSettingRaw(db, userID, "image_upload.provider")
		if err != nil {
			return err
		}
		if settingHasValue(provider) {
			continue
		}

		selectedProvider := "local"
		if userSettingBoolValue(db, userID, "chevereto.enabled") || (userSettingStringValue(db, userID, "chevereto.domain") != "" && userSettingStringValue(db, userID, "chevereto.api_key") != "") {
			selectedProvider = "chevereto"
		} else if legacyS3 != nil {
			selectedProvider = "s3"
		}

		if err := insertUserSettingIfMissing(db, userID, "image_upload.provider", selectedProvider, false); err != nil {
			return err
		}
	}

	return nil
}

func insertUserSettingIfMissing(db *sql.DB, userID, key string, value any, encrypted bool) error {
	raw, err := getUserSettingRaw(db, userID, key)
	if err != nil {
		return err
	}
	if settingHasValue(raw) {
		return nil
	}
	id, err := GenerateID()
	if err != nil {
		return err
	}
	now := nowString()
	_, err = db.Exec(`INSERT OR IGNORE INTO user_settings(created, encrypted, id, key, updated, user, value) VALUES(?, ?, ?, ?, ?, ?, ?)`, now, encrypted, id, key, now, userID, encodeJSON(value))
	return err
}

func getUserSettingRaw(db *sql.DB, userID, key string) (string, error) {
	var raw sql.NullString
	err := db.QueryRow(`SELECT value FROM user_settings WHERE user = ? AND key = ?`, userID, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !raw.Valid {
		return "", nil
	}
	return raw.String, nil
}

func settingHasValue(raw string) bool {
	if strings.TrimSpace(raw) == "" || raw == "null" {
		return false
	}
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return strings.TrimSpace(raw) != ""
	}
	switch typed := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(typed) != ""
	default:
		return true
	}
}

func userSettingStringValue(db *sql.DB, userID, key string) string {
	raw, err := getUserSettingRaw(db, userID, key)
	if err != nil || strings.TrimSpace(raw) == "" || raw == "null" {
		return ""
	}
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return raw
	}
	return anyToString(value)
}

func userSettingBoolValue(db *sql.DB, userID, key string) bool {
	raw, err := getUserSettingRaw(db, userID, key)
	if err != nil || strings.TrimSpace(raw) == "" || raw == "null" {
		return false
	}
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return false
	}
	return anyToBool(value)
}

func loadLegacyS3ConfigFromAttachedDB(tx *sql.Tx) (*LegacyS3Config, error) {
	var raw string
	err := tx.QueryRow(`SELECT value FROM legacy._params WHERE key = 'settings'`).Scan(&raw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return parseLegacyS3Config(raw)
}

func loadLegacyS3ConfigFromPath(path string) (*LegacyS3Config, error) {
	db, err := openSQLite(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	var raw string
	err = db.QueryRow(`SELECT value FROM _params WHERE key = 'settings'`).Scan(&raw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return parseLegacyS3Config(raw)
}

func parseLegacyS3Config(raw string) (*LegacyS3Config, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var settings struct {
		S3 LegacyS3Config `json:"s3"`
	}
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		return nil, err
	}
	if !settings.S3.Enabled {
		return nil, nil
	}
	if settings.S3.Bucket == "" || settings.S3.Region == "" || settings.S3.AccessKey == "" || settings.S3.Secret == "" {
		return nil, nil
	}
	return &settings.S3, nil
}

func getLegacyS3Config(db *sql.DB) (*LegacyS3Config, error) {
	raw, err := getMeta(db, "legacy.s3")
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil || strings.TrimSpace(raw) == "" {
		return nil, err
	}
	var cfg LegacyS3Config
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return nil, err
	}
	if !cfg.Enabled || cfg.Bucket == "" {
		return nil, nil
	}
	return &cfg, nil
}

func backupLegacyData(dataDir, oldPath string) (string, error) {
	backupDir := filepath.Join(dataDir, "backups", "pre-native-migration-"+time.Now().UTC().Format("20060102-150405"))
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return "", err
	}
	if err := copyFile(oldPath, filepath.Join(backupDir, LegacyDatabaseName)); err != nil {
		return "", err
	}
	logsPath := filepath.Join(dataDir, "logs.db")
	if fileExists(logsPath) {
		_ = copyFile(logsPath, filepath.Join(backupDir, "logs.db"))
	}
	return backupDir, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func isLegacyDataDB(path string) bool {
	db, err := openSQLite(path)
	if err != nil {
		return false
	}
	defer db.Close()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('_collections', '_migrations')`).Scan(&count); err != nil {
		return false
	}
	return count > 0
}

func getMeta(db *sql.DB, key string) (string, error) {
	var value string
	err := db.QueryRow(`SELECT value FROM migration_meta WHERE key = ?`, key).Scan(&value)
	return value, err
}

func setMeta(db *sql.DB, key, value string) error {
	_, err := db.Exec(`INSERT INTO migration_meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// timeLayout is how timestamps are stored; they sort as strings.
const timeLayout = "2006-01-02 15:04:05.000Z"

func nowString() string {
	return time.Now().UTC().Format(timeLayout)
}

func GenerateID() (string, error) {
	buf := make([]byte, 7)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "r" + hex.EncodeToString(buf), nil
}

func GenerateTokenKey() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func encodeJSON(value any) string {
	if value == nil {
		return "null"
	}
	bytes, err := json.Marshal(value)
	if err != nil {
		return "null"
	}
	return string(bytes)
}

func decodeStringSlice(raw string) []string {
	if raw == "" || raw == "null" {
		return []string{}
	}
	var values []string
	if err := json.Unmarshal([]byte(raw), &values); err == nil {
		return values
	}
	var single string
	if err := json.Unmarshal([]byte(raw), &single); err == nil && single != "" {
		return []string{single}
	}
	return []string{}
}

func (s *Store) Close() error {
	if s == nil || s.DB == nil {
		return nil
	}
	// Let background variant jobs finish before the store goes away.
	s.WaitMediaVariants()
	return s.DB.Close()
}

func (s *Store) Transaction(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetUserByID(id string) (*User, error) {
	return scanUser(s.DB.QueryRow(`SELECT avatar, created, email, emailVisibility, id, lastLoginAlertSentAt, lastResetSentAt, lastVerificationSentAt, name, passwordHash, tokenKey, updated, username, verified, role FROM users WHERE id = ?`, id))
}

func (s *Store) GetUserByIdentity(identity string) (*User, error) {
	identity = strings.TrimSpace(identity)
	return scanUser(s.DB.QueryRow(`SELECT avatar, created, email, emailVisibility, id, lastLoginAlertSentAt, lastResetSentAt, lastVerificationSentAt, name, passwordHash, tokenKey, updated, username, verified, role FROM users WHERE username = ? OR email = ? LIMIT 1`, identity, identity))
}

func (s *Store) CreateUser(username, email, passwordHash string) (*User, error) {
	id, err := insertUser(s.DB, username, email, passwordHash, false)
	if err != nil {
		return nil, err
	}
	return s.GetUserByID(id)
}

func scanUser(row interface{ Scan(dest ...any) error }) (*User, error) {
	user := &User{}
	err := row.Scan(&user.Avatar, &user.Created, &user.Email, &user.EmailVisibility, &user.ID, &user.LastLoginAlertSentAt, &user.LastResetSentAt, &user.LastVerificationSentAt, &user.Name, &user.PasswordHash, &user.TokenKey, &user.Updated, &user.Username, &user.Verified, &user.Role)
	if err != nil {
		return nil, err
	}
	return user, nil
}

// UpsertDiary saves the latest state of the entry for date, archiving the
// state it replaces into the diary history.
func (s *Store) UpsertDiary(owner, date, content, mood, weather string) (*Diary, bool, error) {
	return s.saveDiary(owner, date, content, mood, weather, false)
}

func (s *Store) GetDiaryByDate(owner, start, end string) (*Diary, error) {
	return scanDiary(s.DB.QueryRow(`SELECT content, created, date, id, mood, owner, updated, weather, tags FROM diaries WHERE date >= ? AND date <= ? AND owner = ? LIMIT 1`, start, end, owner))
}

func (s *Store) GetDiaryByID(id string) (*Diary, error) {
	return scanDiary(s.DB.QueryRow(`SELECT content, created, date, id, mood, owner, updated, weather, tags FROM diaries WHERE id = ?`, id))
}

// DeleteDiary removes an entry. Its final state is archived first, so a
// deletion (including the editor clearing an entry) can be undone from the
// entry's history.
func (s *Store) DeleteDiary(id, owner string) error {
	limit := s.DiarySnapshotLimit(owner)
	return s.Transaction(context.Background(), func(tx *sql.Tx) error {
		diary, err := scanDiary(tx.QueryRow(`SELECT content, created, date, id, mood, owner, updated, weather, tags FROM diaries WHERE id = ? AND owner = ?`, id, owner))
		if err != nil {
			return err
		}
		if err := s.deleteDiary(tx, diary, limit); err != nil {
			return err
		}
		s.noteDiaryWrite(owner)
		return nil
	})
}

// deleteDiary archives and removes an entry inside a transaction.
func (s *Store) deleteDiary(tx *sql.Tx, diary *Diary, limit int) error {
	if err := s.archiveDiary(tx, diary, limit, true); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM diary_images WHERE diary = ?`, diary.ID); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM diaries WHERE id = ? AND owner = ?`, diary.ID, diary.Owner)
	return err
}

func (s *Store) ListDiaries(owner, start, end, order string, limit int) ([]*Diary, error) {
	query := `SELECT content, created, date, id, mood, owner, updated, weather, tags FROM diaries WHERE owner = ?`
	args := []any{owner}
	if start != "" {
		query += ` AND date >= ?`
		args = append(args, start)
	}
	if end != "" {
		query += ` AND date <= ?`
		args = append(args, end)
	}
	if order == "created" {
		query += ` ORDER BY created ASC`
	} else if order == "updated" {
		query += ` ORDER BY updated DESC`
	} else {
		query += ` ORDER BY date DESC`
	}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDiaries(rows)
}

// ListDiariesByMonthDay returns the user's entries falling on the same month
// and day as monthDay ("MM-DD"), newest first, restricted to the inclusive
// year range [minYear, maxYear]. The "on this day" lookback uses it to skip
// the current year and to cap how far back it reaches.
func (s *Store) ListDiariesByMonthDay(owner, monthDay string, minYear, maxYear, limit int) ([]*Diary, error) {
	query := `SELECT content, created, date, id, mood, owner, updated, weather, tags FROM diaries WHERE owner = ? AND substr(date, 6, 5) = ? AND substr(date, 1, 4) >= ? AND substr(date, 1, 4) <= ?`
	args := []any{owner, monthDay, fmt.Sprintf("%04d", minYear), fmt.Sprintf("%04d", maxYear)}
	query += ` ORDER BY date DESC`
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDiaries(rows)
}

func (s *Store) SearchDiaries(owner, query string, limit int) ([]*Diary, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.DB.Query(`SELECT content, created, date, id, mood, owner, updated, weather, tags FROM diaries WHERE owner = ? AND content LIKE ? ORDER BY date DESC LIMIT ?`, owner, "%"+query+"%", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDiaries(rows)
}

func (s *Store) CountDiaries(owner string) int {
	var total int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM diaries WHERE owner = ?`, owner).Scan(&total)
	return total
}

// ScanDiaryContents streams every diary of a user in ascending date order.
// Callers aggregate as rows arrive, so no request ever materialises the whole
// corpus in memory.
func (s *Store) ScanDiaryContents(owner string, fn func(date, content string)) error {
	rows, err := s.DB.Query(`SELECT date, content FROM diaries WHERE owner = ? ORDER BY date ASC`, owner)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var date, content string
		if err := rows.Scan(&date, &content); err != nil {
			return err
		}
		fn(date, content)
	}
	return rows.Err()
}

// DiaryFingerprint is a cheap value that changes whenever a user's diaries are
// added, edited or removed. Used to invalidate derived statistics caches.
func (s *Store) DiaryFingerprint(owner string) string {
	var count int
	var latest sql.NullString
	if err := s.DB.QueryRow(`SELECT COUNT(*), MAX(updated) FROM diaries WHERE owner = ?`, owner).Scan(&count, &latest); err != nil {
		// Never return a value that could match a cached fingerprint.
		return "error:" + nowString()
	}
	return strconv.Itoa(count) + ":" + latest.String + ":" + strconv.FormatInt(s.diaryWriteCount(owner).Load(), 10)
}

// noteDiaryWrite records that one of owner's diaries changed.
func (s *Store) noteDiaryWrite(owner string) {
	s.diaryWriteCount(owner).Add(1)
}

func (s *Store) diaryWriteCount(owner string) *atomic.Int64 {
	counter, _ := s.diaryWrites.LoadOrStore(owner, new(atomic.Int64))
	return counter.(*atomic.Int64)
}

func scanDiary(row interface{ Scan(dest ...any) error }) (*Diary, error) {
	diary := &Diary{}
	err := row.Scan(&diary.Content, &diary.Created, &diary.Date, &diary.ID, &diary.Mood, &diary.Owner, &diary.Updated, &diary.Weather, &diary.Tags)
	if err != nil {
		return nil, err
	}
	return diary, nil
}

func scanDiaries(rows *sql.Rows) ([]*Diary, error) {
	items := make([]*Diary, 0)
	for rows.Next() {
		item := &Diary{}
		if err := rows.Scan(&item.Content, &item.Created, &item.Date, &item.ID, &item.Mood, &item.Owner, &item.Updated, &item.Weather, &item.Tags); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func dayRange(date string) (string, string) {
	return date + " 00:00:00.000Z", date + " 23:59:59.999Z"
}

func DateOnly(dateTime string) string {
	if len(dateTime) >= 10 {
		return dateTime[:10]
	}
	return dateTime
}

func (s *Store) GetSetting(userID, key string) (any, error) {
	var raw sql.NullString
	err := s.DB.QueryRow(`SELECT value FROM user_settings WHERE user = ? AND key = ?`, userID, key).Scan(&raw)
	if err != nil {
		return nil, err
	}
	if !raw.Valid || raw.String == "" || raw.String == "null" {
		return nil, nil
	}
	var value any
	if err := json.Unmarshal([]byte(raw.String), &value); err != nil {
		return raw.String, nil
	}
	return value, nil
}

// enabledSetting reads a switch that is on unless the user turned it off.
func (s *Store) enabledSetting(userID, key string) (bool, error) {
	value, err := s.GetSetting(userID, key)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	return value != false, nil
}

func (s *Store) SetSetting(userID, key string, value any, encrypted bool) error {
	id, err := GenerateID()
	if err != nil {
		return err
	}
	now := nowString()
	raw := encodeJSON(value)
	_, err = s.DB.Exec(`INSERT INTO user_settings(created, encrypted, id, key, updated, user, value) VALUES(?, ?, ?, ?, ?, ?, ?) ON CONFLICT(user, key) DO UPDATE SET value = excluded.value, encrypted = excluded.encrypted, updated = excluded.updated`, now, encrypted, id, key, now, userID, raw)
	return err
}

func (s *Store) DeleteSetting(userID, key string) error {
	_, err := s.DB.Exec(`DELETE FROM user_settings WHERE user = ? AND key = ?`, userID, key)
	return err
}

func (s *Store) GetSettings(userID string) (map[string]any, error) {
	rows, err := s.DB.Query(`SELECT key, value FROM user_settings WHERE user = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]any)
	for rows.Next() {
		var key string
		var raw sql.NullString
		if err := rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		if !raw.Valid || raw.String == "" || raw.String == "null" {
			result[key] = nil
			continue
		}
		var value any
		if err := json.Unmarshal([]byte(raw.String), &value); err != nil {
			result[key] = raw.String
		} else {
			result[key] = value
		}
	}
	return result, rows.Err()
}

func (s *Store) ValidateAPIToken(token string) (string, error) {
	rows, err := s.DB.Query(`
		SELECT token.user, token.value, enabled.value
		FROM user_settings token
		LEFT JOIN user_settings enabled ON enabled.user = token.user AND enabled.key = 'api.enabled'
		WHERE token.key = 'api.token'
	`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var userID string
		var tokenRaw sql.NullString
		var enabledRaw sql.NullString
		if err := rows.Scan(&userID, &tokenRaw, &enabledRaw); err != nil {
			return "", err
		}
		var stored string
		if tokenRaw.Valid {
			_ = json.Unmarshal([]byte(tokenRaw.String), &stored)
		}
		if stored == token {
			var enabled bool
			if enabledRaw.Valid {
				_ = json.Unmarshal([]byte(enabledRaw.String), &enabled)
			}
			if enabled {
				return userID, nil
			}
			return "", errors.New("api disabled")
		}
	}
	return "", rows.Err()
}

func (s *Store) ListMedia(owner string, page, perPage int) ([]MediaWithExpand, int, error) {
	if page <= 0 {
		page = 1
	}
	if perPage <= 0 {
		perPage = 50
	}
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM media WHERE owner = ? AND deleted = ''`, owner).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.Query(`SELECT `+mediaColumns+` FROM media WHERE owner = ? AND deleted = '' ORDER BY `+mediaTimelineOrder+` LIMIT ? OFFSET ?`, owner, perPage, (page-1)*perPage)
	if err != nil {
		return nil, 0, err
	}
	return s.expandMediaRows(owner, rows, total)
}

// expandMediaRows scans media rows and attaches the diaries each is linked
// to, as "expand.diary". It closes rows.
func (s *Store) expandMediaRows(owner string, rows *sql.Rows, total int) ([]MediaWithExpand, int, error) {
	defer rows.Close()
	items := make([]MediaWithExpand, 0)
	diaryIDs := make(map[string]struct{})
	for rows.Next() {
		media, err := scanMediaRow(rows)
		if err != nil {
			return nil, 0, err
		}
		item := MediaWithExpand{Media: *media}
		for _, diaryID := range media.Diary {
			diaryIDs[diaryID] = struct{}{}
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := rows.Close(); err != nil {
		return nil, 0, err
	}

	diariesByID := make(map[string]Diary, len(diaryIDs))
	for diaryID := range diaryIDs {
		diary, err := s.GetDiaryByID(diaryID)
		if err != nil || diary.Owner != owner {
			continue
		}
		diariesByID[diaryID] = *diary
	}

	for i := range items {
		if len(items[i].Diary) == 0 {
			continue
		}
		diaries := make([]Diary, 0, len(items[i].Diary))
		for _, diaryID := range items[i].Diary {
			if diary, ok := diariesByID[diaryID]; ok {
				diaries = append(diaries, diary)
			}
		}
		items[i].Expand = map[string]any{"diary": diaries}
	}

	return items, total, nil
}

func (s *Store) GetMedia(id, owner string) (*Media, error) {
	media, err := scanMedia(s.DB.QueryRow(`SELECT `+mediaColumns+` FROM media WHERE id = ?`, id))
	if err != nil {
		return nil, err
	}
	if owner != "" && media.Owner != owner {
		return nil, sql.ErrNoRows
	}
	return media, nil
}

func (s *Store) CreateMedia(owner, file, name, alt string, diary []string) (*Media, error) {
	id, err := GenerateID()
	if err != nil {
		return nil, err
	}
	return s.InsertImportedMedia(owner, id, file, name, alt, diary)
}

func (s *Store) InsertImportedMedia(owner, id, file, name, alt string, diary []string) (*Media, error) {
	if id == "" {
		return nil, fmt.Errorf("media id is required")
	}
	now := nowString()
	_, err := s.DB.Exec(`INSERT INTO media(alt, created, file, id, name, owner, updated, diary) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`, alt, now, file, id, name, owner, now, encodeJSON(diary))
	if err != nil {
		return nil, err
	}
	media, err := s.GetMedia(id, owner)
	if err != nil {
		return nil, err
	}
	// Date the image after the first of its entries that exists.
	for _, diaryID := range media.Diary {
		if err := s.setMediaDateIfEmpty(media, diaryID); err != nil || media.Date != "" {
			break
		}
	}
	return media, nil
}

func (s *Store) UpdateMediaDiary(id, owner string, diary []string) (*Media, error) {
	_, err := s.DB.Exec(`UPDATE media SET diary = ?, updated = ? WHERE id = ? AND owner = ?`, encodeJSON(diary), nowString(), id, owner)
	if err != nil {
		return nil, err
	}
	return s.GetMedia(id, owner)
}

func (s *Store) DeleteMedia(id, owner string) error {
	result, err := s.DB.Exec(`DELETE FROM media WHERE id = ? AND owner = ?`, id, owner)
	if err != nil {
		return err
	}
	affected, _ := result.RowsAffected()
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func scanMedia(row interface{ Scan(dest ...any) error }) (*Media, error) {
	var diaryRaw string
	media := &Media{}
	err := row.Scan(&media.Alt, &media.Created, &media.File, &media.ID, &media.Name, &media.Owner, &media.Updated, &diaryRaw,
		&media.Date, &media.Storage, &media.Deleted, &media.DeletedBy, &media.DeleteReason, &media.DeleteTrigger, &media.S3Prefix, &media.Live, &media.Poster, &media.S3Target)
	if err != nil {
		return nil, err
	}
	media.Diary = decodeStringSlice(diaryRaw)
	return media, nil
}

func scanMediaRow(rows *sql.Rows) (*Media, error) {
	return scanMedia(rows)
}

func (s *Store) MediaFilePath(media *Media) string {
	candidates := s.mediaFileCandidates(media)
	for _, candidate := range candidates {
		if fileExists(candidate) {
			return candidate
		}
	}
	return candidates[0]
}

func (s *Store) DefaultLocalMediaDir() string {
	return filepath.Join(s.DataDir, "storage", DefaultMediaCollectionID)
}

func (s *Store) mediaFileCandidates(media *Media) []string {
	candidates := []string{
		filepath.Join(s.DataDir, "storage", s.MediaCollectionID, media.ID, media.File),
		filepath.Join(s.DataDir, "storage", DefaultMediaCollectionID, media.ID, media.File),
	}
	if media != nil && media.Owner != "" {
		candidates = append([]string{filepath.Join(s.userLocalMediaDir(media.Owner), media.ID, media.File)}, candidates...)
	}
	return uniqueStrings(candidates)
}

// mediaObjectKeys lists the object keys a media file may live under: the
// prefix it was uploaded with, then the bucket's current prefix, then the
// root (PocketBase-era objects), each in the current and default collection.
func (s *Store) mediaObjectKeys(media *Media, cfg *LegacyS3Config) []string {
	prefixes := []string{}
	if media.Storage == MediaStorageS3 {
		prefixes = append(prefixes, media.S3Prefix)
	}
	if cfg != nil {
		prefixes = append(prefixes, cfg.Prefix)
	}
	prefixes = append(prefixes, "")
	keys := make([]string, 0, len(prefixes)*2)
	for _, prefix := range prefixes {
		for _, collection := range []string{s.MediaCollectionID, DefaultMediaCollectionID} {
			keys = append(keys, mediaObjectKey(prefix, collection, media))
		}
	}
	return uniqueStrings(keys)
}

func mediaObjectKey(prefix, collection string, media *Media) string {
	key := strings.Join([]string{collection, media.ID, media.File}, "/")
	if prefix == "" {
		return key
	}
	return prefix + "/" + key
}

// s3PrefixSegment is one folder name of an S3 prefix.
var s3PrefixSegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// NormalizeS3Prefix checks and tidies a bucket folder such as "diarum/media":
// surrounding slashes are dropped, backslashes count as slashes, and every
// folder name must start with a letter or digit and contain only letters,
// digits, dots, dashes and underscores. "" means the bucket root.
func NormalizeS3Prefix(prefix string) (string, error) {
	prefix = strings.Trim(strings.ReplaceAll(strings.TrimSpace(prefix), "\\", "/"), "/")
	if prefix == "" {
		return "", nil
	}
	if len(prefix) > 200 {
		return "", errors.New("the path prefix is longer than 200 characters")
	}
	for _, segment := range strings.Split(prefix, "/") {
		if !s3PrefixSegment.MatchString(segment) {
			return "", fmt.Errorf("invalid folder name %q in the path prefix: use letters, digits, dots, dashes and underscores, separated by /", segment)
		}
	}
	return prefix, nil
}

func (s *Store) NewMediaFilePath(mediaID, filename string) string {
	return filepath.Join(s.DataDir, "storage", DefaultMediaCollectionID, mediaID, filename)
}

func (s *Store) userLocalMediaDir(userID string) string {
	if strings.TrimSpace(userID) == "" {
		return s.DefaultLocalMediaDir()
	}
	value, err := s.GetSetting(userID, "image_upload.local.path")
	if err != nil {
		return s.DefaultLocalMediaDir()
	}
	path := strings.TrimSpace(anyToString(value))
	if path == "" {
		return s.DefaultLocalMediaDir()
	}
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(s.DataDir, path)
}

func (s *Store) imageUploadProvider(userID string) string {
	provider := strings.ToLower(strings.TrimSpace(s.userStringSetting(userID, "image_upload.provider")))
	switch provider {
	case "local", "s3", "chevereto":
		return provider
	default:
		if s.userBoolSetting(userID, "chevereto.enabled") {
			return "chevereto"
		}
		return "local"
	}
}

// Image S3 sources a user can choose (image_upload.s3.source).
const (
	ImageS3SourceCustom = "custom"
	ImageS3SourceSystem = "system"
)

// imageS3Source returns the user's image S3 source and, for the system
// source, the chosen service ID.
func (s *Store) imageS3Source(userID string) (source, systemID string) {
	if strings.TrimSpace(s.userStringSetting(userID, "image_upload.s3.source")) == ImageS3SourceSystem {
		return ImageS3SourceSystem, strings.TrimSpace(s.userStringSetting(userID, "image_upload.s3.system_id"))
	}
	return ImageS3SourceCustom, ""
}

// imageUploadS3 returns where a new image of userID goes on S3 and the
// target to record on it.
func (s *Store) imageUploadS3(userID string) (*LegacyS3Config, string, error) {
	source, systemID := s.imageS3Source(userID)
	if source == ImageS3SourceSystem {
		if s.SystemImageS3 == nil {
			return nil, "", fmt.Errorf("the system S3 storage is not available for images")
		}
		cfg, id, ok := s.SystemImageS3(systemID, userID, true)
		if !ok || cfg == nil {
			return nil, "", fmt.Errorf("the chosen system S3 storage is not available for images; pick another one in the image upload settings")
		}
		return cfg, MediaTargetSystemPrefix + id, nil
	}
	cfg := s.userS3Config(userID)
	if cfg == nil {
		return nil, "", fmt.Errorf("s3 settings are incomplete")
	}
	return cfg, "", nil
}

// mediaS3Config returns the S3 connection media lives on: the system
// service it was uploaded to, else its owner's own S3. nil when there is
// none.
func (s *Store) mediaS3Config(media *Media) *LegacyS3Config {
	if media == nil || strings.TrimSpace(media.Owner) == "" {
		return nil
	}
	if id, ok := strings.CutPrefix(media.S3Target, MediaTargetSystemPrefix); ok {
		if s.SystemImageS3 == nil {
			return nil
		}
		cfg, _, ok := s.SystemImageS3(id, media.Owner, false)
		if !ok {
			return nil
		}
		return cfg
	}
	return s.userS3Config(media.Owner)
}

func (s *Store) userS3Config(userID string) *LegacyS3Config {
	if strings.TrimSpace(userID) == "" {
		return nil
	}
	cfg := &LegacyS3Config{
		Enabled:        true,
		Bucket:         strings.TrimSpace(s.userStringSetting(userID, "image_upload.s3.bucket")),
		Region:         strings.TrimSpace(s.userStringSetting(userID, "image_upload.s3.region")),
		Endpoint:       strings.TrimSpace(s.userStringSetting(userID, "image_upload.s3.endpoint")),
		AccessKey:      strings.TrimSpace(s.userStringSetting(userID, "image_upload.s3.access_key")),
		Secret:         strings.TrimSpace(s.userStringSetting(userID, "image_upload.s3.secret")),
		ForcePathStyle: s.userBoolSetting(userID, "image_upload.s3.force_path_style"),
	}
	// An invalid stored prefix (never saved through the API) falls back to
	// the bucket root rather than writing to a surprising key.
	cfg.Prefix, _ = NormalizeS3Prefix(s.userStringSetting(userID, "image_upload.s3.prefix"))
	cfg.PublicURL, _ = NormalizeS3PublicURL(s.userStringSetting(userID, "image_upload.s3.public_url"))
	if cfg.Bucket == "" || cfg.Region == "" || cfg.AccessKey == "" || cfg.Secret == "" {
		return nil
	}
	return cfg
}

func (s *Store) userStringSetting(userID, key string) string {
	value, err := s.GetSetting(userID, key)
	if err != nil {
		return ""
	}
	return anyToString(value)
}

func (s *Store) userBoolSetting(userID, key string) bool {
	value, err := s.GetSetting(userID, key)
	if err != nil {
		return false
	}
	return anyToBool(value)
}

func anyToString(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case fmt.Stringer:
		return typed.String()
	default:
		return fmt.Sprint(typed)
	}
}

func anyToBool(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return strings.EqualFold(strings.TrimSpace(typed), "true")
	case float64:
		return typed != 0
	case int:
		return typed != 0
	default:
		return false
	}
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func (s *Store) ListConversations(owner string, limit int) ([]*Conversation, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.DB.Query(`SELECT created, id, owner, title, updated FROM ai_conversations WHERE owner = ? ORDER BY updated DESC LIMIT ?`, owner, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]*Conversation, 0)
	for rows.Next() {
		item := &Conversation{}
		if err := rows.Scan(&item.Created, &item.ID, &item.Owner, &item.Title, &item.Updated); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) GetConversation(id, owner string) (*Conversation, error) {
	item := &Conversation{}
	err := s.DB.QueryRow(`SELECT created, id, owner, title, updated FROM ai_conversations WHERE id = ?`, id).Scan(&item.Created, &item.ID, &item.Owner, &item.Title, &item.Updated)
	if err != nil {
		return nil, err
	}
	if owner != "" && item.Owner != owner {
		return nil, sql.ErrNoRows
	}
	return item, nil
}

func (s *Store) CreateConversation(owner, title string) (*Conversation, error) {
	id, err := GenerateID()
	if err != nil {
		return nil, err
	}
	return s.InsertImportedConversation(owner, id, title)
}

func (s *Store) InsertImportedConversation(owner, id, title string) (*Conversation, error) {
	if id == "" {
		return nil, fmt.Errorf("conversation id is required")
	}
	now := nowString()
	_, err := s.DB.Exec(`INSERT INTO ai_conversations(created, id, owner, title, updated) VALUES(?, ?, ?, ?, ?)`, now, id, owner, title, now)
	if err != nil {
		return nil, err
	}
	return s.GetConversation(id, owner)
}

func (s *Store) UpdateConversationTitle(id, owner, title string) (*Conversation, error) {
	_, err := s.DB.Exec(`UPDATE ai_conversations SET title = ?, updated = ? WHERE id = ? AND owner = ?`, title, nowString(), id, owner)
	if err != nil {
		return nil, err
	}
	return s.GetConversation(id, owner)
}

func (s *Store) DeleteConversation(id, owner string) error {
	result, err := s.DB.Exec(`DELETE FROM ai_conversations WHERE id = ? AND owner = ?`, id, owner)
	if err != nil {
		return err
	}
	affected, _ := result.RowsAffected()
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) ListMessages(conversationID string, limit int) ([]*Message, error) {
	var query string
	args := []any{conversationID}
	if limit > 0 {
		query = `SELECT content, conversation, created, id, owner, referenced_diaries, role, updated
			FROM (
				SELECT content, conversation, created, id, owner, referenced_diaries, role, updated, rowid
				FROM ai_messages
				WHERE conversation = ?
				ORDER BY created DESC, rowid DESC
				LIMIT ?
			)
			ORDER BY created ASC, rowid ASC`
		args = append(args, limit)
	} else {
		query = `SELECT content, conversation, created, id, owner, referenced_diaries, role, updated
			FROM ai_messages
			WHERE conversation = ?
			ORDER BY created ASC, rowid ASC`
	}
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]*Message, 0)
	for rows.Next() {
		item, err := scanMessageRow(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) CountMessages(conversationID string) (int, error) {
	var total int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM ai_messages WHERE conversation = ?`, conversationID).Scan(&total)
	return total, err
}

func (s *Store) CreateMessage(owner, conversationID, role, content string, referenced []string) (*Message, error) {
	id, err := GenerateID()
	if err != nil {
		return nil, err
	}
	msg, err := s.InsertImportedMessage(owner, id, conversationID, role, content, referenced)
	if err != nil {
		return nil, err
	}
	_, _ = s.DB.Exec(`UPDATE ai_conversations SET updated = ? WHERE id = ? AND owner = ?`, msg.Updated, conversationID, owner)
	return msg, nil
}

// DeleteMessagesFrom removes the target message and every subsequent message in
// the same conversation. Used to support regenerate and edit-and-resend flows.
func (s *Store) DeleteMessagesFrom(owner, conversationID, messageID string) (int64, error) {
	var created string
	var rowID int64
	err := s.DB.QueryRow(
		`SELECT created, rowid FROM ai_messages WHERE id = ? AND conversation = ? AND owner = ?`,
		messageID, conversationID, owner,
	).Scan(&created, &rowID)
	if err != nil {
		return 0, err
	}
	result, err := s.DB.Exec(
		`DELETE FROM ai_messages WHERE conversation = ? AND owner = ? AND (created > ? OR (created = ? AND rowid >= ?))`,
		conversationID, owner, created, created, rowID,
	)
	if err != nil {
		return 0, err
	}
	affected, _ := result.RowsAffected()
	_, _ = s.DB.Exec(`UPDATE ai_conversations SET updated = ? WHERE id = ? AND owner = ?`, nowString(), conversationID, owner)
	return affected, nil
}

func (s *Store) InsertImportedMessage(owner, id, conversationID, role, content string, referenced []string) (*Message, error) {
	if id == "" {
		return nil, fmt.Errorf("message id is required")
	}
	now := nowString()
	_, err := s.DB.Exec(`INSERT INTO ai_messages(content, conversation, created, id, owner, referenced_diaries, role, updated) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`, content, conversationID, now, id, owner, encodeJSON(referenced), role, now)
	if err != nil {
		return nil, err
	}
	return s.GetMessage(id)
}

func (s *Store) GetMessage(id string) (*Message, error) {
	return scanMessage(s.DB.QueryRow(`SELECT content, conversation, created, id, owner, referenced_diaries, role, updated FROM ai_messages WHERE id = ?`, id))
}

func scanMessage(row interface{ Scan(dest ...any) error }) (*Message, error) {
	var refs sql.NullString
	msg := &Message{}
	err := row.Scan(&msg.Content, &msg.Conversation, &msg.Created, &msg.ID, &msg.Owner, &refs, &msg.Role, &msg.Updated)
	if err != nil {
		return nil, err
	}
	if refs.Valid {
		msg.ReferencedDiaries = decodeStringSlice(refs.String)
	}
	return msg, nil
}

func scanMessageRow(rows *sql.Rows) (*Message, error) {
	return scanMessage(rows)
}

func (s *Store) InsertImportedDiary(owner, id, date, content, mood, weather string) (*Diary, error) {
	if id == "" {
		var err error
		id, err = GenerateID()
		if err != nil {
			return nil, err
		}
	}
	now := nowString()
	_, err := s.DB.Exec(`INSERT INTO diaries(content, created, date, id, mood, owner, updated, weather, tags) VALUES(?, ?, ?, ?, ?, ?, ?, ?, '[]')`, content, now, date+" 00:00:00.000Z", id, mood, owner, now, weather)
	if err != nil {
		return nil, err
	}
	if err := replaceDiaryImages(s.DB, owner, id, date, content); err != nil {
		return nil, err
	}
	s.noteDiaryWrite(owner)
	return s.GetDiaryByID(id)
}

func (s *Store) DiaryExistsByDate(owner, date string) bool {
	_, err := s.FindDiaryByDate(owner, date)
	return err == nil
}

// FindDiaryByDate returns owner's entry for a YYYY-MM-DD date.
func (s *Store) FindDiaryByDate(owner, date string) (*Diary, error) {
	start, end := dayRange(date)
	return s.GetDiaryByDate(owner, start, end)
}

func (s *Store) SaveUploadedFile(dst string, reader io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, reader)
	return err
}

func (s *Store) SaveUploadedMedia(media *Media, reader io.Reader) error {
	if media == nil {
		return fmt.Errorf("media is required")
	}
	if s.imageUploadProvider(media.Owner) == "s3" {
		cfg, target, err := s.imageUploadS3(media.Owner)
		if err != nil {
			return err
		}
		media.Storage, media.S3Prefix, media.S3Target = MediaStorageS3, cfg.Prefix, target
		if err := s.saveMediaToS3(cfg, media, reader); err != nil {
			return err
		}
		return s.setMediaStorage(media, MediaStorageS3, cfg.Prefix, target)
	}
	// Chevereto hosts images only: videos of its users are kept by Diarum.
	if s.imageUploadProvider(media.Owner) == "chevereto" && !media.IsVideo() {
		return fmt.Errorf("chevereto uploads must use the chevereto upload endpoint")
	}
	if err := s.SaveUploadedFile(filepath.Join(s.userLocalMediaDir(media.Owner), media.ID, media.File), reader); err != nil {
		return err
	}
	return s.setMediaStorage(media, MediaStorageLocal, "", "")
}

// NewS3Client builds a client for an S3-compatible endpoint. It returns nil
// when cfg is missing or disabled.
func NewS3Client(cfg *LegacyS3Config) (*awss3.Client, error) {
	if cfg == nil || !cfg.Enabled {
		return nil, nil
	}
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint != "" && !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(
		context.Background(),
		awsconfig.WithRegion(cfg.Region),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.Secret, "")),
	)
	if err != nil {
		return nil, err
	}
	return awss3.NewFromConfig(awsCfg, func(o *awss3.Options) {
		o.UsePathStyle = cfg.ForcePathStyle
		if endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
		}
	}), nil
}

func (s *Store) saveMediaToS3(cfg *LegacyS3Config, media *Media, reader io.Reader) error {
	client, err := NewS3Client(cfg)
	if err != nil {
		return err
	}
	input := &awss3.PutObjectInput{
		Bucket: aws.String(cfg.Bucket),
		Key:    aws.String(mediaObjectKey(s3UploadPrefix(media, cfg), DefaultMediaCollectionID, media)),
		Body:   reader,
		// Objects may be read straight from the bucket (public URL), so they
		// carry their type and, as media never changes, a long cache life.
		CacheControl: aws.String("public, max-age=31536000, immutable"),
	}
	if contentType := mime.TypeByExtension(strings.ToLower(filepath.Ext(media.File))); contentType != "" {
		input.ContentType = aws.String(contentType)
	}
	_, err = client.PutObject(context.Background(), input)
	return err
}

// s3UploadPrefix is the folder a new object for media goes to: the one its
// original was uploaded under, so variants sit next to it, else the current.
func s3UploadPrefix(media *Media, cfg *LegacyS3Config) string {
	if media.Storage == MediaStorageS3 {
		return media.S3Prefix
	}
	return cfg.Prefix
}

func (s *Store) initLegacyS3Client() error {
	client, err := NewS3Client(s.LegacyS3)
	if err != nil {
		return err
	}
	s.legacyS3Client = client
	return nil
}

func (s *Store) OpenMediaFile(media *Media) (io.ReadCloser, error) {
	for _, candidate := range s.mediaFileCandidates(media) {
		if !fileExists(candidate) {
			continue
		}
		file, err := os.Open(candidate)
		if err == nil {
			return file, nil
		}
	}
	if media != nil && media.Owner != "" {
		if cfg := s.mediaS3Config(media); cfg != nil {
			client, err := NewS3Client(cfg)
			if err != nil {
				return nil, err
			}
			reader, err := s.openMediaFromS3(client, cfg, media)
			if err == nil {
				return reader, nil
			}
			if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
	}
	if s.legacyS3Client == nil || s.LegacyS3 == nil {
		return nil, os.ErrNotExist
	}
	return s.openMediaFromS3(s.legacyS3Client, s.LegacyS3, media)
}

// DeleteMediaFile removes a media file and, best effort, its variants, live
// photo clip and video poster.
func (s *Store) DeleteMediaFile(media *Media) error {
	err := s.deleteMediaObject(media)
	if media != nil && imaging.Supported(media.File) {
		for _, v := range imaging.Variants {
			_ = s.deleteMediaObject(VariantMedia(media, v))
		}
	}
	if live := LiveMedia(media); live != nil {
		_ = s.deleteMediaObject(live)
	}
	if poster := PosterMedia(media); poster != nil {
		_ = s.deleteMediaObject(poster)
	}
	return err
}

func (s *Store) deleteMediaObject(media *Media) error {
	var firstErr error
	for _, candidate := range s.mediaFileCandidates(media) {
		if !fileExists(candidate) {
			continue
		}
		if err := os.Remove(candidate); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if media != nil && media.Owner != "" {
		if cfg := s.mediaS3Config(media); cfg != nil {
			client, err := NewS3Client(cfg)
			if err != nil {
				return err
			}
			if err := s.deleteMediaFromS3(client, cfg, media); err != nil && firstErr == nil && !errors.Is(err, os.ErrNotExist) {
				firstErr = err
			}
		}
	}
	if s.legacyS3Client != nil && s.LegacyS3 != nil {
		if err := s.deleteMediaFromS3(s.legacyS3Client, s.LegacyS3, media); err != nil && firstErr == nil && !errors.Is(err, os.ErrNotExist) {
			firstErr = err
		}
	}
	return firstErr
}

func (s *Store) openMediaFromS3(client *awss3.Client, cfg *LegacyS3Config, media *Media) (io.ReadCloser, error) {
	if client == nil || cfg == nil {
		return nil, os.ErrNotExist
	}
	var lastErr error
	for _, key := range s.mediaObjectKeys(media, cfg) {
		result, err := client.GetObject(context.Background(), &awss3.GetObjectInput{
			Bucket: aws.String(cfg.Bucket),
			Key:    aws.String(key),
		})
		if err == nil {
			return result.Body, nil
		}
		lastErr = err
		var noSuchKey *awstypes.NoSuchKey
		if errors.As(err, &noSuchKey) {
			continue
		}
	}
	if lastErr != nil {
		var noSuchKey *awstypes.NoSuchKey
		if errors.As(lastErr, &noSuchKey) {
			return nil, os.ErrNotExist
		}
		return nil, lastErr
	}
	return nil, os.ErrNotExist
}

func (s *Store) deleteMediaFromS3(client *awss3.Client, cfg *LegacyS3Config, media *Media) error {
	if client == nil || cfg == nil {
		return nil
	}
	var firstErr error
	for _, key := range s.mediaObjectKeys(media, cfg) {
		_, err := client.DeleteObject(context.Background(), &awss3.DeleteObjectInput{
			Bucket: aws.String(cfg.Bucket),
			Key:    aws.String(key),
		})
		if err == nil {
			continue
		}
		var noSuchKey *awstypes.NoSuchKey
		if errors.As(err, &noSuchKey) {
			continue
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func SafeFilename(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	name = strings.ReplaceAll(name, "\x00", "")
	if name == "." || name == "" {
		return "upload"
	}
	return name
}

func TotalPages(total, perPage int) int {
	if perPage <= 0 {
		return 0
	}
	pages := total / perPage
	if total%perPage != 0 {
		pages++
	}
	return pages
}

func NormalizeDate(date string) string {
	return DateOnly(date)
}

func IsNoRows(err error) bool {
	return errors.Is(err, sql.ErrNoRows)
}

func Errorf(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}
