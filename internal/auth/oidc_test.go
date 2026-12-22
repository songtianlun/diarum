package auth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/songtianlun/diarum/internal/store"
)

func envOf(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func lookupOf(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func noFile(string) ([]byte, error) { return nil, os.ErrNotExist }

func TestOIDCConfigFromEnv(t *testing.T) {
	base := map[string]string{
		"DIARUM_OIDC_ISSUER":       "https://sso.example.com/realms/home",
		"DIARUM_OIDC_CLIENT_ID":    "diarum",
		"DIARUM_OIDC_REDIRECT_URL": fakeRedirectURL,
	}
	with := func(extra map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range extra {
			if v == "" {
				delete(out, k)
			} else {
				out[k] = v
			}
		}
		return out
	}

	if cfg, err := OIDCConfigFromEnv(lookupOf(nil), noFile); cfg != nil || err != nil {
		t.Fatalf("no settings should mean no single sign-on, got %v, %v", cfg, err)
	}

	cfg, err := OIDCConfigFromEnv(lookupOf(base), noFile)
	if err != nil {
		t.Fatalf("minimal config: %v", err)
	}
	if strings.Join(cfg.Scopes, " ") != "openid profile email" || cfg.Name != "SSO" || cfg.ClientSecret != "" {
		t.Fatalf("defaults not applied: %+v", cfg)
	}

	cfg, err = OIDCConfigFromEnv(lookupOf(with(map[string]string{
		"DIARUM_OIDC_SCOPES":             "openid, groups",
		"DIARUM_OIDC_NAME":               "Keycloak",
		"DIARUM_OIDC_CLIENT_SECRET_FILE": "/run/secrets/oidc",
	})), func(path string) ([]byte, error) {
		if path != "/run/secrets/oidc" {
			t.Fatalf("read %q", path)
		}
		return []byte(" from-file\n"), nil
	})
	if err != nil {
		t.Fatalf("full config: %v", err)
	}
	if strings.Join(cfg.Scopes, " ") != "openid groups" || cfg.Name != "Keycloak" || cfg.ClientSecret != "from-file" {
		t.Fatalf("settings not read: %+v", cfg)
	}

	// Anything half-configured or malformed must stop the server rather
	// than leave single sign-on quietly off.
	invalid := map[string]map[string]string{
		"only a name":            {"DIARUM_OIDC_NAME": "Keycloak"},
		"no issuer":              with(map[string]string{"DIARUM_OIDC_ISSUER": ""}),
		"no client id":           with(map[string]string{"DIARUM_OIDC_CLIENT_ID": ""}),
		"no redirect":            with(map[string]string{"DIARUM_OIDC_REDIRECT_URL": ""}),
		"issuer not a url":       with(map[string]string{"DIARUM_OIDC_ISSUER": "sso.example.com"}),
		"issuer wrong scheme":    with(map[string]string{"DIARUM_OIDC_ISSUER": "ftp://sso.example.com"}),
		"issuer with query":      with(map[string]string{"DIARUM_OIDC_ISSUER": "https://sso.example.com/?a=b"}),
		"issuer with userinfo":   with(map[string]string{"DIARUM_OIDC_ISSUER": "https://u:p@sso.example.com"}),
		"issuer unparseable":     with(map[string]string{"DIARUM_OIDC_ISSUER": "https://sso.example.com/%zz"}),
		"redirect wrong path":    with(map[string]string{"DIARUM_OIDC_REDIRECT_URL": "https://diary.example.com/callback"}),
		"redirect relative":      with(map[string]string{"DIARUM_OIDC_REDIRECT_URL": OIDCCallbackPath}),
		"redirect with query":    with(map[string]string{"DIARUM_OIDC_REDIRECT_URL": fakeRedirectURL + "?x=1"}),
		"redirect with fragment": with(map[string]string{"DIARUM_OIDC_REDIRECT_URL": fakeRedirectURL + "#x"}),
		"redirect unparseable":   with(map[string]string{"DIARUM_OIDC_REDIRECT_URL": "https://diary.example.com/%zz"}),
		"scopes without openid":  with(map[string]string{"DIARUM_OIDC_SCOPES": "profile email"}),
		"two secrets":            with(map[string]string{"DIARUM_OIDC_CLIENT_SECRET": "a", "DIARUM_OIDC_CLIENT_SECRET_FILE": "/x"}),
		"unreadable secret file": with(map[string]string{"DIARUM_OIDC_CLIENT_SECRET_FILE": "/missing"}),
	}
	for name, env := range invalid {
		if cfg, err := OIDCConfigFromEnv(lookupOf(env), noFile); err == nil {
			t.Errorf("%s: accepted as %+v", name, cfg)
		}
	}
	if _, err := OIDCConfigFromEnv(lookupOf(with(map[string]string{"DIARUM_OIDC_CLIENT_SECRET_FILE": "/empty"})), func(string) ([]byte, error) { return []byte("\n"), nil }); err == nil {
		t.Error("an empty secret file was accepted")
	}
}

func TestNewOIDCValidates(t *testing.T) {
	good := OIDCConfig{Issuer: "https://sso.test", ClientID: "c", RedirectURL: "http://diary.test" + OIDCCallbackPath}
	if _, err := NewOIDC(OIDCConfig{}, []byte("secret")); err == nil {
		t.Error("empty config accepted")
	}
	if _, err := NewOIDC(good, nil); err == nil {
		t.Error("empty auth secret accepted: sign-in attempts would be signed with an empty key")
	}
	o, err := NewOIDC(good, []byte("secret"))
	if err != nil {
		t.Fatalf("NewOIDC: %v", err)
	}
	if o.Name() != "SSO" || o.SecureCookies() {
		t.Fatalf("name %q secure %v", o.Name(), o.SecureCookies())
	}
	good.RedirectURL = fakeRedirectURL
	if o, _ = NewOIDC(good, []byte("secret")); !o.SecureCookies() {
		t.Error("an https site must mark its sign-in cookies Secure")
	}
}

func newTestOIDC(t *testing.T, p *fakeProvider) *OIDC {
	t.Helper()
	o, err := NewOIDC(p.config(), []byte("server-auth-secret"))
	if err != nil {
		t.Fatalf("NewOIDC: %v", err)
	}
	return o
}

// signIn runs a whole sign-in and returns what Complete made of it.
func signIn(t *testing.T, o *OIDC, p *fakeProvider) (*Identity, error) {
	t.Helper()
	authURL, flow, err := o.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	state, code := p.authorize(authURL)
	return o.Complete(context.Background(), flow, state, code)
}

func TestOIDCSignIn(t *testing.T) {
	p := newFakeProvider(t)
	o := newTestOIDC(t, p)

	identity, err := signIn(t, o, p)
	if err != nil {
		t.Fatalf("sign-in: %v", err)
	}
	want := Identity{Issuer: p.server.URL, Subject: "sub-123", Username: "alice", Email: "alice@example.com"}
	if identity.Issuer != want.Issuer || identity.Subject != want.Subject || identity.Username != want.Username || identity.Email != want.Email || len(identity.Groups) != 0 {
		t.Fatalf("identity = %+v, want %+v", *identity, want)
	}
}

func TestOIDCIssuerAndCookieScheme(t *testing.T) {
	base := OIDCConfig{ClientID: "c", RedirectURL: "https://diary.test" + OIDCCallbackPath}
	for issuer, ok := range map[string]bool{
		"https://sso.test":            true,
		"http://localhost:8080/realm": true,
		"http://127.0.0.1:8080":       true,
		"http://[::1]:8080":           true,
		"http://sso.test":             false,
		"http://192.168.1.5":          false,
	} {
		cfg := base
		cfg.Issuer = issuer
		if _, err := NewOIDC(cfg, []byte("secret")); (err == nil) != ok {
			t.Errorf("issuer %q: accepted=%v, want %v", issuer, err == nil, ok)
		}
	}
	// Browsers read the scheme without regard to case, and so must we.
	for _, redirect := range []string{"HTTPS://diary.test" + OIDCCallbackPath, "Https://diary.test" + OIDCCallbackPath} {
		cfg := base
		cfg.Issuer, cfg.RedirectURL = "https://sso.test", redirect
		o, err := NewOIDC(cfg, []byte("secret"))
		if err != nil || !o.SecureCookies() {
			t.Errorf("redirect %q: %v, secure cookies %v", redirect, err, err == nil && o.SecureCookies())
		}
	}
}

func TestOIDCConfigPresentButEmpty(t *testing.T) {
	// A compose file with ${VAR:-} and a missing .env sets every variable
	// to nothing; that is a broken configuration, not an absent one.
	for _, values := range []map[string]string{
		{"DIARUM_OIDC_ISSUER": "", "DIARUM_OIDC_CLIENT_ID": "", "DIARUM_OIDC_REDIRECT_URL": ""},
		{"DIARUM_OIDC_ISSUER": "   "},
		{"DIARUM_OIDC_ALLOWED_GROUPS": "journal"},
	} {
		if cfg, err := OIDCConfigFromEnv(lookupOf(values), noFile); err == nil || cfg != nil {
			t.Errorf("%v accepted", values)
		}
	}
	cfg, err := OIDCConfigFromEnv(lookupOf(map[string]string{
		"DIARUM_OIDC_ISSUER":         "https://sso.example.com",
		"DIARUM_OIDC_CLIENT_ID":      "diarum",
		"DIARUM_OIDC_REDIRECT_URL":   fakeRedirectURL,
		"DIARUM_OIDC_ALLOWED_GROUPS": " journal, Family Members ,, /parents/journal ",
	}), noFile)
	if err != nil || strings.Join(cfg.AllowedGroups, "|") != "journal|Family Members|/parents/journal" || cfg.GroupsClaim != "groups" {
		t.Fatalf("groups = %+v, %v", cfg, err)
	}
	full := map[string]string{
		"DIARUM_OIDC_ISSUER":       "https://sso.example.com",
		"DIARUM_OIDC_CLIENT_ID":    "diarum",
		"DIARUM_OIDC_REDIRECT_URL": fakeRedirectURL,
	}
	// A group list that names nothing, or an empty claim name, would mean
	// "no group limit"; both stop the server instead.
	for key, value := range map[string]string{"DIARUM_OIDC_ALLOWED_GROUPS": " , ", "DIARUM_OIDC_GROUPS_CLAIM": " "} {
		values := map[string]string{key: value}
		for k, v := range full {
			values[k] = v
		}
		if cfg, err := OIDCConfigFromEnv(lookupOf(values), noFile); err == nil || cfg != nil {
			t.Errorf("%s=%q accepted", key, value)
		}
	}
	for _, issuer := range []string{"HTTPS://sso.example.com", "https://SSO.example.com"} {
		values := map[string]string{"DIARUM_OIDC_ISSUER": issuer}
		for k, v := range full {
			if k != "DIARUM_OIDC_ISSUER" {
				values[k] = v
			}
		}
		if _, err := OIDCConfigFromEnv(lookupOf(values), noFile); err == nil {
			t.Errorf("issuer %q accepted", issuer)
		}
	}
	unknown := UnknownOIDCSettings([]string{"PATH=/bin", "DIARUM_OIDC_ISSUER=x", "DIARUM_OIDC_ALLOWED_GROUP=journal", "diarum_oidc_name=x", "DIARUM_DATA_PATH=/d", "NOEQUALS",
		// What Kubernetes injects for a Service called diarum-oidc-proxy.
		"DIARUM_OIDC_PROXY_SERVICE_HOST=10.0.0.1", "DIARUM_OIDC_PROXY_SERVICE_PORT=80", "DIARUM_OIDC_PROXY_SERVICE_PORT_HTTP=80",
		"DIARUM_OIDC_PROXY_PORT=tcp://10.0.0.1:80", "DIARUM_OIDC_PROXY_PORT_80_TCP=tcp://10.0.0.1:80", "DIARUM_OIDC_PROXY_PORT_80_TCP_ADDR=10.0.0.1",
		// A typo that merely looks like one is still caught.
		"DIARUM_OIDC_ALLOWED_GROUPS_PORT=journal", "DIARUM_OIDC_ALLOWED_GROUP_SERVICE_PORT=80"})
	if strings.Join(unknown, ",") != "DIARUM_OIDC_ALLOWED_GROUP,diarum_oidc_name,DIARUM_OIDC_ALLOWED_GROUPS_PORT,DIARUM_OIDC_ALLOWED_GROUP_SERVICE_PORT" {
		t.Errorf("unknown settings = %v", unknown)
	}
	for _, group := range []string{"/", "/journal/", "//journal", "/family//journal"} {
		values := map[string]string{"DIARUM_OIDC_ALLOWED_GROUPS": "journal," + group}
		for k, v := range full {
			values[k] = v
		}
		if _, err := OIDCConfigFromEnv(lookupOf(values), noFile); err == nil {
			t.Errorf("impossible group %q accepted", group)
		}
	}
	for _, issuer := range []string{"https://sso.example.com/realms/home", "https://tenant.auth0.example/", "http://localhost:8080"} {
		if err := CheckIssuer(issuer); err != nil {
			t.Errorf("CheckIssuer(%q) = %v", issuer, err)
		}
	}
	for _, issuer := range []string{"not a url", "https://u@sso.example.com", "https://sso.example.com?x=1", "https://sso.example.com?", "https://sso.example.com#f", "http://sso.example.com"} {
		if err := CheckIssuer(issuer); err == nil {
			t.Errorf("CheckIssuer(%q) accepted", issuer)
		}
	}
}

func TestOIDCGroups(t *testing.T) {
	p := newFakeProvider(t)
	cfg := p.config()
	cfg.AllowedGroups = []string{"journal"}
	o, err := NewOIDC(cfg, []byte("server-auth-secret"))
	if err != nil {
		t.Fatal(err)
	}
	if !o.GroupGated() || newTestOIDC(t, p).GroupGated() {
		t.Fatal("GroupGated is wrong")
	}
	cases := []struct {
		name   string
		groups any
		admit  bool
	}{
		{"member by name", []any{"family", "journal"}, true},
		{"member by full path", []any{"/journal"}, true},
		{"a single string", "journal", true},
		{"not a member", []any{"family"}, false},
		{"a subgroup of the same name elsewhere", []any{"/family/journal"}, false},
		{"no claim", nil, false},
		{"claim of the wrong type", 42, false},
		{"non-strings in the list", []any{7, map[string]any{"name": "journal"}}, false},
	}
	// A configured path matches that exact path only.
	strict := p.config()
	strict.AllowedGroups = []string{"/parents/journal", "Family Members"}
	strictOIDC, err := NewOIDC(strict, []byte("server-auth-secret"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		groups []string
		admit  bool
	}{
		{[]string{"/parents/journal"}, true},
		{[]string{"journal"}, false},
		{[]string{"/journal"}, false},
		{[]string{"/other/journal"}, false},
		{[]string{"Family Members"}, true},
		{[]string{"Family"}, false},
		{[]string{"Members"}, false},
	} {
		if got := strictOIDC.Admits(&Identity{Groups: tc.groups}); got != tc.admit {
			t.Errorf("strict %v: admitted=%v, want %v", tc.groups, got, tc.admit)
		}
	}
	for _, tc := range cases {
		p.set(func() {
			p.mutate = func(c jwt.MapClaims) {
				if tc.groups == nil {
					delete(c, "groups")
				} else {
					c["groups"] = tc.groups
				}
			}
		})
		identity, err := signIn(t, o, p)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if o.Admits(identity) != tc.admit {
			t.Errorf("%s: admitted=%v, want %v (groups %v)", tc.name, !tc.admit, tc.admit, identity.Groups)
		}
		if !newTestOIDC(t, p).Admits(identity) {
			t.Errorf("%s: without a group list everyone is admitted", tc.name)
		}
	}
	// A profile claim of an unexpected type is ignored, not fatal.
	p.set(func() { p.mutate = func(c jwt.MapClaims) { c["preferred_username"] = 12345; c["email"] = []any{"x"} } })
	identity, err := signIn(t, o, p)
	if err != nil || identity.Subject != "sub-123" || identity.Username != "" || identity.Email != "" {
		t.Fatalf("odd claims: %+v, %v", identity, err)
	}
}

func TestOIDCIdentityClaims(t *testing.T) {
	p := newFakeProvider(t)
	o := newTestOIDC(t, p)
	cases := []struct {
		name         string
		mutate       func(jwt.MapClaims)
		wantUsername string
		wantEmail    string
	}{
		{"unverified email is not kept", func(c jwt.MapClaims) { c["email_verified"] = false }, "alice", ""},
		{"missing email_verified is not kept", func(c jwt.MapClaims) { delete(c, "email_verified") }, "alice", ""},
		{"string true counts as verified", func(c jwt.MapClaims) { c["email_verified"] = "true" }, "alice", "alice@example.com"},
		{"string false does not", func(c jwt.MapClaims) { c["email_verified"] = "false" }, "alice", ""},
		{"email suggests a username", func(c jwt.MapClaims) { delete(c, "preferred_username") }, "alice@example.com", "alice@example.com"},
		{"name is the last resort", func(c jwt.MapClaims) {
			delete(c, "preferred_username")
			delete(c, "email")
			c["name"] = " Alice A "
		}, "Alice A", ""},
		{"nothing to go on", func(c jwt.MapClaims) {
			delete(c, "preferred_username")
			delete(c, "email")
		}, "", ""},
	}
	for _, tc := range cases {
		p.set(func() { p.mutate = tc.mutate })
		identity, err := signIn(t, o, p)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if identity.Username != tc.wantUsername || identity.Email != tc.wantEmail {
			t.Errorf("%s: username %q email %q, want %q %q", tc.name, identity.Username, identity.Email, tc.wantUsername, tc.wantEmail)
		}
	}
}

// Every way the provider's answer can be wrong must end in an error, never
// in an identity.
func TestOIDCRejectsBadTokens(t *testing.T) {
	_, otherKey := fakeKeys(t)
	cases := []struct {
		name  string
		setup func(p *fakeProvider)
	}{
		{"wrong audience", func(p *fakeProvider) { p.mutate = func(c jwt.MapClaims) { c["aud"] = "another-app" } }},
		{"wrong issuer", func(p *fakeProvider) { p.mutate = func(c jwt.MapClaims) { c["iss"] = "https://evil.example.com" } }},
		{"expired", func(p *fakeProvider) {
			p.mutate = func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() }
		}},
		{"nonce from another sign-in", func(p *fakeProvider) { p.mutate = func(c jwt.MapClaims) { c["nonce"] = "someone-elses" } }},
		{"no nonce", func(p *fakeProvider) { p.mutate = func(c jwt.MapClaims) { delete(c, "nonce") } }},
		{"no subject", func(p *fakeProvider) { p.mutate = func(c jwt.MapClaims) { delete(c, "sub") } }},
		{"signed by an unknown key", func(p *fakeProvider) { p.signWith = otherKey }},
		{"no id_token at all", func(p *fakeProvider) { p.omitIDToken = true }},
	}
	for _, tc := range cases {
		p := newFakeProvider(t)
		o := newTestOIDC(t, p)
		p.set(func() { tc.setup(p) })
		if identity, err := signIn(t, o, p); err == nil {
			t.Errorf("%s: signed in as %+v", tc.name, identity)
		}
	}
}

func TestOIDCRejectsBadFlows(t *testing.T) {
	p := newFakeProvider(t)
	o := newTestOIDC(t, p)
	begin := func() (flow, state, code string) {
		authURL, flow, err := o.Begin()
		if err != nil {
			t.Fatalf("Begin: %v", err)
		}
		state, code = p.authorize(authURL)
		return flow, state, code
	}
	mustBeFlowError := func(name string, flow, state, code string) {
		t.Helper()
		identity, err := o.Complete(context.Background(), flow, state, code)
		if !errors.Is(err, ErrOIDCFlow) {
			t.Errorf("%s: got %+v, %v; want ErrOIDCFlow", name, identity, err)
		}
	}

	flow, state, code := begin()
	mustBeFlowError("no cookie", "", state, code)
	mustBeFlowError("no state", flow, "", code)
	mustBeFlowError("no code", flow, state, "")
	mustBeFlowError("state from another attempt", flow, "other-state", code)
	mustBeFlowError("garbage cookie", "not-a-token", state, code)

	// A cookie from another browser's attempt does not match this state.
	otherFlow, _, _ := begin()
	mustBeFlowError("another browser's cookie", otherFlow, state, code)

	// A session token is signed with a different key, so it cannot pose as
	// a sign-in attempt; nor can an attempt pose as a session.
	s := newTestStore(t)
	svc := NewService(s)
	session, err := svc.IssueToken(newTestUser(t, s))
	if err != nil {
		t.Fatal(err)
	}
	mustBeFlowError("session token as cookie", session, state, code)
	own, err := NewOIDC(p.config(), s.AuthSecret)
	if err != nil {
		t.Fatal(err)
	}
	_, ownFlow, err := own.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if user, err := svc.ParseToken(ownFlow); err == nil {
		t.Errorf("a sign-in attempt cookie was accepted as a session for %v", user)
	}

	// A cookie signed with the right key but for another purpose.
	wrongAudience, err := jwt.NewWithClaims(jwt.SigningMethodHS256, flowClaims{State: state, Nonce: "n", Verifier: "v", RegisteredClaims: jwt.RegisteredClaims{
		Audience:  jwt.ClaimStrings{"something-else"},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
	}}).SignedString(o.flowKey)
	if err != nil {
		t.Fatal(err)
	}
	mustBeFlowError("wrong audience", wrongAudience, state, code)
	noExpiry, err := jwt.NewWithClaims(jwt.SigningMethodHS256, flowClaims{State: state, Nonce: "n", Verifier: "v", RegisteredClaims: jwt.RegisteredClaims{
		Audience: jwt.ClaimStrings{flowAudience},
	}}).SignedString(o.flowKey)
	if err != nil {
		t.Fatal(err)
	}
	mustBeFlowError("no expiry", noExpiry, state, code)
	incomplete, err := jwt.NewWithClaims(jwt.SigningMethodHS256, flowClaims{State: state, RegisteredClaims: jwt.RegisteredClaims{
		Audience:  jwt.ClaimStrings{flowAudience},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
	}}).SignedString(o.flowKey)
	if err != nil {
		t.Fatal(err)
	}
	mustBeFlowError("no nonce or verifier", incomplete, state, code)

	// An attempt left open too long.
	flow, state, code = begin()
	o.now = func() time.Time { return time.Now().Add(flowLifetime + time.Second) }
	mustBeFlowError("expired attempt", flow, state, code)
	o.now = time.Now

	// The right state with the wrong PKCE verifier: the provider refuses.
	flow, state, code = begin()
	strangerFlow, _, _ := begin()
	claims := &flowClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(strangerFlow, claims); err != nil {
		t.Fatal(err)
	}
	original := &flowClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(flow, original); err != nil {
		t.Fatal(err)
	}
	original.Verifier = claims.Verifier
	forged, err := jwt.NewWithClaims(jwt.SigningMethodHS256, original).SignedString(o.flowKey)
	if err != nil {
		t.Fatal(err)
	}
	if identity, err := o.Complete(context.Background(), forged, state, code); err == nil || errors.Is(err, ErrOIDCFlow) {
		t.Errorf("wrong PKCE verifier: got %+v, %v; want the provider's refusal", identity, err)
	}

	// A code works once.
	flow, state, code = begin()
	if _, err := o.Complete(context.Background(), flow, state, code); err != nil {
		t.Fatalf("first use: %v", err)
	}
	if identity, err := o.Complete(context.Background(), flow, state, code); err == nil {
		t.Errorf("replayed code signed in as %+v", identity)
	}
}

func TestOIDCWrongClientSecret(t *testing.T) {
	p := newFakeProvider(t)
	cfg := p.config()
	cfg.ClientSecret = "wrong"
	o, err := NewOIDC(cfg, []byte("server-auth-secret"))
	if err != nil {
		t.Fatal(err)
	}
	if identity, err := signIn(t, o, p); err == nil {
		t.Errorf("signed in as %+v with the wrong client secret", identity)
	}
}

// The provider being down must not stop the server, and must heal without a
// restart.
func TestOIDCProviderDownThenBack(t *testing.T) {
	p := newFakeProvider(t)
	p.set(func() { p.down = true })
	o := newTestOIDC(t, p)
	if _, _, err := o.Begin(); err == nil {
		t.Fatal("Begin succeeded with the provider down")
	}
	if _, err := o.Complete(context.Background(), validFlowCookie(t, o, "s"), "s", "code"); err == nil || errors.Is(err, ErrOIDCFlow) {
		t.Fatalf("Complete with the provider down: %v", err)
	}
	p.set(func() { p.down = false })
	if _, err := signIn(t, o, p); err != nil {
		t.Fatalf("sign-in after the provider came back: %v", err)
	}
	// Discovery is done once; the provider going away afterwards does not
	// stop sign-ins from starting.
	p.set(func() { p.down = true })
	if _, _, err := o.Begin(); err != nil {
		t.Fatalf("Begin after discovery: %v", err)
	}
}

func validFlowCookie(t *testing.T, o *OIDC, state string) string {
	t.Helper()
	cookie, err := jwt.NewWithClaims(jwt.SigningMethodHS256, flowClaims{State: state, Nonce: "n", Verifier: "v", RegisteredClaims: jwt.RegisteredClaims{
		Audience:  jwt.ClaimStrings{flowAudience},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
	}}).SignedString(o.flowKey)
	if err != nil {
		t.Fatal(err)
	}
	return cookie
}

func TestOIDCTickets(t *testing.T) {
	p := newFakeProvider(t)
	o := newTestOIDC(t, p)

	value, err := o.IssueTicket("user-1")
	if err != nil {
		t.Fatalf("IssueTicket: %v", err)
	}
	if _, ok := o.RedeemTicket("unknown"); ok {
		t.Error("an unknown ticket was redeemed")
	}
	if _, ok := o.RedeemTicket(""); ok {
		t.Error("an empty ticket was redeemed")
	}
	if userID, ok := o.RedeemTicket(value); !ok || userID != "user-1" {
		t.Fatalf("RedeemTicket = %q, %v", userID, ok)
	}
	if _, ok := o.RedeemTicket(value); ok {
		t.Error("a ticket was redeemed twice")
	}

	// Expired tickets are refused, and swept when the next one is issued.
	now := time.Now()
	o.now = func() time.Time { return now }
	stale, _ := o.IssueTicket("user-2")
	swept, _ := o.IssueTicket("user-3")
	now = now.Add(ticketLifetime)
	if _, ok := o.RedeemTicket(stale); ok {
		t.Error("an expired ticket was redeemed")
	}
	if _, err := o.IssueTicket("user-4"); err != nil {
		t.Fatal(err)
	}
	if _, kept := o.tickets[swept]; kept || len(o.tickets) != 1 {
		t.Errorf("expired tickets were not swept: %d left", len(o.tickets))
	}

	// The table cannot be grown without limit.
	for n := 0; len(o.tickets) < maxTickets; n++ {
		if _, err := o.IssueTicket(fmt.Sprintf("user-%d", n)); err != nil {
			t.Fatalf("IssueTicket below the limit: %v", err)
		}
	}
	if _, err := o.IssueTicket("one-too-many"); err == nil {
		t.Error("a ticket was issued past the limit")
	}
}

// One account signing in over and over only ever displaces its own
// uncollected sign-ins, so it cannot lock anyone else out.
func TestOIDCTicketsPerUser(t *testing.T) {
	o := newTestOIDC(t, newFakeProvider(t))
	victim, err := o.IssueTicket("victim")
	if err != nil {
		t.Fatal(err)
	}
	var mine []string
	for n := 0; n < maxTickets*2; n++ {
		value, err := o.IssueTicket("attacker")
		if err != nil {
			t.Fatalf("attempt %d: %v", n, err)
		}
		mine = append(mine, value)
	}
	if len(o.tickets) != maxTicketsPerUser+1 {
		t.Fatalf("%d tickets held, want %d", len(o.tickets), maxTicketsPerUser+1)
	}
	if _, ok := o.RedeemTicket(mine[0]); ok {
		t.Error("the oldest of the attacker's tickets survived")
	}
	if userID, ok := o.RedeemTicket(mine[len(mine)-1]); !ok || userID != "attacker" {
		t.Error("the newest ticket was displaced")
	}
	if userID, ok := o.RedeemTicket(victim); !ok || userID != "victim" {
		t.Error("someone else's ticket was displaced")
	}
}

func TestPolicyFromEnv(t *testing.T) {
	cases := []struct {
		registration, passwordLogin string
		sso                         bool
		want                        Policy
		wantErr                     bool
	}{
		{"", "", false, Policy{true, PasswordLoginAll}, false},
		// Accounts come from the identity provider once there is one.
		{"", "", true, Policy{false, PasswordLoginAll}, false},
		{"open", "", true, Policy{true, PasswordLoginAll}, false},
		{" Closed ", "ADMIN", false, Policy{false, PasswordLoginAdmin}, false},
		{"", "all", true, Policy{false, PasswordLoginAll}, false},
		// A typo must not fall back to the permissive default.
		{"close", "", false, Policy{}, true},
		{"", "admins", false, Policy{}, true},
	}
	for _, tc := range cases {
		got, err := PolicyFromEnv(envOf(map[string]string{"DIARUM_REGISTRATION": tc.registration, "DIARUM_PASSWORD_LOGIN": tc.passwordLogin}), tc.sso)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("registration=%q password=%q sso=%v: got %+v, %v", tc.registration, tc.passwordLogin, tc.sso, got, err)
		}
	}
	if NewService(nil).Policy != DefaultPolicy() {
		t.Error("a new service must start with the default policy")
	}
}

func TestPasswordPolicy(t *testing.T) {
	svc := NewService(newTestStore(t))
	hash, err := svc.HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	// An account created through single sign-on has no hash; nothing, not
	// even an empty password, may match it.
	for _, password := range []string{"", "correct horse"} {
		if svc.VerifyPassword("", password) {
			t.Errorf("password %q matched an account without a password", password)
		}
	}
	if !svc.VerifyPassword(hash, "correct horse") || svc.VerifyPassword(hash, "") {
		t.Error("password verification is broken")
	}

	admin, user := &store.User{Role: store.RoleAdmin}, &store.User{Role: store.RoleUser}
	if !svc.PasswordLoginAllowed(admin) || !svc.PasswordLoginAllowed(user) {
		t.Error("by default everyone may use a password")
	}
	svc.Policy.PasswordLogin = PasswordLoginAdmin
	if !svc.PasswordLoginAllowed(admin) || svc.PasswordLoginAllowed(user) {
		t.Error("admin-only password sign-in must admit admins and nobody else")
	}
}

func TestClaimAt(t *testing.T) {
	profile := map[string]any{
		"groups":                            []any{"/family/journal"},
		"https://example.com/roles":         []any{"editor"},
		"resource_access":                   map[string]any{"diarum": map[string]any{"roles": []any{"journal"}}, "other": map[string]any{"roles": []any{"admin"}}},
		"urn:zitadel:iam:org:project:roles": map[string]any{"journal": map[string]any{"org": "home"}, "admin": map[string]any{}},
		"name":                              "Alice",
		// An exact name wins over a nested path with the same spelling.
		"resource_access.diarum.roles": []any{"exact"},
	}
	for name, want := range map[string]string{
		"groups":                            "/family/journal",
		"https://example.com/roles":         "editor",
		"resource_access.diarum.roles":      "exact",
		"resource_access.other.roles":       "admin",
		"urn:zitadel:iam:org:project:roles": "",
		"resource_access.nobody.roles":      "",
		"resource_access":                   "",
		"name.first":                        "",
		"missing":                           "",
	} {
		if got := strings.Join(stringList(claimAt(profile, name)), "|"); got != want {
			t.Errorf("claim %q = %q, want %q", name, got, want)
		}
	}
	delete(profile, "resource_access.diarum.roles")
	if got := strings.Join(stringList(claimAt(profile, "resource_access.diarum.roles")), "|"); got != "journal" {
		t.Errorf("nested client roles = %q", got)
	}
}
