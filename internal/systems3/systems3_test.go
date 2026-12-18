package systems3

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/songtianlun/diarum/internal/backup"
)

type memSettings struct {
	mu     sync.Mutex
	values map[string]string
	getErr error
	setErr error
}

func (m *memSettings) GetSystemSetting(key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.getErr != nil {
		return "", false, m.getErr
	}
	v, ok := m.values[key]
	return v, ok, nil
}

func (m *memSettings) SetSystemSetting(key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.setErr != nil {
		return m.setErr
	}
	if m.values == nil {
		m.values = map[string]string{}
	}
	m.values[key] = value
	return nil
}

func conn() backup.S3Config {
	return backup.S3Config{Bucket: "b", Region: "r", AccessKey: "ak", Secret: "sk"}
}

func memFactory(bucket *backup.MemoryStore) ObjectStoreFactory {
	return func(backup.S3Config) (backup.ObjectStore, error) { return bucket, nil }
}

func entry(name string, uses Uses) Entry {
	return Entry{Name: name, S3: conn(), Uses: uses}
}

func TestEmptyRegistry(t *testing.T) {
	s := New(nil, nil)
	if got := s.List(); len(got) != 0 {
		t.Fatalf("list = %v", got)
	}
	if _, ok := s.For("", UseLogs, FolderAudit); ok {
		t.Fatal("no service offered")
	}
	if _, ok := s.Func(UseBackups, FolderUserBackups)("x"); ok {
		t.Fatal("no service offered")
	}
	if got := s.ResolveID("", UseImages); got != "" {
		t.Fatalf("resolve = %q", got)
	}
	if got := s.Options(UseImages, FolderImages, nil); len(got) != 0 {
		t.Fatalf("options = %v", got)
	}
}

func TestMigratesLegacySystemS3(t *testing.T) {
	store := &memSettings{values: map[string]string{
		LegacySettingsKey: `{"s3":{"bucket":"b","region":"r","access_key":"ak","secret":"sk","prefix":"/acme/"},"allow_user_backups":true}`,
	}}
	s := New(store, nil)
	list := s.List()
	if len(list) != 1 || list[0].ID != LegacyID || list[0].S3.Prefix != "acme" || !list[0].Uses.Logs || !list[0].Uses.Backups || list[0].Uses.Images {
		t.Fatalf("migrated = %+v", list)
	}
	if _, ok := store.values[SettingsKey]; !ok {
		t.Fatal("migration not saved")
	}
	if _, ok := store.values[LegacySettingsKey]; !ok {
		t.Fatal("legacy setting removed")
	}
	// Settings without an ID mean the migrated service.
	cfg, ok := s.For("", UseLogs, FolderAudit)
	if !ok || cfg.Prefix != "acme/audit" || cfg.Secret != "sk" {
		t.Fatalf("for = %+v %v", cfg, ok)
	}
	if cfg, ok := s.Func(UseBackups, FolderUserBackups)(""); !ok || cfg.Prefix != "acme/user-backups" {
		t.Fatalf("backups = %+v %v", cfg, ok)
	}
	if _, ok := s.For("", UseImages, FolderImages); ok {
		t.Fatal("images were never offered")
	}
	// A second start reads the saved services, not the legacy setting.
	store.values[LegacySettingsKey] = `{"s3":{"bucket":"other","region":"r","access_key":"ak","secret":"sk"}}`
	if again := New(store, nil).List(); len(again) != 1 || again[0].S3.Bucket != "b" {
		t.Fatalf("restart = %+v", again)
	}
}

func TestMigrationSkipsIncompleteLegacy(t *testing.T) {
	for _, raw := range []string{`{"s3":{"bucket":"b"}}`, `{bad`} {
		store := &memSettings{values: map[string]string{LegacySettingsKey: raw}}
		if got := New(store, nil).List(); len(got) != 0 {
			t.Fatalf("%s migrated = %v", raw, got)
		}
	}
}

