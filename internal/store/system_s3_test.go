package store

import (
	"strings"
	"testing"
)

func TestUserSettingsByKey(t *testing.T) {
	s := newTestStore(t)
	a, err := s.CreateUser("ada", "ada@example.com", "x")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateUser("bo", "bo@example.com", "x")
	if err != nil {
		t.Fatal(err)
	}
	for _, set := range []struct {
		user, key string
		value     any
	}{{a.ID, "k.one", "v"}, {a.ID, "k.two", true}, {b.ID, "k.one", nil}, {b.ID, "k.other", "skip"}} {
		if err := s.SetSetting(set.user, set.key, set.value, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB.Exec(`UPDATE user_settings SET value = 'not json' WHERE user = ? AND key = 'k.two'`, a.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.UserSettingsByKey("k.one", "k.two")
	if err != nil {
		t.Fatal(err)
	}
	if got[a.ID]["k.one"] != "v" || got[a.ID]["k.two"] != "not json" {
		t.Fatalf("a = %v", got[a.ID])
	}
	if v, ok := got[b.ID]["k.one"]; !ok || v != nil {
		t.Fatalf("b = %v", got[b.ID])
	}
	if _, ok := got[b.ID]["k.other"]; ok {
		t.Fatal("unrequested key returned")
	}
	if empty, err := s.UserSettingsByKey(); err != nil || len(empty) != 0 {
		t.Fatalf("no keys = %v %v", empty, err)
	}
	s.DB.Close()
	if _, err := s.UserSettingsByKey("k.one"); err == nil {
		t.Fatal("closed database accepted")
	}
}

func TestMediaOnSystemS3Targets(t *testing.T) {
	s := newTestStore(t)
	user, err := s.CreateUser("ada", "ada@example.com", "x")
	if err != nil {
		t.Fatal(err)
	}
	set := func(key string, value any) {
		t.Helper()
		if err := s.SetSetting(user.ID, key, value, false); err != nil {
			t.Fatal(err)
		}
	}
	// Custom by default.
	if source, id := s.imageS3Source(user.ID); source != ImageS3SourceCustom || id != "" {
		t.Fatalf("source = %q %q", source, id)
	}
	if _, _, err := s.imageUploadS3(user.ID); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("incomplete custom = %v", err)
	}
	for key, value := range map[string]any{"image_upload.s3.bucket": "own", "image_upload.s3.region": "r", "image_upload.s3.access_key": "a", "image_upload.s3.secret": "s"} {
		set(key, value)
	}
	if cfg, target, err := s.imageUploadS3(user.ID); err != nil || cfg.Bucket != "own" || target != "" {
		t.Fatalf("custom = %+v %q %v", cfg, target, err)
	}

	set("image_upload.s3.source", ImageS3SourceSystem)
	set("image_upload.s3.system_id", " svc ")
	if source, id := s.imageS3Source(user.ID); source != ImageS3SourceSystem || id != "svc" {
		t.Fatalf("source = %q %q", source, id)
	}
	if _, _, err := s.imageUploadS3(user.ID); err == nil {
		t.Fatal("system storage without a resolver accepted")
	}
	media := &Media{ID: "m1", Owner: user.ID, File: "a.jpg", S3Target: MediaTargetSystemPrefix + "svc"}
	if cfg := s.mediaS3Config(media); cfg != nil {
		t.Fatalf("no resolver = %+v", cfg)
	}

	offered := true
	s.SystemImageS3 = func(id, owner string, upload bool) (*LegacyS3Config, string, bool) {
		if id != "svc" || (upload && !offered) {
			return nil, "", false
		}
		return &LegacyS3Config{Enabled: true, Bucket: "shared", Prefix: "p/images/" + owner}, id, true
	}
	cfg, target, err := s.imageUploadS3(user.ID)
	if err != nil || cfg.Bucket != "shared" || target != MediaTargetSystemPrefix+"svc" {
		t.Fatalf("system = %+v %q %v", cfg, target, err)
	}
	// Images already stored stay reachable once uploads are no longer offered.
	offered = false
	if _, _, err := s.imageUploadS3(user.ID); err == nil {
		t.Fatal("withdrawn storage accepted for uploads")
	}
	if cfg := s.mediaS3Config(media); cfg == nil || cfg.Bucket != "shared" {
		t.Fatalf("stored = %+v", cfg)
	}
	if cfg := s.mediaS3Config(&Media{Owner: user.ID, S3Target: MediaTargetSystemPrefix + "gone"}); cfg != nil {
		t.Fatalf("unknown service = %+v", cfg)
	}
	// Media without a target lives on the owner's own S3.
	if cfg := s.mediaS3Config(&Media{Owner: user.ID}); cfg == nil || cfg.Bucket != "own" {
		t.Fatalf("custom media = %+v", cfg)
	}
	if s.mediaS3Config(nil) != nil || s.mediaS3Config(&Media{}) != nil {
		t.Fatal("ownerless media resolved")
	}
}

func TestCountSystemS3Media(t *testing.T) {
	s := newTestStore(t)
	users := []string{}
	for _, name := range []string{"ada", "bo"} {
		u, err := s.CreateUser(name, name+"@example.com", "x")
		if err != nil {
			t.Fatal(err)
		}
		users = append(users, u.ID)
	}
	var first *Media
	for i, owner := range []string{users[0], users[0], users[1]} {
		m, err := s.CreateMedia(owner, "f.jpg", "f", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		target := MediaTargetSystemPrefix + "svc"
		if i == 2 {
			target = MediaTargetSystemPrefix + "other"
		}
		if err := s.setMediaStorage(m, MediaStorageS3, "p", target); err != nil {
			t.Fatal(err)
		}
		if first == nil {
			first = m
		}
		if m.S3Target != target {
			t.Fatalf("target = %q", m.S3Target)
		}
	}
	if files, owners, err := s.CountSystemS3Media("svc"); err != nil || files != 2 || owners != 1 {
		t.Fatalf("svc = %d %d %v", files, owners, err)
	}
	if files, owners, err := s.CountSystemS3Media("none"); err != nil || files != 0 || owners != 0 {
		t.Fatalf("none = %d %d %v", files, owners, err)
	}
	// The target is read back with the media.
	stored, err := s.GetMedia(first.ID, users[0])
	if err != nil || stored.S3Target != MediaTargetSystemPrefix+"svc" || stored.S3Prefix != "p" {
		t.Fatalf("stored = %+v %v", stored, err)
	}
}
