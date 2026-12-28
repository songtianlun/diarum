package api

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/songtianlun/diarum/internal/auth"
)

// fakeProvider (the same one the auth package tests use; test helpers cannot
// be shared across packages without shipping them) is a minimal OpenID
// Connect provider: discovery, signing
// keys and a token endpoint that enforces the client secret and PKCE. The
// test plays the person signing in by calling authorize.
type fakeProvider struct {
	t      *testing.T
	server *httptest.Server
	key    *rsa.PrivateKey

	mu       sync.Mutex
	down     bool
	sessions map[string]fakeSession
	// mutate changes the ID token's claims before it is signed.
	mutate func(claims jwt.MapClaims)
	// signWith, when set, signs ID tokens with a key the provider does not publish.
	signWith    *rsa.PrivateKey
	omitIDToken bool
}

type fakeSession struct {
	nonce     string
	challenge string
}

const (
	fakeClientID     = "diarum"
	fakeClientSecret = "s3cret"
	fakeRedirectURL  = "https://diary.example.com" + auth.OIDCCallbackPath
)

var (
	fakeKeyOnce sync.Once
	fakeKey     *rsa.PrivateKey
)

func fakeSigningKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	fakeKeyOnce.Do(func() {
		var err error
		if fakeKey, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			t.Fatalf("generate key: %v", err)
		}
	})
	return fakeKey
}

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	key := fakeSigningKey(t)
	p := &fakeProvider{t: t, key: key, sessions: map[string]fakeSession{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		down := p.down
		p.mu.Unlock()
		if down {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, map[string]any{
			"issuer":                                p.server.URL,
			"authorization_endpoint":                p.server.URL + "/authorize",
			"token_endpoint":                        p.server.URL + "/token",
			"jwks_uri":                              p.server.URL + "/keys",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		public := p.key.PublicKey
		writeJSON(w, map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "k1", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(public.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(public.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/token", p.token)
	p.server = httptest.NewServer(mux)
	t.Cleanup(p.server.Close)
	return p
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (p *fakeProvider) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if unescaped, err := url.QueryUnescape(secret); err == nil {
		secret = unescaped
	}
	if id != fakeClientID || secret != fakeClientSecret {
		http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
		return
	}
	code := r.PostForm.Get("code")
	p.mu.Lock()
	session, found := p.sessions[code]
	delete(p.sessions, code)
	mutate, signWith, omit := p.mutate, p.signWith, p.omitIDToken
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if !found || base64.RawURLEncoding.EncodeToString(sum[:]) != session.challenge || r.PostForm.Get("redirect_uri") != fakeRedirectURL {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		return
	}
	reply := map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 60}
	if !omit {
		claims := jwt.MapClaims{
			"iss":                p.server.URL,
			"sub":                "sub-123",
			"aud":                fakeClientID,
			"exp":                time.Now().Add(time.Minute).Unix(),
			"iat":                time.Now().Unix(),
			"nonce":              session.nonce,
			"preferred_username": "alice",
			"email":              "alice@example.com",
			"email_verified":     true,
		}
		if mutate != nil {
			mutate(claims)
		}
		key := p.key
		if signWith != nil {
			key = signWith
		}
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		token.Header["kid"] = "k1"
		signed, err := token.SignedString(key)
		if err != nil {
			p.t.Errorf("sign id token: %v", err)
		}
		reply["id_token"] = signed
	}
	writeJSON(w, reply)
}

// authorize plays the person approving the sign-in at the provider: given
// the URL Begin produced, it returns the state and code the browser would
// carry back.
func (p *fakeProvider) authorize(authURL string) (state, code string) {
	p.t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		p.t.Fatalf("parse auth url: %v", err)
	}
	q := u.Query()
	if u.Path != "/authorize" || q.Get("response_type") != "code" || q.Get("client_id") != fakeClientID || q.Get("redirect_uri") != fakeRedirectURL || q.Get("code_challenge_method") != "S256" {
		p.t.Fatalf("unexpected authorization request: %s", authURL)
	}
	if q.Get("state") == "" || q.Get("nonce") == "" || q.Get("code_challenge") == "" {
		p.t.Fatalf("authorization request lacks state, nonce or PKCE challenge: %s", authURL)
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		p.t.Fatal(err)
	}
	code = base64.RawURLEncoding.EncodeToString(buf)
	p.mu.Lock()
	p.sessions[code] = fakeSession{nonce: q.Get("nonce"), challenge: q.Get("code_challenge")}
	p.mu.Unlock()
	return q.Get("state"), code
}

func (p *fakeProvider) set(change func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change()
}

func (p *fakeProvider) config() auth.OIDCConfig {
	return auth.OIDCConfig{Issuer: p.server.URL, ClientID: fakeClientID, ClientSecret: fakeClientSecret, RedirectURL: fakeRedirectURL}
}