func TestCreateUpdateDelete(t *testing.T) {
	store := &memSettings{}
	s := New(store, nil)
	if _, err := s.Create(Entry{S3: conn()}); err == nil {
		t.Fatal("nameless service accepted")
	}
	if _, err := s.Create(Entry{Name: "x", S3: backup.S3Config{Bucket: "b"}}); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("partial = %v", err)
	}
	if _, err := s.Create(Entry{Name: "x", S3: conn(), PublicURL: "ftp://cdn"}); err == nil {
		t.Fatal("bad public URL accepted")
	}
	a, err := s.Create(Entry{Name: " Images ", S3: conn(), PublicURL: "https://cdn.example.com/", Uses: Uses{Images: true}})
	if err != nil || a.ID == "" || a.Name != "Images" || a.S3.Prefix != DefaultPrefix || a.PublicURL != "https://cdn.example.com" || a.Created == "" {
		t.Fatalf("create = %+v %v", a, err)
	}
	b, err := s.Create(entry("Logs", Uses{Logs: true, Backups: true}))
	if err != nil || b.ID == a.ID {
		t.Fatalf("create b = %+v %v", b, err)
	}
	// Without a default service, an empty ID means the first one offered.
	if got := s.ResolveID("", UseLogs); got != b.ID {
		t.Fatalf("resolve = %q", got)
	}
	if got := s.ResolveID("", UseImages); got != a.ID {
		t.Fatalf("resolve images = %q", got)
	}
	if _, ok := s.For(a.ID, UseLogs, FolderAudit); ok {
		t.Fatal("use not offered")
	}
	cfg, ok := s.For(a.ID, UseImages, FolderImages)
	if !ok || cfg.Prefix != "diarum/images" {
		t.Fatalf("for = %+v %v", cfg, ok)
	}
	opts := s.Options(UseBackups, FolderUserBackups, func(p string) string { return p + "/u1/" })
	if len(opts) != 1 || opts[0].ID != b.ID || opts[0].Path != "diarum/user-backups/u1/" || opts[0].Name != "Logs" {
		t.Fatalf("options = %+v", opts)
	}

	// An empty secret keeps the stored one.
	next := entry("Logs 2", Uses{Logs: true})
	next.S3.Secret = ""
	next.S3.Prefix = "team"
	updated, err := s.Update(b.ID, next)
	if err != nil || updated.S3.Secret != "sk" || updated.Name != "Logs 2" || updated.Created != b.Created || updated.Uses.Backups {
		t.Fatalf("update = %+v %v", updated, err)
	}
	if _, err := s.Update("nope", next); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update unknown = %v", err)
	}
	// Locate ignores uses: data already written stays reachable.
	if _, cfg, ok := s.Locate(b.ID, FolderUserBackups); !ok || cfg.Prefix != "team/user-backups" {
		t.Fatalf("locate = %+v %v", cfg, ok)
	}

	reloaded := New(store, nil).List()
	if len(reloaded) != 2 || reloaded[1].S3.Secret != "sk" || reloaded[1].S3.Prefix != "team" {
		t.Fatalf("reloaded = %+v", reloaded)
	}
	if err := s.Delete(a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice = %v", err)
	}
	if got := New(store, nil).List(); len(got) != 1 || got[0].ID != b.ID {
		t.Fatalf("after delete = %+v", got)
	}
}

func TestStoreErrors(t *testing.T) {
	store := &memSettings{getErr: errors.New("db down")}
	if got := New(store, nil).List(); len(got) != 0 {
		t.Fatalf("list = %v", got)
	}
	store = &memSettings{values: map[string]string{SettingsKey: `{bad`}}
	if got := New(store, nil).List(); len(got) != 0 {
		t.Fatalf("unreadable = %v", got)
	}
	store = &memSettings{}
	s := New(store, nil)
	store.setErr = errors.New("read only")
	if _, err := s.Create(entry("x", Uses{})); err == nil || len(s.List()) != 0 {
		t.Fatalf("create = %v %v", err, s.List())
	}
	store.setErr = nil
	e, _ := s.Create(entry("x", Uses{}))
	store.setErr = errors.New("read only")
	if _, err := s.Update(e.ID, entry("y", Uses{})); err == nil || s.List()[0].Name != "x" {
		t.Fatalf("update = %v", err)
	}
	if err := s.Delete(e.ID); err == nil || len(s.List()) != 1 {
		t.Fatalf("delete = %v", err)
	}
}

func TestNilService(t *testing.T) {
	var s *Service
	if len(s.List()) != 0 {
		t.Fatal("nil list")
	}
	if _, ok := s.For("", UseLogs, FolderAudit); ok {
		t.Fatal("nil service offered")
	}
	if _, err := s.Create(entry("x", Uses{})); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("create = %v", err)
	}
	if _, err := s.Update("x", entry("x", Uses{})); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("update = %v", err)
	}
	if err := s.Delete("x"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("delete = %v", err)
	}
	if err := s.Test(context.Background(), "", entry("x", Uses{})); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("test = %v", err)
	}
	if _, err := s.Prepared("", entry("x", Uses{})); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("prepared = %v", err)
	}
}

