// Package geocode names places: it turns coordinates into an address using a
// Nominatim server (https://nominatim.org).
package geocode

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultURL is OpenStreetMap's public server. It needs no account, asks for
// at most one request a second, and must be told which application is asking.
const DefaultURL = "https://nominatim.openstreetmap.org/reverse"

const (
	userAgent   = "Diarum-Checkins/1.0"
	timeout     = 6 * time.Second
	minInterval = time.Second
	cacheLimit  = 1000
)

// Place is what is known about a spot; both fields may be empty.
type Place struct {
	// Name is the building, business or street, without the rest.
	Name    string `json:"name"`
	Address string `json:"address"`
}

// Geocoder looks places up, one at a time, and remembers them.
type Geocoder struct {
	endpoint string
	client   *http.Client
	interval time.Duration

	// turn is held by the request under way.
	turn chan struct{}
	last time.Time

	mu    sync.Mutex
	cache map[string]Place
}

// New returns a Geocoder for a Nominatim reverse endpoint. An empty setting
// means DefaultURL; "off" turns look-ups off.
func New(setting string) (*Geocoder, error) {
	setting = strings.TrimSpace(setting)
	g := &Geocoder{client: &http.Client{Timeout: timeout}, interval: minInterval, turn: make(chan struct{}, 1), cache: map[string]Place{}}
	if strings.EqualFold(setting, "off") {
		return g, nil
	}
	if setting == "" {
		setting = DefaultURL
	}
	parsed, err := url.Parse(setting)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("geocoder must be an http(s) URL or \"off\", not %q", setting)
	}
	g.endpoint = setting
	return g, nil
}

// Reverse names the place at WGS84 coordinates, in language (an
// Accept-Language value) where possible. Turned off, it knows no place.
func (g *Geocoder) Reverse(ctx context.Context, lat, lng float64, language string) (Place, error) {
	if g == nil || g.endpoint == "" {
		return Place{}, nil
	}
	// Five decimals are about a metre, finer than any phone knows.
	latText, lngText := strconv.FormatFloat(lat, 'f', 5, 64), strconv.FormatFloat(lng, 'f', 5, 64)
	key := latText + "," + lngText + "," + language
	if place, ok := g.cached(key); ok {
		return place, nil
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case g.turn <- struct{}{}:
		defer func() { <-g.turn }()
	case <-ctx.Done():
		return Place{}, ctx.Err()
	}
	select {
	case <-time.After(time.Until(g.last.Add(g.interval))):
	case <-ctx.Done():
		return Place{}, ctx.Err()
	}
	defer func() { g.last = time.Now() }()

	place, err := g.fetch(ctx, latText, lngText, language)
	if err != nil {
		return Place{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.cache) >= cacheLimit {
		clear(g.cache)
	}
	g.cache[key] = place
	return place, nil
}

func (g *Geocoder) cached(key string) (Place, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	place, ok := g.cache[key]
	return place, ok
}

func (g *Geocoder) fetch(ctx context.Context, lat, lng, language string) (Place, error) {
	target, err := url.Parse(g.endpoint)
	if err != nil {
		return Place{}, err
	}
	query := target.Query()
	query.Set("format", "jsonv2")
	query.Set("zoom", "18")
	query.Set("lat", lat)
	query.Set("lon", lng)
	target.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return Place{}, err
	}
	req.Header.Set("User-Agent", userAgent)
	if language != "" {
		req.Header.Set("Accept-Language", language)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return Place{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Place{}, fmt.Errorf("geocoder answered %s", resp.Status)
	}
	// In the open sea the answer is an "error" field, and so no place.
	var body struct {
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
		Address     struct {
			Postcode    string `json:"postcode"`
			CountryCode string `json:"country_code"`
		} `json:"address"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return Place{}, err
	}
	return Place{Name: body.Name, Address: formatAddress(body.DisplayName, body.Address.Postcode, body.Address.CountryCode, language)}, nil
}

// formatAddress writes Chinese addresses the Chinese way, from the country
// down to the building; Nominatim lists every address the other way around.
func formatAddress(display, postcode, country, language string) string {
	if !strings.HasPrefix(strings.ToLower(language), "zh") {
		return display
	}
	switch country {
	case "cn", "hk", "mo", "tw":
	default:
		return display
	}
	var out strings.Builder
	parts := strings.Split(display, ", ")
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] != postcode {
			out.WriteString(parts[i])
		}
	}
	return out.String()
}
