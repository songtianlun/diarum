package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/labstack/echo/v5"

	"github.com/songtianlun/diarum/internal/audit"
	"github.com/songtianlun/diarum/internal/auth"

	"github.com/songtianlun/diarum/internal/logger"
	"github.com/songtianlun/diarum/internal/store"
)

type failingWriter struct{}

func (failingWriter) Write(p []byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestGetDataDir(t *testing.T) {
	t.Setenv("DIARUM_DATA_PATH", "")
	t.Setenv("DIARIA_DATA_PATH", "")
	if got := getDataDir(); got != "./diarum_data" {
		t.Fatalf("getDataDir default = %q, want ./diarum_data", got)
	}

	t.Setenv("DIARIA_DATA_PATH", "/legacy")
	if got := getDataDir(); got != "/legacy" {
		t.Fatalf("getDataDir legacy env = %q, want /legacy", got)
	}

	t.Setenv("DIARUM_DATA_PATH", "/preferred")
	if got := getDataDir(); got != "/preferred" {
		t.Fatalf("getDataDir preferred env = %q, want /preferred", got)
	}
}

func TestServeSPA(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html":          &fstest.MapFile{Data: []byte("root-index")},
		"assets/app.js":       &fstest.MapFile{Data: []byte("console.log('ok')")},
		"nested/index.html":   &fstest.MapFile{Data: []byte("nested-index")},
		"nested/ignored.txt":  &fstest.MapFile{Data: []byte("ignored")},
		"not-a-dir/file.html": &fstest.MapFile{Data: []byte("file-html")},
	}

	tests := []struct {
		name       string
		path       string
		wantStatus int
		wantBody   string
		wantErr    error
	}{
		{name: "api path", path: "/api/v1/test", wantErr: echo.ErrNotFound},
		{name: "exact file", path: "/assets/app.js", wantStatus: http.StatusOK, wantBody: "console.log('ok')"},
		{name: "directory index", path: "/nested/", wantStatus: http.StatusOK, wantBody: "nested-index"},
		{name: "fallback index", path: "/missing", wantStatus: http.StatusOK, wantBody: "root-index"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := echo.New()
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			rec := httptest.NewRecorder()
			c := e.NewContext(req, rec)

			err := serveSPA(c, fs.FS(fsys))
			if tt.wantErr != nil {
				if err != tt.wantErr {
					t.Fatalf("serveSPA error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("serveSPA: %v", err)
			}
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if body := rec.Body.String(); body != tt.wantBody {
				t.Fatalf("body = %q, want %q", body, tt.wantBody)
			}
		})
	}
}

func TestVersionGlobals(t *testing.T) {
	if Version == "" || Name == "" {
		t.Fatalf("Version/Name should not be empty: %q / %q", Version, Name)
	}
}

func TestRunVersionAndUnknownCommand(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"version"}, &out); err != nil {
		t.Fatalf("run version: %v", err)
	}
	if !strings.Contains(out.String(), Version) {
		t.Fatalf("version output = %q", out.String())
	}

	if err := run([]string{"unknown"}, io.Discard); err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("run unknown command error = %v", err)
	}
	if err := run([]string{"version"}, failingWriter{}); err == nil || err.Error() != "write failed" {
		t.Fatalf("run version writer error = %v, want write failed", err)
	}
}

