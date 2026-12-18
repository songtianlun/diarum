// Package systems3 holds the system S3 services an administrator manages in
// the admin console (Admin → S3 storage). Each service is one S3 connection
// with a global prefix and a list of uses it is offered for: user images,
// user backups and the system log archives (audit log and visitor
// statistics). Wherever an S3 destination is chosen, a service offered for
// that use can be picked instead of entering a custom connection.
//
// Everything a service stores is written below its global prefix (default
// "diarum"), each use in its own folder:
//
//	<prefix>/audit/YYYY-MM-DD.log.gz
//	<prefix>/visits/YYYY/YYYY-MM-DD.jsonl.gz
//	<prefix>/user-backups/<user id>/<backup id>.zip
//	<prefix>/images/<user id>/<collection>/<media id>/<file>
package systems3

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/songtianlun/diarum/internal/backup"
	"github.com/songtianlun/diarum/internal/logger"
	"github.com/songtianlun/diarum/internal/store"
)

// SettingsKey is the system setting holding the services.
const SettingsKey = "system.s3.services"

// LegacySettingsKey held the single system S3 of earlier versions. It is
// read once to migrate and then left untouched.
const LegacySettingsKey = "system.s3"

// LegacyID is the ID the migrated single system S3 gets. Settings saved
// before there were several services choose "system" without an ID; they
// mean this one.
const LegacyID = "default"

// DefaultPrefix is the global prefix used until an admin sets one.
const DefaultPrefix = "diarum"

// MaxServices bounds how many services can be added.
const MaxServices = 50

// Folders below the global prefix, one per use.
const (
	FolderAudit       = "audit"
	FolderVisits      = "visits"
	FolderUserBackups = "user-backups"
	FolderImages      = "images"
)

// What a service can be offered for.
const (
	UseImages  = "images"
	UseBackups = "backups"
	UseLogs    = "logs"
)

const probeName = ".diarum-system-s3-test"

var (
	// ErrIncomplete is returned when part of a connection is missing.
	ErrIncomplete = errors.New("bucket, region, access key and secret are all required")
	// ErrNotFound is returned for an unknown service ID.
	ErrNotFound = errors.New("system S3 service not found")
	// ErrUnavailable is returned by a nil *Service.
	ErrUnavailable = errors.New("system S3 is unavailable")
)

// SettingsStore persists the settings.
type SettingsStore interface {
	GetSystemSetting(key string) (string, bool, error)
	SetSystemSetting(key, value string) error
}

// ObjectStoreFactory connects to an S3 destination.
type ObjectStoreFactory func(cfg backup.S3Config) (backup.ObjectStore, error)

// Uses lists what a service is offered for.
type Uses struct {
	// Images: users can store uploaded images on it.
	Images bool `json:"images"`
	// Backups: users can send their backups to it.
	Backups bool `json:"backups"`
	// Logs: the audit log and visitor statistics archives can use it.
	Logs bool `json:"logs"`
}

// Has reports whether use is enabled.
func (u Uses) Has(use string) bool {
	switch use {
	case UseImages:
		return u.Images
	case UseBackups:
		return u.Backups
	case UseLogs:
		return u.Logs
	}
	return false
}

// List returns the enabled uses in a fixed order.
func (u Uses) List() []string {
	out := []string{}
	for _, use := range []string{UseImages, UseBackups, UseLogs} {
		if u.Has(use) {
			out = append(out, use)
		}
	}
	return out
}

// Entry is one system S3 service. S3.Prefix is its global prefix.
type Entry struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	S3   backup.S3Config `json:"s3"`
	// PublicURL, when set, is where the bucket root can be read publicly (a
	// CDN or custom domain); images stored here are then linked directly.
	PublicURL string `json:"public_url"`
	Uses      Uses   `json:"uses"`
	Created   string `json:"created"`
	Updated   string `json:"updated"`
}

// Configured reports whether a complete connection is set.
func (e Entry) Configured() bool {
	return e.S3.Complete()
}

// Prefix returns the folder one use writes under, e.g. "diarum/audit".
func (e Entry) Prefix(folder string) string {
	return backup.JoinPrefix(e.S3.Prefix, folder)
}

func (e Entry) normalized() Entry {
	e.ID = strings.TrimSpace(e.ID)
	e.Name = strings.TrimSpace(e.Name)
	e.S3 = e.S3.Normalized()
	if e.S3.Prefix == "" {
		e.S3.Prefix = DefaultPrefix
	}
	e.PublicURL = strings.TrimRight(strings.TrimSpace(e.PublicURL), "/")
	if url, err := store.NormalizeS3PublicURL(e.PublicURL); err == nil {
		e.PublicURL = url
	}
	return e
}

func (e Entry) validate() error {
	if e.Name == "" {
		return errors.New("a name is required")
	}
	if len([]rune(e.Name)) > 60 {
		return errors.New("the name is longer than 60 characters")
	}
	if !e.S3.Complete() {
		return ErrIncomplete
	}
	if _, err := store.NormalizeS3PublicURL(e.PublicURL); err != nil {
		return err
	}
	return nil
}

