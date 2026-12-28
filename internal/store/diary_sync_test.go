package store

import (
	"errors"
	"testing"
)

func TestSyncDiary(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	user, err := s.CreateUser("sync_user", "sync@example.com", "hash")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	const date = "2026-12-27"

	before, created, err := s.SyncDiary(user.ID, date, "", "<p>a</p>", "", "")
	if err != nil || before != nil || created.Content != "<p>a</p>" {
		t.Fatalf("create = %v %v %v", before, created, err)
	}
	// The same state again writes nothing, whatever the base.
	if _, again, err := s.SyncDiary(user.ID, date, "stale", "<p>a</p>", "", ""); err != nil || again.Updated != created.Updated {
		t.Fatalf("repeat = %v %v", again, err)
	}
	if _, current, err := s.SyncDiary(user.ID, date, "stale", "<p>b</p>", "", ""); !errors.Is(err, ErrDiaryConflict) || current.Content != "<p>a</p>" {
		t.Fatalf("stale save = %v %v", current, err)
	}
	before, updated, err := s.SyncDiary(user.ID, date, created.Updated, "<p>b</p>", "😊", "")
	if err != nil || before.Content != "<p>a</p>" || updated.Content != "<p>b</p>" || updated.ID != created.ID {
		t.Fatalf("update = %v %v %v", before, updated, err)
	}

	versions, err := s.ListDiaryVersions(user.ID)
	if err != nil || len(versions) != 1 || versions[0] != (DiaryVersion{ID: created.ID, Date: date, Updated: updated.Updated}) {
		t.Fatalf("versions = %v %v", versions, err)
	}

	if current, err := s.SyncDeleteDiary(user.ID, date, "stale"); !errors.Is(err, ErrDiaryConflict) || current.Content != "<p>b</p>" {
		t.Fatalf("stale delete = %v %v", current, err)
	}
	if deleted, err := s.SyncDeleteDiary(user.ID, date, updated.Updated); err != nil || deleted == nil {
		t.Fatalf("delete = %v %v", deleted, err)
	}
	if deleted, err := s.SyncDeleteDiary(user.ID, date, updated.Updated); err != nil || deleted != nil {
		t.Fatalf("repeated delete = %v %v", deleted, err)
	}
	if _, current, err := s.SyncDiary(user.ID, date, updated.Updated, "<p>c</p>", "", ""); !errors.Is(err, ErrDiaryConflict) || current != nil {
		t.Fatalf("save after delete = %v %v", current, err)
	}

	_ = s.Close()
	if _, err := s.ListDiaryVersions(user.ID); err == nil {
		t.Fatal("ListDiaryVersions on a closed store must fail")
	}
	if _, _, err := s.SyncDiary(user.ID, date, "", "<p>x</p>", "", ""); err == nil {
		t.Fatal("SyncDiary on a closed store must fail")
	}
	if _, err := s.SyncDeleteDiary(user.ID, date, ""); err == nil {
		t.Fatal("SyncDeleteDiary on a closed store must fail")
	}
}