func TestServeSPAEdgeCases(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html":          &fstest.MapFile{Data: []byte("root")},
		"empty-dir/index.txt": &fstest.MapFile{Data: []byte("txt")},
		"bad-dir/index.html":  &fstest.MapFile{Data: []byte("bad-dir-index")},
	}

	e := echo.New()

	t.Run("root path", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		if err := serveSPA(c, fs.FS(fsys)); err != nil {
			t.Fatalf("serveSPA root: %v", err)
		}
		if body := rec.Body.String(); body != "root" {
			t.Fatalf("root body = %q, want root", body)
		}
	})

	t.Run("empty path becomes root", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.URL.Path = ""
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		if err := serveSPA(c, fs.FS(fsys)); err != nil {
			t.Fatalf("serveSPA empty path: %v", err)
		}
	})

	t.Run("dir with trailing slash gets index", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/bad-dir/", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		if err := serveSPA(c, fs.FS(fsys)); err != nil {
			t.Fatalf("serveSPA bad-dir/ : %v", err)
		}
		if body := rec.Body.String(); body != "bad-dir-index" {
			t.Fatalf("bad-dir/ body = %q, want bad-dir-index", body)
		}
	})

	t.Run("dir without trailing slash falls back", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/empty-dir", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		if err := serveSPA(c, fs.FS(fsys)); err != nil {
			t.Fatalf("serveSPA empty-dir: %v", err)
		}
		if body := rec.Body.String(); body != "root" {
			t.Fatalf("empty-dir body = %q, want root fallback", body)
		}
	})

	t.Run("missing index.html", func(t *testing.T) {
		emptyFS := fstest.MapFS{}
		req := httptest.NewRequest(http.MethodGet, "/anything", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		err := serveSPA(c, fs.FS(emptyFS))
		if err != echo.ErrNotFound {
			t.Fatalf("serveSPA empty FS error = %v, want echo.ErrNotFound", err)
		}
	})

	t.Run("api path returns not found", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v2/test", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		err := serveSPA(c, fs.FS(fsys))
		if err != echo.ErrNotFound {
			t.Fatalf("serveSPA /api/ error = %v, want echo.ErrNotFound", err)
		}
	})

}

func TestRunServe(t *testing.T) {
	originalStartServer := startServer
	originalLevel := logger.GetLevel()
	defer func() { startServer = originalStartServer }()
	defer logger.SetLevel(originalLevel)

	var capturedAddr string
	startServer = func(e *echo.Echo, addr string) error {
		capturedAddr = addr
		if len(e.Router().Routes()) == 0 {
			t.Fatal("server should register routes before starting")
		}
		return http.ErrServerClosed
	}

	if err := run([]string{"serve", "-data-dir", t.TempDir(), "-http", ":9191"}, io.Discard); err != nil {
		t.Fatalf("run serve: %v", err)
	}
	if capturedAddr != ":9191" {
		t.Fatalf("capturedAddr = %q, want :9191", capturedAddr)
	}

	startServer = func(e *echo.Echo, addr string) error {
		return errors.New("boom")
	}
	if err := run([]string{"serve", "-data-dir", t.TempDir(), "-http", ":9292"}, io.Discard); err == nil || err.Error() != "boom" {
		t.Fatalf("run serve error = %v, want boom", err)
	}

	logger.SetLevel(logger.LevelDebug)
	startServer = func(e *echo.Echo, addr string) error {
		foundDocs := false
		for _, route := range e.Router().Routes() {
			if route.Path() == "/api/docs" {
				foundDocs = true
				break
			}
		}
		if !foundDocs {
			t.Fatal("debug mode should register OpenAPI docs route")
		}
		return http.ErrServerClosed
	}
	if err := run([]string{"serve", "-data-dir", t.TempDir()}, io.Discard); err != nil {
		t.Fatalf("run serve debug docs: %v", err)
	}

	filePath := filepath.Join(t.TempDir(), "file-data-dir")
	if err := os.WriteFile(filePath, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("WriteFile data-dir file: %v", err)
	}
	if err := run([]string{"serve", "-data-dir", filePath}, io.Discard); err == nil {
		t.Fatal("run serve should fail when data-dir points to a file")
	}

	t.Run("default command and data dir", func(t *testing.T) {
		startServer = func(e *echo.Echo, addr string) error {
			return http.ErrServerClosed
		}
		if err := run(nil, io.Discard); err != nil {
			t.Fatalf("run nil args: %v", err)
		}
	})

	t.Run("vector db init failure", func(t *testing.T) {
		startServer = func(e *echo.Echo, addr string) error {
			return http.ErrServerClosed
		}
		tmpDir := t.TempDir()
		vectorDir := filepath.Join(tmpDir, "vectors")
		if err := os.WriteFile(vectorDir, []byte("block"), 0o600); err != nil {
			t.Fatalf("WriteFile block vector dir: %v", err)
		}
		if err := run([]string{"serve", "-data-dir", tmpDir, "-http", ":9393"}, io.Discard); err != nil {
			t.Fatalf("run serve vector db failure should be non-fatal: %v", err)
		}
	})
}

