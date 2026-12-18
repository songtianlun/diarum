package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/songtianlun/diarum/internal/audit"
	"github.com/songtianlun/diarum/internal/backup"
	"github.com/songtianlun/diarum/internal/medialib"
	"github.com/songtianlun/diarum/internal/store"
	"github.com/songtianlun/diarum/internal/systems3"
)

type jsonDo func(method, path, body string) (int, map[string]any)

func jsonClient(t *testing.T, e *echo.Echo) jsonDo {
	return func(method, path, body string) (int, map[string]any) {
		t.Helper()
		rec := performRequest(t, e, method, path, strings.NewReader(body), map[string]string{"Content-Type": "application/json"})
		payload := map[string]any{}
		if strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
			payload = decodeJSONBody(t, rec)
		}
		return rec.Code, payload
	}
}

func message(body map[string]any) string {
	m, _ := body["message"].(string)
	return m
}

func TestAdminSystemS3Routes(t *testing.T) {
	s := newTestStore(t)
	bucket := backup.NewMemoryStore()
	var connectErr error
	factory := func(backup.S3Config) (backup.ObjectStore, error) { return bucket, connectErr }
	sys := systems3.New(s, factory)
	l, err := audit.New(s.DataDir, audit.Options{Settings: s, Location: time.UTC, NewObjectStore: factory, SystemS3: sys.Func(systems3.UseLogs, systems3.FolderAudit)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	admin := &store.User{ID: "admin", Role: store.RoleAdmin}
	e := echo.New()
	RegisterAdminRoutes(e, s, authMiddlewareFor(admin), l, "test", sys)
	RegisterAdminS3Routes(e, authMiddlewareFor(admin), sys, s, l, nil)
	do := jsonClient(t, e)

	code, body := do(http.MethodGet, "/api/v1/admin/s3", "")
	if code != http.StatusOK || len(body["services"].([]any)) != 0 || body["max_services"] == nil {
		t.Fatalf("list = %d %v", code, body)
	}
	for _, bad := range []string{`{bad`, `{"name":"x","s3":{"bucket":"b"}}`, `{"s3":{"bucket":"b","region":"r","access_key":"ak","secret":"sk"}}`} {
		if code, _ := do(http.MethodPost, "/api/v1/admin/s3", bad); code != http.StatusBadRequest {
			t.Fatalf("%s = %d", bad, code)
		}
	}
	conn := `{"bucket":"b","region":"r","access_key":"ak","secret":"sk","prefix":"/acme/"}`
	connectErr = errors.New("unreachable")
	if code, body := do(http.MethodPost, "/api/v1/admin/s3", `{"name":"Main","s3":`+conn+`}`); code != http.StatusBadRequest || !strings.Contains(message(body), "unreachable") {
		t.Fatalf("unreachable = %d %v", code, body)
	}
	if code, _ := do(http.MethodPost, "/api/v1/admin/s3/test", `{"s3":`+conn+`}`); code != http.StatusBadRequest {
		t.Fatalf("test unreachable = %d", code)
	}
	connectErr = nil
	if code, _ := do(http.MethodPost, "/api/v1/admin/s3/test", `{bad`); code != http.StatusBadRequest {
		t.Fatalf("test bad body = %d", code)
	}
	if code, body := do(http.MethodPost, "/api/v1/admin/s3/test", `{"s3":`+conn+`}`); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("test = %d %v", code, body)
	}
	code, body = do(http.MethodPost, "/api/v1/admin/s3", `{"name":"Main","s3":`+conn+`,"uses":{"logs":true}}`)
	s3, _ := body["s3"].(map[string]any)
	paths, _ := body["paths"].(map[string]any)
	id, _ := body["id"].(string)
	if code != http.StatusOK || id == "" || body["configured"] != true || body["secret_set"] != true || s3["secret"] != "" || s3["prefix"] != "acme" || paths["audit"] != "acme/audit/" {
		t.Fatalf("create = %d %v", code, body)
	}
	if code, body := do(http.MethodPost, "/api/v1/admin/s3/"+id+"/test", ""); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("test saved = %d %v", code, body)
	}
	if code, _ := do(http.MethodPost, "/api/v1/admin/s3/nope/test", ""); code != http.StatusNotFound {
		t.Fatalf("test unknown = %d", code)
	}
	// Saving again without the secret keeps it and skips the probe.
	connectErr = errors.New("not called")
	if code, body := do(http.MethodPut, "/api/v1/admin/s3/"+id, `{"name":"Main storage","s3":{"bucket":"b","region":"r","access_key":"ak","prefix":"acme"},"uses":{"logs":true,"backups":true}}`); code != http.StatusOK || body["secret_set"] != true || body["name"] != "Main storage" {
		t.Fatalf("resave = %d %v", code, body)
	}
	// A changed connection is checked.
	if code, body := do(http.MethodPut, "/api/v1/admin/s3/"+id, `{"name":"Main storage","s3":{"bucket":"other","region":"r","access_key":"ak","prefix":"acme"},"uses":{"logs":true}}`); code != http.StatusBadRequest || !strings.Contains(message(body), "not called") {
		t.Fatalf("changed = %d %v", code, body)
	}
	connectErr = nil
	if code, _ := do(http.MethodPut, "/api/v1/admin/s3/nope", `{"name":"x"}`); code != http.StatusNotFound {
		t.Fatalf("update unknown = %d", code)
	}

	// The audit archive can now choose it.
	code, body = do(http.MethodGet, "/api/v1/admin/audit/settings", "")
	options, _ := body["system_s3_options"].([]any)
	if code != http.StatusOK || len(options) != 1 || options[0].(map[string]any)["path"] != "acme/audit/" || body["system_s3_available"] != true {
		t.Fatalf("audit settings = %d %v", code, body)
	}
	if code, body := do(http.MethodPost, "/api/v1/admin/audit/settings/test", `{"source":"system","system_id":"`+id+`"}`); code != http.StatusOK {
		t.Fatalf("audit test = %d %v", code, body)
	}
	if code, body := do(http.MethodPut, "/api/v1/admin/audit/settings", `{"retention_days":3,"archive":{"enabled":true,"source":"system","system_id":"`+id+`","retention_days":30}}`); code != http.StatusOK {
		t.Fatalf("audit save = %d %v", code, body)
	}
	_, body = do(http.MethodGet, "/api/v1/admin/s3", "")
	usage := body["services"].([]any)[0].(map[string]any)["usage"].(map[string]any)
	if usage["audit"] != true {
		t.Fatalf("usage = %v", usage)
	}
	// Log archives cannot be switched off, nor the service removed, while
	// the audit archive writes to it.
	if code, body := do(http.MethodPut, "/api/v1/admin/s3/"+id, `{"name":"Main storage","s3":{"bucket":"b","region":"r","access_key":"ak","prefix":"acme"},"uses":{"backups":true}}`); code != http.StatusBadRequest || !strings.Contains(message(body), "log archives") {
		t.Fatalf("turn off logs = %d %v", code, body)
	}
	if code, body := do(http.MethodDelete, "/api/v1/admin/s3/"+id, ""); code != http.StatusBadRequest || !strings.Contains(message(body), "in use") {
		t.Fatalf("delete in use = %d %v", code, body)
	}
	if code, _ := do(http.MethodPut, "/api/v1/admin/audit/settings", `{"retention_days":3,"archive":{"enabled":false,"source":"system","retention_days":30}}`); code != http.StatusOK {
		t.Fatal("archive not turned off")
	}
	if code, body := do(http.MethodDelete, "/api/v1/admin/s3/"+id, ""); code != http.StatusOK {
		t.Fatalf("delete = %d %v", code, body)
	}
	if code, _ := do(http.MethodDelete, "/api/v1/admin/s3/"+id, ""); code != http.StatusNotFound {
		t.Fatalf("delete twice = %d", code)
	}
}