// Option is a service as offered to the people who pick one: no
// connection details.
type Option struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Path is where the use writes on it, e.g. "diarum/audit/".
	Path string `json:"path"`
}

type stored struct {
	Services []Entry `json:"services"`
}

// legacySettings is the single system S3 of earlier versions.
type legacySettings struct {
	S3               backup.S3Config `json:"s3"`
	AllowUserBackups bool            `json:"allow_user_backups"`
}

// Service keeps the current services. It is safe for concurrent use; a nil
// *Service behaves as one without services.
type Service struct {
	store   SettingsStore
	factory ObjectStoreFactory
	now     func() time.Time

	mu      sync.RWMutex
	entries []Entry
}

// New loads the stored services, migrating the single system S3 of
// earlier versions on first start. factory may be nil.
func New(store SettingsStore, factory ObjectStoreFactory) *Service {
	if factory == nil {
		factory = backup.NewS3Store
	}
	s := &Service{store: store, factory: factory, now: time.Now}
	if store == nil {
		return s
	}
	raw, ok, err := store.GetSystemSetting(SettingsKey)
	if err != nil {
		logger.Error("[SystemS3] load services failed, the system S3 is unavailable: %v", err)
		return s
	}
	if ok {
		var data stored
		if err := json.Unmarshal([]byte(raw), &data); err != nil {
			logger.Error("[SystemS3] services are unreadable, the system S3 is unavailable: %v", err)
			return s
		}
		for _, e := range data.Services {
			if e = e.normalized(); e.ID != "" {
				s.entries = append(s.entries, e)
			}
		}
		return s
	}
	s.migrate()
	return s
}

// migrate turns the single system S3 of earlier versions into the service
// LegacyID, keeping what it was used for: the log archives could always
// choose it, user backups when the admin offered it.
func (s *Service) migrate() {
	raw, ok, err := s.store.GetSystemSetting(LegacySettingsKey)
	if err != nil || !ok {
		return
	}
	var legacy legacySettings
	if err := json.Unmarshal([]byte(raw), &legacy); err != nil {
		logger.Error("[SystemS3] legacy system S3 is unreadable, not migrated: %v", err)
		return
	}
	if !legacy.S3.Normalized().Complete() {
		return
	}
	now := s.stamp()
	entry := Entry{
		ID:      LegacyID,
		Name:    "System S3",
		S3:      legacy.S3,
		Uses:    Uses{Logs: true, Backups: legacy.AllowUserBackups},
		Created: now,
		Updated: now,
	}.normalized()
	if err := s.persist([]Entry{entry}); err != nil {
		logger.Error("[SystemS3] migrating the legacy system S3 failed, it stays in use without being saved: %v", err)
	} else {
		logger.Info("[SystemS3] migrated the system S3 to the service %q", LegacyID)
	}
	s.entries = []Entry{entry}
}

func (s *Service) stamp() string {
	return s.now().UTC().Format(time.RFC3339)
}

func (s *Service) persist(entries []Entry) error {
	if s.store == nil {
		return nil
	}
	if entries == nil {
		entries = []Entry{}
	}
	raw, err := json.Marshal(stored{Services: entries})
	if err != nil {
		return err
	}
	return s.store.SetSystemSetting(SettingsKey, string(raw))
}

