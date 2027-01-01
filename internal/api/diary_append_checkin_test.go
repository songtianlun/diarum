package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"

	"github.com/songtianlun/diarum/internal/store"
)

func TestAppendCheckin(t *testing.T) {
	s := newTestStore(t)
	user, other := newTestUser(t, s), newTestUser(t, s)
	e := echo.New()
	RegisterDiaryRoutes(e, s, authMiddlewareFor(user), nil)
	save := func(c store.Checkin) string {
		t.Helper()
		c.Time = "2026-11-24 09:10:11"
		saved, err := s.SaveCheckin(&c)
		if err != nil {
			t.Fatal(err)
		}
		return saved.ID
	}
	post := func(id, content string) (int, string) {
		t.Helper()
		rec := performRequest(t, e, http.MethodPost, "/api/v1/diaries/append",
			strings.NewReader(`{"date":"2026-11-24","timestamp":"09:10:11","content":"`+content+`","checkin":"`+id+`"}`), map[string]string{"Content-Type": "application/json"})
		text, _ := decodeJSONBody(t, rec)["content"].(string)
		return rec.Code, text
	}

	named := save(store.Checkin{Owner: user.ID, Lat: 31.2397, Lng: 121.4998, Name: "A & B", Address: "<Shanghai>"})
	code, content := post(named, "windy")
	want := "<p><code>09:10:11</code></p>\n<p>windy</p>\n" +
		`<p><a href="/map?checkin=` + named + `&amp;at=31.2397,121.4998">📍 A &amp; B</a><br>&lt;Shanghai&gt;<br>31.23970° N, 121.49980° E</p>` + "\n<hr>\n<p></p>"
	if code != http.StatusOK || content != want {
		t.Fatalf("named: %d\ngot:  %q\nwant: %q", code, content, want)
	}

	bare := save(store.Checkin{Owner: user.ID, Lat: -1.5, Lng: -2})
	if code, content = post(bare, ""); code != http.StatusOK || !strings.Contains(content, "<hr>\n<p><code>09:10:11</code></p>\n"+
		`<p><a href="/map?checkin=`+bare+`&amp;at=-1.5,-2">📍 1.50000° S, 2.00000° W</a></p>`) {
		t.Fatalf("bare: %d %q", code, content)
	}

	foreign := save(store.Checkin{Owner: other.ID, Lat: 1, Lng: 1})
	for _, id := range []string{foreign, "missing"} {
		if code, _ := post(id, "x"); code != http.StatusNotFound {
			t.Fatalf("%s: %d", id, code)
		}
	}
	if code, _ := post("", ""); code != http.StatusBadRequest {
		t.Fatalf("nothing: %d", code)
	}
}