func TestUses(t *testing.T) {
	u := Uses{Images: true, Logs: true}
	if !u.Has(UseImages) || u.Has(UseBackups) || u.Has("other") {
		t.Fatal("has")
	}
	if got := u.List(); len(got) != 2 || got[0] != UseImages || got[1] != UseLogs {
		t.Fatalf("list = %v", got)
	}
}

func TestConnectionTest(t *testing.T) {
	bucket := backup.NewMemoryStore()
	s := New(&memSettings{}, memFactory(bucket))
	ctx := context.Background()
	if err := s.Test(ctx, "", Entry{}); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("empty = %v", err)
	}
	if err := s.Test(ctx, "", Entry{S3: backup.S3Config{Bucket: "b"}}); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("partial = %v", err)
	}
	if err := s.Test(ctx, "", Entry{S3: conn()}); err != nil {
		t.Fatal(err)
	}
	if keys := bucket.Keys(); len(keys) != 0 {
		t.Fatalf("probe left behind: %v", keys)
	}
	// An empty secret tests with the stored one.
	saved, err := s.Create(entry("x", Uses{}))
	if err != nil {
		t.Fatal(err)
	}
	keep := Entry{S3: conn()}
	keep.S3.Secret = ""
	var seen backup.S3Config
	s.factory = func(cfg backup.S3Config) (backup.ObjectStore, error) { seen = cfg; return bucket, nil }
	if err := s.Test(ctx, saved.ID, keep); err != nil || seen.Secret != "sk" || seen.Prefix != DefaultPrefix {
		t.Fatalf("stored secret = %+v %v", seen, err)
	}

	for name, mutate := range map[string]func(){
		"write":  func() { bucket.FailPut = func(string) error { return errors.New("x") } },
		"read":   func() { bucket.FailGet = func(string) error { return errors.New("x") } },
		"list":   func() { bucket.FailList = func(string) error { return errors.New("x") } },
		"delete": func() { bucket.FailDelete = func(string) error { return errors.New("x") } },
	} {
		s.factory = memFactory(bucket)
		bucket.FailPut, bucket.FailGet, bucket.FailList, bucket.FailDelete = nil, nil, nil, nil
		mutate()
		if err := s.Test(ctx, "", Entry{S3: conn()}); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("%s failure = %v", name, err)
		}
	}
	s.factory = func(backup.S3Config) (backup.ObjectStore, error) { return nil, errors.New("bad endpoint") }
	if err := s.Test(ctx, "", Entry{S3: conn()}); err == nil || !strings.Contains(err.Error(), "connect") {
		t.Fatalf("connect = %v", err)
	}
	s.factory = func(backup.S3Config) (backup.ObjectStore, error) { return mismatch{backup.NewMemoryStore()}, nil }
	if err := s.Test(ctx, "", Entry{S3: conn()}); err == nil || !strings.Contains(err.Error(), "did not match") {
		t.Fatalf("mismatch = %v", err)
	}
}

// mismatch returns other content than was written.
type mismatch struct{ *backup.MemoryStore }

func (m mismatch) Get(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("other")), nil
}

func TestPreparedAndLocate(t *testing.T) {
	s := New(&memSettings{}, nil)
	saved, err := s.Create(entry("x", Uses{Images: true}))
	if err != nil {
		t.Fatal(err)
	}
	next := entry(" y ", Uses{})
	next.S3.Secret = ""
	got, err := s.Prepared(saved.ID, next)
	if err != nil || got.Name != "y" || got.S3.Secret != "sk" {
		t.Fatalf("prepared = %+v %v", got, err)
	}
	if _, err := s.Prepared("", next); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("new without secret = %v", err)
	}
	if len(s.List()) != 1 || s.List()[0].Name != "x" {
		t.Fatal("prepared stored something")
	}
	if _, _, ok := s.Locate("nope", FolderImages); ok {
		t.Fatal("unknown located")
	}
	if e, cfg, ok := s.Locate(saved.ID, FolderImages); !ok || e.ID != saved.ID || cfg.Prefix != "diarum/images" {
		t.Fatalf("locate = %+v %v", cfg, ok)
	}
	if _, err := s.Create(Entry{Name: strings.Repeat("n", 61), S3: conn()}); err == nil {
		t.Fatal("long name accepted")
	}
	// Without a store, changes stay in memory.
	mem := New(nil, nil)
	if _, err := mem.Create(entry("m", Uses{})); err != nil || len(mem.List()) != 1 {
		t.Fatalf("memory = %v %v", err, mem.List())
	}
}