// List returns every service, secrets included.
func (s *Service) List() []Entry {
	if s == nil {
		return []Entry{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Entry{}, s.entries...)
}

// Get returns one service; an empty id means LegacyID.
func (s *Service) Get(id string) (Entry, bool) {
	if id = strings.TrimSpace(id); id == "" {
		id = LegacyID
	}
	for _, e := range s.List() {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

// ResolveID turns a stored service ID into the one meant: an empty ID (a
// setting saved before there were several services, or never chosen)
// means LegacyID while it exists, else the first service offered for use.
// The result may name no service.
func (s *Service) ResolveID(id, use string) string {
	if id = strings.TrimSpace(id); id != "" {
		return id
	}
	if _, ok := s.Get(LegacyID); ok {
		return LegacyID
	}
	for _, e := range s.List() {
		if e.Configured() && e.Uses.Has(use) {
			return e.ID
		}
	}
	return ""
}

// For returns the connection of service id for one use, with Prefix set to
// that use's folder below the global prefix. ok is false unless the
// service exists, is complete and is offered for use.
func (s *Service) For(id, use, folder string) (backup.S3Config, bool) {
	e, ok := s.Get(s.ResolveID(id, use))
	if !ok || !e.Configured() || !e.Uses.Has(use) {
		return backup.S3Config{}, false
	}
	cfg := e.S3
	cfg.Prefix = e.Prefix(folder)
	return cfg, true
}

// Locate is For without the use check: it reaches data already written to
// a service, such as images uploaded before the use was switched off.
func (s *Service) Locate(id, folder string) (Entry, backup.S3Config, bool) {
	e, ok := s.Get(id)
	if !ok || !e.Configured() {
		return Entry{}, backup.S3Config{}, false
	}
	cfg := e.S3
	cfg.Prefix = e.Prefix(folder)
	return e, cfg, true
}

// Func returns For(id, use, folder) as a backup.SystemS3Func.
func (s *Service) Func(use, folder string) backup.SystemS3Func {
	return func(id string) (backup.S3Config, bool) { return s.For(id, use, folder) }
}

// Options lists the services offered for use, with the folder the use
// writes under on each (path receives that folder's prefix).
func (s *Service) Options(use, folder string, path func(prefix string) string) []Option {
	out := []Option{}
	for _, e := range s.List() {
		if !e.Configured() || !e.Uses.Has(use) {
			continue
		}
		p := e.Prefix(folder) + "/"
		if path != nil {
			p = path(e.Prefix(folder))
		}
		out = append(out, Option{ID: e.ID, Name: e.Name, Path: p})
	}
	return out
}

// prepare fills in the stored secret when next leaves it empty (clients
// never see it), then normalizes and validates the result.
func (s *Service) prepare(id string, next Entry) (Entry, error) {
	next.S3 = next.S3.Normalized()
	if next.S3.Secret == "" && id != "" {
		if previous, ok := s.Get(id); ok {
			next.S3.Secret = previous.S3.Secret
		}
	}
	next = next.normalized()
	return next, next.validate()
}

func newID() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "s3_" + hex.EncodeToString(b), nil
}

// Create validates, stores and returns a new service.
func (s *Service) Create(next Entry) (Entry, error) {
	if s == nil {
		return next, ErrUnavailable
	}
	next, err := s.prepare("", next)
	if err != nil {
		return next, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.entries) >= MaxServices {
		return next, fmt.Errorf("at most %d system S3 services can be added", MaxServices)
	}
	if next.ID, err = newID(); err != nil {
		return next, err
	}
	next.Created, next.Updated = s.stamp(), s.stamp()
	entries := append(append([]Entry{}, s.entries...), next)
	if err := s.persist(entries); err != nil {
		return next, err
	}
	s.entries = entries
	return next, nil
}

// Update validates, stores and returns a changed service. An empty secret
// keeps the stored one.
func (s *Service) Update(id string, next Entry) (Entry, error) {
	if s == nil {
		return next, ErrUnavailable
	}
	if e, ok := s.Get(id); !ok || e.ID != id {
		return next, ErrNotFound
	}
	next, err := s.prepare(id, next)
	if err != nil {
		return next, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, e := range s.entries {
		if e.ID != id {
			continue
		}
		next.ID, next.Created, next.Updated = e.ID, e.Created, s.stamp()
		entries := append([]Entry{}, s.entries...)
		entries[i] = next
		if err := s.persist(entries); err != nil {
			return e, err
		}
		s.entries = entries
		return next, nil
	}
	return next, ErrNotFound
}

// Delete removes a service. Callers check that nothing uses it first.
func (s *Service) Delete(id string) error {
	if s == nil {
		return ErrUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, e := range s.entries {
		if e.ID != id {
			continue
		}
		entries := append(append([]Entry{}, s.entries[:i]...), s.entries[i+1:]...)
		if err := s.persist(entries); err != nil {
			return err
		}
		s.entries = entries
		return nil
	}
	return ErrNotFound
}

// Prepared returns next as Update(id, next) would store it, without storing
// it; id may be empty for a new service.
func (s *Service) Prepared(id string, next Entry) (Entry, error) {
	if s == nil {
		return next, ErrUnavailable
	}
	return s.prepare(id, next)
}

// Test checks that next (an empty secret meaning the stored one of service
// id, which may be empty for a new service) can write, read, list and
// delete below its global prefix.
func (s *Service) Test(ctx context.Context, id string, next Entry) error {
	if s == nil {
		return ErrUnavailable
	}
	next.S3 = next.S3.Normalized()
	if next.S3.Secret == "" && id != "" {
		if previous, ok := s.Get(id); ok {
			next.S3.Secret = previous.S3.Secret
		}
	}
	next = next.normalized()
	if !next.Configured() {
		return ErrIncomplete
	}
	return probe(ctx, s.factory, next.S3)
}

func probe(ctx context.Context, factory ObjectStoreFactory, cfg backup.S3Config) error {
	store, err := factory(cfg)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	prefix := backup.JoinPrefix(cfg.Prefix) + "/"
	key := prefix + probeName
	payload := "diarum system S3 test " + time.Now().UTC().Format(time.RFC3339)
	if err := store.Put(ctx, key, strings.NewReader(payload), "text/plain"); err != nil {
		return fmt.Errorf("write failed: %w", err)
	}
	defer func() { _ = store.Delete(context.Background(), key) }()
	rc, err := store.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("read failed: %w", err)
	}
	got, err := io.ReadAll(io.LimitReader(rc, 1024))
	_ = rc.Close()
	if err != nil || string(got) != payload {
		return errors.New("read failed: object content did not match")
	}
	if _, err := store.List(ctx, prefix); err != nil {
		return fmt.Errorf("list failed: %w", err)
	}
	if err := store.Delete(ctx, key); err != nil {
		return fmt.Errorf("delete failed: %w", err)
	}
	return nil
}
