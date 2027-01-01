package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/songtianlun/diarum/internal/geocode"
)

func TestCheckinRoutes(t *testing.T) {
	s := newTestStore(t)
	user := newTestUser(t, s)
	e := echo.New()
	RegisterCheckinRoutes(e, s, authMiddlewareFor(user), nil)
	otherEcho := echo.New()
	RegisterCheckinRoutes(otherEcho, s, authMiddlewareFor(newTestUser(t, s)), nil)

	const base = "/api/v1/checkins"
	do := func(e *echo.Echo, method, path, body string) (int, map[string]any) {
		t.Helper()
		rec := performRequest(t, e, method, path, strings.NewReader(body), map[string]string{"Content-Type": "application/json"})
		if rec.Code == http.StatusNoContent {
			return rec.Code, nil
		}
		return rec.Code, decodeJSONBody(t, rec)
	}
	count := func(e *echo.Echo, query string) int {
		t.Helper()
		code, body := do(e, http.MethodGet, base+query, "")
		if code != http.StatusOK {
			t.Fatalf("list %q: %d %v", query, code, body)
		}
		return len(body["checkins"].([]any))
	}

	for _, body := range []string{
		`{`,
		`{"lat":1}`,
		`{"lat":91,"lng":0}`,
		`{"lat":0,"lng":-181}`,
		`{"lat":0,"lng":0,"time":"yesterday"}`,
		`{"lat":0,"lng":0,"name":"` + strings.Repeat("x", 101) + `"}`,
		`{"lat":0,"lng":0,"note":"` + strings.Repeat("字", 2001) + `"}`,
	} {
		if code, _ := do(e, http.MethodPost, base, body); code != http.StatusBadRequest {
			t.Fatalf("POST %.60s: got %d, want 400", body, code)
		}
	}

	code, created := do(e, http.MethodPost, base, `{"lat":31.23,"lng":121.47,"time":"2024-05-01T10:20","name":" Bund ","note":" windy "}`)
	if code != http.StatusOK || created["time"] != "2024-05-01 10:20:00" || created["date"] != "2024-05-01" || created["name"] != "Bund" || created["note"] != "windy" || created["source"] != "manual" {
		t.Fatalf("create: %d %v", code, created)
	}
	path := base + "/" + created["id"].(string)

	// 0,0 is a place like any other; without a time it is now.
	before := time.Now().Format(checkinTimeLayout)
	code, now := do(e, http.MethodPost, base, `{"lat":0,"lng":0}`)
	if at, _ := now["time"].(string); code != http.StatusOK || at < before || at > time.Now().Format(checkinTimeLayout) {
		t.Fatalf("create now: %d %v", code, now)
	}

	if n := count(e, ""); n != 2 {
		t.Fatalf("list all: %d", n)
	}
	if n := count(e, "?start=2024-05-01&end=2024-05-01&source=manual"); n != 1 {
		t.Fatalf("list day: %d", n)
	}
	if n := count(e, "?source=photo"); n != 0 {
		t.Fatalf("list photos: %d", n)
	}
	if n := count(otherEcho, ""); n != 0 {
		t.Fatalf("another user sees %d check-ins", n)
	}
	for _, query := range []string{"?start=x", "?end=2024-13-01", "?source=x"} {
		if code, _ := do(e, http.MethodGet, base+query, ""); code != http.StatusBadRequest {
			t.Fatalf("list %q: %d", query, code)
		}
	}

	// Leaving the time out of an update keeps it.
	code, updated := do(e, http.MethodPut, path, `{"lat":31.24,"lng":121.48,"name":"Pier"}`)
	if code != http.StatusOK || updated["time"] != "2024-05-01 10:20:00" || updated["name"] != "Pier" || updated["lat"] != 31.24 || updated["note"] != "" {
		t.Fatalf("update: %d %v", code, updated)
	}
	if code, _ := do(e, http.MethodPut, path, `{}`); code != http.StatusBadRequest {
		t.Fatalf("invalid update: %d", code)
	}
	if code, got := do(e, http.MethodGet, path, ""); code != http.StatusOK || got["name"] != "Pier" {
		t.Fatalf("get: %d %v", code, got)
	}
	for method, body := range map[string]string{http.MethodGet: "", http.MethodPut: `{"lat":1,"lng":1}`, http.MethodDelete: ""} {
		if code, _ := do(otherEcho, method, path, body); code != http.StatusNotFound {
			t.Fatalf("foreign %s: %d", method, code)
		}
	}
	if code, _ := do(otherEcho, http.MethodPut, path, `{"lat":1,"lng":1,"time":"2024-01-01 00:00:00"}`); code != http.StatusNotFound {
		t.Fatalf("foreign PUT with time: %d", code)
	}
	if code, _ := do(e, http.MethodDelete, path, ""); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}

	s.DB.Close()
	for method, target := range map[string]string{http.MethodGet: base, http.MethodPost: base, http.MethodDelete: path} {
		if code, _ := do(e, method, target, `{"lat":1,"lng":1}`); code != http.StatusInternalServerError {
			t.Fatalf("%s on a closed store: %d", method, code)
		}
	}
}

func TestCheckinAddress(t *testing.T) {
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"name":"Bund","display_name":"Bund, Shanghai"}`))
	}))
	defer server.Close()
	geocoder, err := geocode.New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := newTestStore(t)
	e := echo.New()
	RegisterCheckinRoutes(e, s, authMiddlewareFor(newTestUser(t, s)), geocoder)
	do := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		rec := performRequest(t, e, method, "/api/v1/checkins"+path, strings.NewReader(body), map[string]string{"Content-Type": "application/json"})
		return rec.Code, decodeJSONBody(t, rec)
	}

	for _, body := range []string{"{", "{}", `{"lat":1}`, `{"lat":91,"lng":1}`} {
		if code, _ := do(http.MethodPost, "/place", body); code != http.StatusBadRequest {
			t.Errorf("place %q: %d", body, code)
		}
	}
	if code, place := do(http.MethodPost, "/place", `{"lat":31.24,"lng":121.49,"lang":"en"}`); code != http.StatusOK || place["name"] != "Bund" || place["address"] != "Bund, Shanghai" {
		t.Fatalf("place: %d %v", code, place)
	}
	status = http.StatusForbidden
	if code, _ := do(http.MethodPost, "/place", `{"lat":1,"lng":1}`); code != http.StatusBadGateway {
		t.Fatalf("refused: %d", code)
	}
	server.Close()
	if code, _ := do(http.MethodPost, "/place", `{"lat":2,"lng":2}`); code != http.StatusBadGateway {
		t.Fatalf("unreachable: %d", code)
	}

	if code, _ := do(http.MethodPost, "", `{"lat":1,"lng":1,"address":"`+strings.Repeat("x", 501)+`"}`); code != http.StatusBadRequest {
		t.Fatalf("long address: %d", code)
	}
	_, created := do(http.MethodPost, "", `{"lat":1,"lng":1,"address":" Shanghai "}`)
	path := "/" + created["id"].(string)
	for _, step := range []struct{ body, want string }{
		{`{"lat":1,"lng":1,"time":"2024-05-01 10:00:00"}`, "Shanghai"},
		{`{"lat":1,"lng":1,"address":"Pudong"}`, "Pudong"},
		{`{"lat":2,"lng":1}`, ""},
	} {
		if code, got := do(http.MethodPut, path, step.body); code != http.StatusOK || got["address"] != step.want || got["time"] == "" {
			t.Fatalf("PUT %s: %d %v", step.body, code, got)
		}
	}
}
