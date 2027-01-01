package geocode

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const bund = `{"name":"外滩","display_name":"外滩, 黄浦区, 上海市, 200002, 中国","address":{"postcode":"200002","country_code":"cn"}}`

func TestNew(t *testing.T) {
	for _, setting := range []string{"ftp://x/", "nominatim", "http://", "http://%zz"} {
		if _, err := New(setting); err == nil {
			t.Errorf("New(%q) succeeded", setting)
		}
	}
	if g, err := New(""); err != nil || g.endpoint != DefaultURL {
		t.Fatalf("default: %+v %v", g, err)
	}
	off, err := New(" OFF ")
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range []*Geocoder{off, nil} {
		if place, err := g.Reverse(context.Background(), 1, 2, ""); err != nil || place != (Place{}) {
			t.Fatalf("off: %+v %v", place, err)
		}
	}
}

func TestReverse(t *testing.T) {
	requests := 0
	status, body := http.StatusOK, bund
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		query := r.URL.Query()
		if query.Get("lat") != "31.24000" || query.Get("key") != "k" || query.Get("format") != "jsonv2" || r.Header.Get("User-Agent") != userAgent {
			t.Errorf("request: %s %v", r.URL, r.Header)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	g, err := New(server.URL + "/reverse?key=k")
	if err != nil {
		t.Fatal(err)
	}
	g.interval = 20 * time.Millisecond
	ctx := context.Background()

	for range 2 { // The second answer is a remembered one.
		place, err := g.Reverse(ctx, 31.24, 121.49, "zh-CN")
		if err != nil || place != (Place{Name: "外滩", Address: "中国上海市黄浦区外滩"}) || requests != 1 {
			t.Fatalf("zh: %+v %v after %d requests", place, err, requests)
		}
	}
	start := time.Now()
	if place, err := g.Reverse(ctx, 31.24, 121.49, "en"); err != nil || place.Address != "外滩, 黄浦区, 上海市, 200002, 中国" {
		t.Fatalf("en: %+v %v", place, err)
	}
	if time.Since(start) < 10*time.Millisecond {
		t.Error("requests are not spaced out")
	}

	g.cache["full"] = Place{}
	for len(g.cache) < cacheLimit {
		g.cache[time.Now().String()+string(rune(len(g.cache)))] = Place{}
	}
	body = `{"error":"Unable to geocode"}`
	if place, err := g.Reverse(ctx, 31.24, 0, ""); err != nil || place != (Place{}) || len(g.cache) != 1 {
		t.Fatalf("at sea: %+v %v, %d cached", place, err, len(g.cache))
	}

	body = `<html>`
	if _, err := g.Reverse(ctx, 31.24, 1, ""); err == nil {
		t.Error("accepted a page")
	}
	status = http.StatusTooManyRequests
	if _, err := g.Reverse(ctx, 31.24, 1, ""); err == nil {
		t.Error("accepted a refusal")
	}

	// Waiting for a turn, or between requests, ends with the request.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	g.turn <- struct{}{}
	if _, err := g.Reverse(canceled, 31.24, 2, ""); err == nil {
		t.Error("did not stop waiting for its turn")
	}
	<-g.turn
	g.interval = time.Hour
	if _, err := g.Reverse(canceled, 31.24, 2, ""); err == nil {
		t.Error("did not stop waiting between requests")
	}
	g.interval = 0
	server.Close()
	if _, err := g.Reverse(ctx, 31.24, 2, ""); err == nil {
		t.Error("reached a closed server")
	}
}

func TestFormatAddressAbroad(t *testing.T) {
	const display = "埃菲尔铁塔, 巴黎, 75007, 法国"
	if got := formatAddress(display, "75007", "fr", "zh"); got != display {
		t.Fatalf("got %q", got)
	}
}