func TestAwaitStopSignal(t *testing.T) {
	auditLog, err := audit.New(t.TempDir(), audit.Options{})
	if err != nil {
		t.Fatal(err)
	}
	signals := make(chan os.Signal, 1)
	done := make(chan struct{})
	close(done)
	if sig := awaitStopSignal(signals, done, auditLog); sig != nil {
		t.Fatalf("closed done should return nil, got %v", sig)
	}

	signals <- os.Interrupt
	if sig := awaitStopSignal(signals, make(chan struct{}), auditLog); sig != os.Interrupt {
		t.Fatalf("expected interrupt, got %v", sig)
	}
	// The logger was closed by the signal: later entries are dropped, not written.
	auditLog.Record(audit.Entry{UserID: "u1", Action: audit.ActionDiaryCreate})

	stop := flushAuditOnSignal(auditLog)
	stop()
}

func TestUsersCommand(t *testing.T) {
	dir := t.TempDir()
	appStore, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	first, err := appStore.CreateUser("alice", "alice@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	second, err := appStore.CreateUser("bob", "bob@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	appStore.Close()
	if first.Role != store.RoleAdmin || second.Role != store.RoleUser {
		t.Fatalf("roles = %q, %q; want the first user to be admin", first.Role, second.Role)
	}

	var out bytes.Buffer
	if err := run([]string{"users", "list", "--data-dir", dir}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "alice") || !strings.Contains(out.String(), "admin") || !strings.Contains(out.String(), "2 user(s)") {
		t.Fatalf("unexpected list output:\n%s", out.String())
	}

	out.Reset()
	if err := run([]string{"users", "set-role", "bob@example.com", "admin", "--data-dir", dir}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "bob: user -> admin") {
		t.Fatalf("unexpected set-role output: %s", out.String())
	}
	out.Reset()
	if err := run([]string{"users", "--data-dir", dir, "set-role", second.ID, "admin"}, &out); err == nil {
		// Flags before the subcommand are not supported; the subcommand
		// must come first.
		t.Fatal("expected an error for a flag in place of the subcommand")
	}
	if err := run([]string{"users", "set-role", second.ID, "admin", "--data-dir", dir}, &out); err != nil || !strings.Contains(out.String(), "already admin") {
		t.Fatalf("second promotion: err=%v out=%s", err, out.String())
	}

	out.Reset()
	if err := run([]string{"users", "list", "--json", "--data-dir", dir}, &out); err != nil {
		t.Fatal(err)
	}
	var listed []store.UserSummary
	if err := json.Unmarshal(out.Bytes(), &listed); err != nil || len(listed) != 2 || listed[1].Role != store.RoleAdmin {
		t.Fatalf("json list = %v (%v)", listed, err)
	}

	// Demoting everyone leaves a hint to promote someone again.
	out.Reset()
	for _, name := range []string{"alice", "bob"} {
		if err := run([]string{"users", "set-role", name, "user", "--data-dir", dir}, &out); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(out.String(), "no admin left") {
		t.Fatalf("missing no-admin hint: %s", out.String())
	}

	// Role changes are written to the system audit log.
	logs, err := os.ReadDir(audit.Dir(dir))
	if err != nil || len(logs) == 0 {
		t.Fatalf("no audit log written: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(audit.Dir(dir), logs[0].Name()))
	if err != nil || strings.Count(string(raw), audit.ActionAdminRole) != 3 {
		t.Fatalf("audit log = %s (%v)", raw, err)
	}

	for _, args := range [][]string{
		{"users"},
		{"users", "nope"},
		{"users", "list", "extra"},
		{"users", "set-role", "alice"},
		{"users", "set-role", "alice", "root", "--data-dir", dir},
		{"users", "set-role", "nobody", "admin", "--data-dir", dir},
		{"users", "list", "--bogus"},
	} {
		if err := run(args, io.Discard); err == nil {
			t.Fatalf("expected error for %v", args)
		}
	}
	out.Reset()
	if err := run([]string{"help"}, &out); err != nil || !strings.Contains(out.String(), "users set-role") {
		t.Fatalf("help: %v %s", err, out.String())
	}
}

func TestUsersIdentityCommands(t *testing.T) {
	dir := t.TempDir()
	appStore, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const oldIssuer, newIssuer = "https://old.example.com/realms/home", "https://sso.example.com/realms/home"
	if _, err := appStore.CreateUser("root", "root@example.com", "hash"); err != nil {
		t.Fatal(err)
	}
	alice, err := appStore.CreateUserForIdentity(ctx, oldIssuer, "sub-a", "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	appStore.Close()
	cli := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := run(append([]string{"users"}, append(args, "--data-dir", dir)...), &out)
		return out.String(), err
	}

	out, err := cli("identities")
	if err != nil || !strings.Contains(out, "alice") || !strings.Contains(out, oldIssuer) || !strings.Contains(out, "sub-a") {
		t.Fatalf("identities: %v\n%s", err, out)
	}
	if out, err = cli("identities", "--json"); err != nil || !strings.Contains(out, `"subject": "sub-a"`) {
		t.Fatalf("identities --json: %v\n%s", err, out)
	}
	if out, err = cli("move-issuer", oldIssuer, newIssuer); err != nil || !strings.Contains(out, "Moved 1 link(s)") {
		t.Fatalf("move-issuer: %v\n%s", err, out)
	}
	if _, err = cli("move-issuer", newIssuer, newIssuer); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("move-issuer onto itself: %v", err)
	}
	if out, err = cli("link", "alice", newIssuer, "sub-a-new"); err != nil || !strings.Contains(out, "sub-a-new now signs in as alice ("+alice.ID+", -).") {
		t.Fatalf("link: %v\n%s", err, out)
	}
	if out, err = cli("link", "root", newIssuer, "sub-a-new"); err != nil || !strings.Contains(out, "the link moved from account "+alice.ID) {
		t.Fatalf("link taking over a subject: %v\n%s", err, out)
	}
	for _, args := range [][]string{
		{"identities", "extra"},
		{"link", "alice", newIssuer},
		{"link", "nobody", newIssuer, "sub"},
		{"link", "alice", "", "sub"},
		{"move-issuer", oldIssuer},
		{"move-issuer", "not a url at all", newIssuer},
		{"move-issuer", newIssuer, "sso.example.com"},
		{"move-issuer", "https://never.example.com", newIssuer},
	} {
		if _, err := cli(args...); err == nil {
			t.Errorf("expected an error for %v", args)
		}
	}
	// Emails are not accepted (one could be another account's username),
	// and a string that is one account's ID and another's username is refused.
	if _, err := cli("link", "root@example.com", newIssuer, "sub-c"); err == nil || !strings.Contains(err.Error(), "emails are not accepted") {
		t.Fatalf("link by email: %v", err)
	}
	if _, err := cli("link", "alice", "HTTPS://SSO.EXAMPLE.COM", "sub-c"); err == nil || !strings.Contains(err.Error(), "lower case") {
		t.Fatalf("link to an issuer the server would refuse: %v", err)
	}
	appStore, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := appStore.CreateUser(alice.ID, "", "hash"); err != nil {
		t.Fatal(err)
	}
	appStore.Close()
	if _, err := cli("link", alice.ID, newIssuer, "sub-c"); err == nil || !strings.Contains(err.Error(), "one account's ID and another's username") {
		t.Fatalf("ambiguous link: %v", err)
	}
	logs, err := os.ReadDir(audit.Dir(dir))
	if err != nil || len(logs) == 0 {
		t.Fatalf("audit dir: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(audit.Dir(dir), logs[0].Name()))
	if err != nil || strings.Count(string(raw), audit.ActionAdminIdentity) != 3 {
		t.Fatalf("audit log = %s (%v)", raw, err)
	}

	// A fresh install has no links to show.
	empty := t.TempDir()
	var buf bytes.Buffer
	if err := run([]string{"users", "identities", "--data-dir", empty}, &buf); err != nil || !strings.Contains(buf.String(), "No single sign-on links yet.") {
		t.Fatalf("empty identities: %v %s", err, buf.String())
	}
	// A data directory that cannot be opened is an error for every command.
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"identities"}, {"link", "a", "b", "c"}, {"move-issuer", "a", "b"}} {
		if err := run(append([]string{"users"}, append(args, "--data-dir", blocked)...), io.Discard); err == nil {
			t.Errorf("%v on an unusable data dir succeeded", args)
		}
	}
}

func TestConfigureAuth(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	env := func(values map[string]string) func(string) (string, bool) {
		return func(key string) (string, bool) {
			value, ok := values[key]
			return value, ok
		}
	}
	sso := map[string]string{
		"DIARUM_OIDC_ISSUER":       "https://sso.example.com/realms/home",
		"DIARUM_OIDC_CLIENT_ID":    "diarum",
		"DIARUM_OIDC_REDIRECT_URL": "https://diary.example.com" + auth.OIDCCallbackPath,
	}

	// Nothing set: no single sign-on, and the behaviour of every release so far.
	svc := auth.NewService(s)
	provider, err := configureAuth(svc, s.AuthSecret, nil, env(nil), os.ReadFile)
	if err != nil || provider != nil || svc.Policy != auth.DefaultPolicy() {
		t.Fatalf("unconfigured: %v, %v, %+v", provider, err, svc.Policy)
	}

	// Single sign-on set up: registration closes unless asked to stay open.
	svc = auth.NewService(s)
	provider, err = configureAuth(svc, s.AuthSecret, nil, env(sso), os.ReadFile)
	if err != nil || provider == nil || svc.Policy.RegistrationOpen {
		t.Fatalf("configured: %v, %v, %+v", provider, err, svc.Policy)
	}

	// Every misconfiguration stops the server instead of being ignored.
	broken := []map[string]string{
		{"DIARUM_OIDC_ISSUER": "https://sso.example.com"},
		{"DIARUM_REGISTRATION": "nope"},
		{"DIARUM_PASSWORD_LOGIN": "nobody"},
	}
	for _, values := range broken {
		if provider, err := configureAuth(auth.NewService(s), s.AuthSecret, nil, env(values), os.ReadFile); err == nil || provider != nil {
			t.Errorf("%v accepted", values)
		}
	}
	if provider, err := configureAuth(auth.NewService(s), nil, nil, env(sso), os.ReadFile); err == nil || provider != nil {
		t.Error("single sign-on accepted without an auth secret")
	}
	// A mistyped key is refused rather than ignored.
	if provider, err := configureAuth(auth.NewService(s), s.AuthSecret, []string{"DIARUM_OIDC_ALLOWED_GROUP=journal"}, env(sso), os.ReadFile); err == nil || provider != nil || !strings.Contains(err.Error(), "DIARUM_OIDC_ALLOWED_GROUP") {
		t.Errorf("a mistyped setting was accepted: %v", err)
	}
	// Plain http works, with a warning.
	plain := map[string]string{"DIARUM_OIDC_REDIRECT_URL": "http://diary.example.com" + auth.OIDCCallbackPath}
	for k, v := range sso {
		if _, set := plain[k]; !set {
			plain[k] = v
		}
	}
	if provider, err := configureAuth(auth.NewService(s), s.AuthSecret, nil, env(plain), os.ReadFile); err != nil || provider == nil || provider.SecureCookies() {
		t.Errorf("plain http site: %v, %v", provider, err)
	}

	// And it does stop the server.
	t.Setenv("DIARUM_REGISTRATION", "nope")
	if err := run([]string{"serve", "-data-dir", t.TempDir(), "-http", "127.0.0.1:0"}, io.Discard); err == nil || !strings.Contains(err.Error(), "DIARUM_REGISTRATION") {
		t.Fatalf("serve with a bad setting = %v", err)
	}
}