func TestAdminSystemS3MigratedKeepsArchive(t *testing.T) {
	s := newTestStore(t)
	if err := s.SetSystemSetting(systems3.LegacySettingsKey, `{"s3":{"bucket":"b","region":"r","access_key":"ak","secret":"sk"},"allow_user_backups":false}`); err != nil {
		t.Fatal(err)
	}
	// An audit archive saved before there were several services.
	if err := s.SetSystemSetting(audit.SettingsKey, `{"retention_days":3,"archive":{"enabled":true,"source":"system","retention_days":30}}`); err != nil {
		t.Fatal(err)
	}
	bucket := backup.NewMemoryStore()
	factory := func(backup.S3Config) (backup.ObjectStore, error) { return bucket, nil }
	sys := systems3.New(s, factory)
	l, err := audit.New(s.DataDir, audit.Options{Settings: s, Location: time.UTC, NewObjectStore: factory, SystemS3: sys.Func(systems3.UseLogs, systems3.FolderAudit)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	if target, ok := l.ArchiveTarget(); !ok || target.Prefix != "diarum/audit" {
		t.Fatalf("target = %+v %v", target, ok)
	}
	admin := &store.User{ID: "admin", Role: store.RoleAdmin}
	e := echo.New()
	RegisterAdminRoutes(e, s, authMiddlewareFor(admin), l, "test", sys)
	RegisterAdminS3Routes(e, authMiddlewareFor(admin), sys, s, l, nil)
	do := jsonClient(t, e)
	_, body := do(http.MethodGet, "/api/v1/admin/audit/settings", "")
	if archive := body["archive"].(map[string]any); archive["system_id"] != systems3.LegacyID {
		t.Fatalf("archive = %v", archive)
	}
	_, body = do(http.MethodGet, "/api/v1/admin/s3", "")
	services := body["services"].([]any)
	if len(services) != 1 || services[0].(map[string]any)["usage"].(map[string]any)["audit"] != true {
		t.Fatalf("services = %v", services)
	}
}

func TestBackupSettingsWithSystemS3(t *testing.T) {
	env := newBackupTestEnv(t)
	systemOn := false
	env.svc.SystemS3 = func(id string) (backup.S3Config, bool) {
		return backup.S3Config{Bucket: "sys", Region: "r", AccessKey: "ak", Secret: "sk", Prefix: "diarum/user-backups"}, systemOn && (id == "" || id == systems3.LegacyID)
	}
	body := `{"enabled":true,"source":"system","s3":{"prefix":""},"schedule":"0 3 * * *","keep":3}`
	if code, payload := env.do(t, http.MethodPut, "/api/v1/backup/settings", body); code != http.StatusBadRequest || !strings.Contains(payload["message"].(string), "system S3") {
		t.Fatalf("unavailable = %d %v", code, payload)
	}
	if code, payload := env.do(t, http.MethodGet, "/api/v1/backup/settings", ""); code != http.StatusOK || payload["system_s3_available"] != false || payload["source"] != "system" {
		t.Fatalf("get = %d %v", code, payload)
	}
	if code, _ := env.do(t, http.MethodPut, "/api/v1/backup/settings", `{"enabled":false,"source":"ftp","keep":3}`); code != http.StatusBadRequest {
		t.Fatal("unknown source accepted")
	}

	systemOn = true
	code, payload := env.do(t, http.MethodPut, "/api/v1/backup/settings", body)
	settings, _ := payload["settings"].(map[string]any)
	if code != http.StatusOK || settings["source"] != "system" || settings["system_s3_path"] != "diarum/user-backups/"+env.user.ID+"/" {
		t.Fatalf("save = %d %v", code, payload)
	}
	if code, payload := env.do(t, http.MethodPost, "/api/v1/backup/test", `{"source":"system"}`); code != http.StatusOK || payload["success"] != true {
		t.Fatalf("test = %d %v", code, payload)
	}
	if code, payload := env.do(t, http.MethodPost, "/api/v1/backup/test", `{"source":"system","system_id":"other"}`); code != http.StatusOK || payload["success"] != false {
		t.Fatalf("test other = %d %v", code, payload)
	}
	systemOn = false
	if code, payload := env.do(t, http.MethodGet, "/api/v1/backup/backups", ""); code != http.StatusBadRequest {
		t.Fatalf("list after withdrawal = %d %v", code, payload)
	}
}

// Images move to a system S3 service without losing the ones already on
// the user's own bucket, and the service cannot be withdrawn while used.
func TestImagesOnSystemS3(t *testing.T) {
	own, ownServer := newFakeS3(t, "own")
	shared, sharedServer := newFakeS3(t, "shared")
	s := newTestStore(t)
	user := newTestUser(t, s)
	for key, value := range map[string]any{
		"image_upload.provider":            "s3",
		"image_upload.s3.bucket":           "own",
		"image_upload.s3.region":           "us-east-1",
		"image_upload.s3.endpoint":         ownServer.URL,
		"image_upload.s3.access_key":       "key",
		"image_upload.s3.secret":           "secret",
		"image_upload.s3.force_path_style": true,
	} {
		if err := s.SetSetting(user.ID, key, value, false); err != nil {
			t.Fatal(err)
		}
	}
	sys := systems3.New(s, func(backup.S3Config) (backup.ObjectStore, error) { return backup.NewMemoryStore(), nil })
	s.SystemImageS3 = SystemImageS3(sys)

	e := echo.New()
	auth := authMiddlewareFor(user)
	admin := &store.User{ID: "admin", Role: store.RoleAdmin}
	RegisterMediaRoutes(e, s, auth)
	RegisterMediaLibraryRoutes(e, s, auth, medialib.New(s, nil))
	RegisterImageUploadRoutes(e, s, auth, sys)
	adminEcho := echo.New()
	RegisterAdminS3Routes(adminEcho, authMiddlewareFor(admin), sys, s, nil, nil)
	do, adminDo := jsonClient(t, e), jsonClient(t, adminEcho)

	upload := func(name string) store.Media {
		t.Helper()
		body, contentType := multipartRequestBody(t, "file", name, jpegBytes(t, 40, 30), nil)
		rec := performRequest(t, e, http.MethodPost, "/api/v1/media", body, map[string]string{"Content-Type": contentType})
		if rec.Code != http.StatusOK {
			t.Fatalf("upload = %d %s", rec.Code, rec.Body.String())
		}
		var m store.Media
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	old := upload("old.jpg")

	// Existing settings read as custom; nothing is offered yet.
	code, body := do(http.MethodGet, "/api/v1/image-upload/settings", "")
	if code != http.StatusOK || body["s3"].(map[string]any)["source"] != "custom" || len(body["system_s3_options"].([]any)) != 0 {
		t.Fatalf("settings = %d %v", code, body)
	}

	code, body = adminDo(http.MethodPost, "/api/v1/admin/s3", `{"name":"Shared","s3":{"bucket":"shared","region":"us-east-1","endpoint":"`+sharedServer.URL+`","access_key":"k","secret":"s","force_path_style":true,"prefix":"team"},"uses":{"images":true}}`)
	id, _ := body["id"].(string)
	if code != http.StatusOK || id == "" {
		t.Fatalf("create = %d %v", code, body)
	}
	_, body = do(http.MethodGet, "/api/v1/image-upload/settings", "")
	options := body["system_s3_options"].([]any)
	if len(options) != 1 || options[0].(map[string]any)["path"] != "team/images/"+user.ID+"/" {
		t.Fatalf("options = %v", options)
	}
	// Switch to the system service; the custom fields stay as they are.
	settings := body
	settings["s3"].(map[string]any)["source"] = "system"
	settings["s3"].(map[string]any)["system_id"] = id
	raw, _ := json.Marshal(settings)
	if code, body := do(http.MethodPut, "/api/v1/image-upload/settings", string(raw)); code != http.StatusOK {
		t.Fatalf("switch = %d %v", code, body)
	}
	bad := strings.Replace(string(raw), `"system_id":"`+id+`"`, `"system_id":"nope"`, 1)
	if code, _ := do(http.MethodPut, "/api/v1/image-upload/settings", bad); code != http.StatusBadRequest {
		t.Fatalf("unknown service = %d", code)
	}
	fresh := upload("new.jpg")
	stored, err := s.GetMedia(fresh.ID, user.ID)
	if err != nil || stored.S3Target != store.MediaTargetSystemPrefix+id || stored.S3Prefix != "team/images/"+user.ID {
		t.Fatalf("stored = %+v %v", stored, err)
	}
	s.WaitMediaVariants()
	if keys := shared.keys(); len(keys) == 0 || !strings.HasPrefix(keys[0], "team/images/"+user.ID+"/media/"+fresh.ID+"/") {
		t.Fatalf("shared keys = %v", keys)
	}
	// Both images are served, each from its own bucket.
	for _, m := range []store.Media{old, fresh} {
		rec := performRequest(t, e, http.MethodGet, "/api/v1/files/media/"+m.ID+"/"+m.File, nil, nil)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("serve %s = %d", m.File, rec.Code)
		}
	}
	if len(own.keys()) == 0 {
		t.Fatal("own bucket emptied")
	}

	// In use: images cannot be switched off and the service stays.
	_, body = adminDo(http.MethodGet, "/api/v1/admin/s3", "")
	usage := body["services"].([]any)[0].(map[string]any)["usage"].(map[string]any)
	if usage["image_users"] != float64(1) || usage["image_files"] != float64(1) {
		t.Fatalf("usage = %v", usage)
	}
	if code, body := adminDo(http.MethodPut, "/api/v1/admin/s3/"+id, `{"name":"Shared","s3":{"bucket":"shared","region":"us-east-1","endpoint":"`+sharedServer.URL+`","access_key":"k","force_path_style":true,"prefix":"team"},"uses":{}}`); code != http.StatusBadRequest || !strings.Contains(message(body), "images") {
		t.Fatalf("turn off images = %d %v", code, body)
	}
	// Back to custom: new uploads go to the user's bucket, the image on
	// the service stays readable, and the service is still in use.
	settings["s3"].(map[string]any)["source"] = "custom"
	raw, _ = json.Marshal(settings)
	if code, body := do(http.MethodPut, "/api/v1/image-upload/settings", string(raw)); code != http.StatusOK {
		t.Fatalf("back = %d %v", code, body)
	}
	if code, body := adminDo(http.MethodPut, "/api/v1/admin/s3/"+id, `{"name":"Shared","s3":{"bucket":"shared","region":"us-east-1","endpoint":"`+sharedServer.URL+`","access_key":"k","force_path_style":true,"prefix":"team"},"uses":{}}`); code != http.StatusOK {
		t.Fatalf("turn off images when unused = %d %v", code, body)
	}
	rec := performRequest(t, e, http.MethodGet, "/api/v1/files/media/"+fresh.ID+"/"+fresh.File, nil, nil)
	if rec.Code != http.StatusOK || !bytes.HasPrefix(rec.Body.Bytes(), []byte{0xff, 0xd8}) {
		t.Fatalf("serve after use off = %d", rec.Code)
	}
	if code, body := adminDo(http.MethodDelete, "/api/v1/admin/s3/"+id, ""); code != http.StatusBadRequest {
		t.Fatalf("delete with images = %d %v", code, body)
	}
}

func TestSystemS3UsageHelpers(t *testing.T) {
	u := systemS3Usage{Visits: true, BackupUsers: 2}
	if !u.blocks(systems3.UseLogs) || !u.blocks(systems3.UseBackups) || u.blocks(systems3.UseImages) || u.blocks("other") {
		t.Fatalf("blocks = %+v", u)
	}
	if !u.inUse() || (systemS3Usage{}).inUse() || !(systemS3Usage{ImageFiles: 1}).inUse() {
		t.Fatal("inUse")
	}
	values := map[string]any{"s": " x ", "b": true, "bs": "TRUE", "n": 3.0}
	if settingString(values, "s") != "x" || settingString(values, "n") != "" || settingString(values, "missing") != "" {
		t.Fatal("settingString")
	}
	if !settingBool(values, "b") || !settingBool(values, "bs") || settingBool(values, "n") || settingBool(values, "missing") {
		t.Fatal("settingBool")
	}
	if got := useNames([]string{systems3.UseImages, systems3.UseLogs}); got != "images, log archives" {
		t.Fatalf("useNames = %q", got)
	}
}

func TestSystemImageS3Adapter(t *testing.T) {
	store := newTestStore(t)
	sys := systems3.New(store, func(backup.S3Config) (backup.ObjectStore, error) { return backup.NewMemoryStore(), nil })
	resolve := SystemImageS3(sys)
	if _, _, ok := resolve("", "u1", true); ok {
		t.Fatal("no service offered")
	}
	e, err := sys.Create(systems3.Entry{Name: "img", S3: backup.S3Config{Bucket: "b", Region: "r", AccessKey: "a", Secret: "s", Prefix: "team"}, PublicURL: "https://cdn.example.com", Uses: systems3.Uses{Images: true}})
	if err != nil {
		t.Fatal(err)
	}
	cfg, id, ok := resolve("", "u1", true)
	if !ok || id != e.ID || cfg.Prefix != "team/images/u1" || cfg.PublicURL != "https://cdn.example.com" || !cfg.Enabled {
		t.Fatalf("upload = %+v %q %v", cfg, id, ok)
	}
	// Switched off for images: uploads stop, stored images stay reachable.
	e.Uses.Images = false
	if _, err := sys.Update(e.ID, e); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := resolve(e.ID, "u1", true); ok {
		t.Fatal("upload to a service not offered for images")
	}
	if cfg, _, ok := resolve(e.ID, "u1", false); !ok || cfg.Bucket != "b" {
		t.Fatalf("read = %+v %v", cfg, ok)
	}
	if _, _, ok := resolve("gone", "u1", false); ok {
		t.Fatal("unknown service resolved")
	}
}

func TestSystemS3UsageFromUserSettings(t *testing.T) {
	s := newTestStore(t)
	user := newTestUser(t, s)
	var connectErr error
	sys := systems3.New(s, func(backup.S3Config) (backup.ObjectStore, error) { return backup.NewMemoryStore(), connectErr })
	admin := &store.User{ID: "admin", Role: store.RoleAdmin}
	e := echo.New()
	RegisterAdminS3Routes(e, authMiddlewareFor(admin), sys, s, nil, nil)
	RegisterImageUploadRoutes(e, s, authMiddlewareFor(user), sys)
	do := jsonClient(t, e)
	code, body := do(http.MethodPost, "/api/v1/admin/s3", `{"name":"All","s3":{"bucket":"b","region":"r","access_key":"a","secret":"s"},"uses":{"images":true,"backups":true,"logs":true}}`)
	id, _ := body["id"].(string)
	if code != http.StatusOK {
		t.Fatalf("create = %d %v", code, body)
	}
	for key, value := range map[string]any{
		backup.KeyEnabled: true, backup.KeySource: "system", backup.KeySystemID: id,
		"image_upload.provider": "s3", "image_upload.s3.source": "system", "image_upload.s3.system_id": id,
	} {
		if err := s.SetSetting(user.ID, key, value, false); err != nil {
			t.Fatal(err)
		}
	}
	_, body = do(http.MethodGet, "/api/v1/admin/s3", "")
	usage := body["services"].([]any)[0].(map[string]any)["usage"].(map[string]any)
	if usage["backup_users"] != float64(1) || usage["image_users"] != float64(1) {
		t.Fatalf("usage = %v", usage)
	}
	if code, body := do(http.MethodPut, "/api/v1/admin/s3/"+id, `{"name":"All","s3":{"bucket":"b","region":"r","access_key":"a"},"uses":{"logs":true}}`); code != http.StatusBadRequest || !strings.Contains(message(body), "images, backups") {
		t.Fatalf("turn off = %d %v", code, body)
	}
	if code, _ := do(http.MethodPut, "/api/v1/admin/s3/"+id, `{bad`); code != http.StatusBadRequest {
		t.Fatalf("bad body = %d", code)
	}
	if code, _ := do(http.MethodPut, "/api/v1/admin/s3/"+id, `{"name":"","s3":{"bucket":"b","region":"r","access_key":"a"},"uses":{"images":true,"backups":true}}`); code != http.StatusBadRequest {
		t.Fatalf("nameless = %d", code)
	}
	if code, _ := do(http.MethodDelete, "/api/v1/admin/s3/nope", ""); code != http.StatusNotFound {
		t.Fatalf("delete unknown = %d", code)
	}
	connectErr = errors.New("down")
	if code, body := do(http.MethodPost, "/api/v1/admin/s3/"+id+"/test", ""); code != http.StatusBadRequest || !strings.Contains(message(body), "down") {
		t.Fatalf("test saved = %d %v", code, body)
	}
	// The user's image settings name the service and refuse unknown sources.
	code, body = do(http.MethodGet, "/api/v1/image-upload/settings", "")
	if code != http.StatusOK || body["s3"].(map[string]any)["system_id"] != id {
		t.Fatalf("image settings = %d %v", code, body)
	}
	if code, _ := do(http.MethodPut, "/api/v1/image-upload/settings", `{"provider":"s3","s3":{"source":"ftp"}}`); code != http.StatusBadRequest {
		t.Fatalf("bad source = %d", code)
	}
}

func TestBackupSettingsListSystemOptions(t *testing.T) {
	env := newBackupTestEnv(t)
	s := newTestStore(t)
	sys := systems3.New(s, func(backup.S3Config) (backup.ObjectStore, error) { return backup.NewMemoryStore(), nil })
	if _, err := sys.Create(systems3.Entry{Name: "Bk", S3: backup.S3Config{Bucket: "b", Region: "r", AccessKey: "a", Secret: "s"}, Uses: systems3.Uses{Backups: true}}); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	sched := backup.NewScheduler(env.svc)
	env.svc.SystemS3 = sys.Func(systems3.UseBackups, systems3.FolderUserBackups)
	RegisterBackupRoutes(e, s, authMiddlewareFor(env.user), env.svc, sched, sys)
	code, body := jsonClient(t, e)(http.MethodGet, "/api/v1/backup/settings", "")
	options, _ := body["system_s3_options"].([]any)
	if code != http.StatusOK || len(options) != 1 || options[0].(map[string]any)["path"] != "diarum/user-backups/"+env.user.ID+"/" || body["system_s3_available"] != true {
		t.Fatalf("settings = %d %v", code, body)
	}
}
