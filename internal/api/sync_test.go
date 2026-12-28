package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
)

func syncPost(t *testing.T, e *echo.Echo, path string, body any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	rec := performRequest(t, e, http.MethodPost, "/api/v1/sync/"+path, strings.NewReader(string(raw)), map[string]string{"Content-Type": "application/json"})
	return rec, decodeJSONBody(t, rec)
}

func TestSyncRoutes(t *testing.T) {
	s := newTestStore(t)
	user, other := newTestUser(t, s), newTestUser(t, s)
	e := echo.New()
	changes := 0
	RegisterSyncRoutes(e, s, authMiddlewareFor(user), func(string) { changes++ })
	if _, _, err := s.UpsertDiary(other.ID, "2026-01-01", "<p>not yours</p>", "", ""); err != nil {
		t.Fatal(err)
	}

	manifest := func(cursor string) map[string]any {
		return decodeJSONBody(t, performRequest(t, e, http.MethodGet, "/api/v1/sync/manifest?cursor="+cursor, nil, nil))
	}
	if got := manifest(""); len(got["entries"].([]any)) != 0 || got["unchanged"] != false {
		t.Fatalf("empty manifest = %#v", got)
	}

	// Create, then repeat the same save as after a lost answer.
	rec, body := syncPost(t, e, "push", map[string]any{"date": "2026-01-01", "base": "", "content": "<p>a</p>", "mood": "😊"})
	if rec.Code != http.StatusOK {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	v1 := body["entry"].(map[string]any)["updated"].(string)
	rec, body = syncPost(t, e, "push", map[string]any{"date": "2026-01-01", "base": "", "content": "<p>a</p>", "mood": "😊"})
	if rec.Code != http.StatusOK || body["entry"].(map[string]any)["updated"] != v1 || changes != 1 {
		t.Fatalf("repeat = %d %#v changes=%d", rec.Code, body, changes)
	}

	first := manifest("")
	if len(first["entries"].([]any)) != 1 {
		t.Fatalf("manifest = %#v", first)
	}
	if again := manifest(first["cursor"].(string)); again["unchanged"] != true || again["entries"] != nil {
		t.Fatalf("unchanged manifest = %#v", again)
	}

	// A stale base is refused, with the current entry, and writes nothing.
	for _, stale := range []map[string]any{
		{"date": "2026-01-01", "base": "", "content": "<p>b</p>"},
		{"date": "2026-01-01", "base": "2020-01-01 00:00:00.000Z", "deleted": true},
	} {
		rec, body = syncPost(t, e, "push", stale)
		if rec.Code != http.StatusConflict || body["entry"].(map[string]any)["content"] != "<p>a</p>" {
			t.Fatalf("stale push = %d %#v", rec.Code, body)
		}
	}
	// Editing an entry that was deleted elsewhere conflicts with nothing there.
	rec, body = syncPost(t, e, "push", map[string]any{"date": "2026-01-02", "base": v1, "content": "<p>x</p>"})
	if rec.Code != http.StatusConflict || body["entry"] != nil {
		t.Fatalf("push to deleted = %d %#v", rec.Code, body)
	}

	rec, body = syncPost(t, e, "pull", map[string]any{"dates": []string{"2026-01-01", "2026-01-02"}})
	if entries := body["entries"].([]any); rec.Code != http.StatusOK || len(entries) != 1 || entries[0].(map[string]any)["mood"] != "😊" {
		t.Fatalf("pull = %d %#v", rec.Code, body)
	}

	// Deleting is repeatable, and the history keeps the entry.
	for range 2 {
		if rec, body = syncPost(t, e, "push", map[string]any{"date": "2026-01-01", "base": v1, "deleted": true}); rec.Code != http.StatusOK {
			t.Fatalf("delete = %d %#v", rec.Code, body)
		}
	}
	if revisions, err := s.ListDiaryRevisions(user.ID, "2026-01-01"); err != nil || len(revisions) != 1 {
		t.Fatalf("revisions = %v %v", revisions, err)
	}
	if manifest(first["cursor"].(string))["unchanged"] != false {
		t.Fatal("cursor must change after a delete")
	}
	if diary, err := s.FindDiaryByDate(other.ID, "2026-01-01"); err != nil || diary.Content != "<p>not yours</p>" {
		t.Fatalf("other user's entry = %#v %v", diary, err)
	}
}

func TestSyncRoutesRejectBadInput(t *testing.T) {
	s := newTestStore(t)
	e := echo.New()
	RegisterSyncRoutes(e, s, authMiddlewareFor(newTestUser(t, s)), nil)

	for path, bodies := range map[string][]string{
		"push": {`{`, `{"date":"nope"}`},
		"pull": {`{`, `{"dates":["nope"]}`, `{"dates":[` + strings.Repeat(`"2026-01-01",`, maxSyncPull) + `"2026-01-01"]}`},
	} {
		for _, body := range bodies {
			rec := performRequest(t, e, http.MethodPost, "/api/v1/sync/"+path, strings.NewReader(body), map[string]string{"Content-Type": "application/json"})
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s %.40s = %d", path, body, rec.Code)
			}
		}
	}

	_ = s.Close()
	if rec := performRequest(t, e, http.MethodGet, "/api/v1/sync/manifest", nil, nil); rec.Code != http.StatusInternalServerError {
		t.Fatalf("manifest on closed store = %d", rec.Code)
	}
	for path, body := range map[string]string{
		"pull":  `{"dates":["2026-01-01"]}`,
		"push":  `{"date":"2026-01-01"}`,
		"push?": `{"date":"2026-01-01","deleted":true}`,
	} {
		rec := performRequest(t, e, http.MethodPost, "/api/v1/sync/"+path, strings.NewReader(body), map[string]string{"Content-Type": "application/json"})
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("%s on closed store = %d", path, rec.Code)
		}
	}
}
