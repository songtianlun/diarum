package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"github.com/songtianlun/diarum/internal/audit"
	"github.com/songtianlun/diarum/internal/auth"
	"github.com/songtianlun/diarum/internal/backup"
	"github.com/songtianlun/diarum/internal/store"
)

// oidcTestEnv is a server with single sign-on against a fake provider, and
// the admin routes so tests can read the audit log.
type oidcTestEnv struct {
	*adminTestEnv
	auth     *auth.Service
	provider *fakeProvider
	oidc     *auth.OIDC
}

// newOIDCTestEnv starts with one account: root, the admin, password "pw".
// Pass withSSO false for a server without an identity provider.
func newOIDCTestEnv(t *testing.T, withSSO bool) *oidcTestEnv {
	t.Helper()
	if !withSSO {
		return newOIDCTestEnvWith(t, nil, true)
	}
	return newOIDCTestEnvWith(t, func(*auth.OIDCConfig) {}, true)
}

// newOIDCTestEnvWith adjusts the provider configuration with configure (nil
// for no single sign-on) and creates the root admin only when withAdmin.
func newOIDCTestEnvWith(t *testing.T, configure func(*auth.OIDCConfig), withAdmin bool) *oidcTestEnv {
	t.Helper()
	withSSO := configure != nil
	s := newTestStore(t)
	l, err := audit.New(s.DataDir, audit.Options{
		Settings:       s,
		Location:       time.UTC,
		NewObjectStore: func(backup.S3Config) (backup.ObjectStore, error) { return backup.NewMemoryStore(), nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	authService := auth.NewService(s)
	env := &oidcTestEnv{auth: authService}
	if withSSO {
		env.provider = newFakeProvider(t)
		cfg := env.provider.config()
		configure(&cfg)
		if env.oidc, err = auth.NewOIDC(cfg, s.AuthSecret); err != nil {
			t.Fatal(err)
		}
	}
	e := echo.New()
	e.Use(AuditMiddleware(l))
	e.Use(middleware.Recover())
	RegisterAuthRoutes(e, s, authService)
	RegisterOIDCRoutes(e, s, authService, env.oidc)
	RegisterAdminRoutes(e, s, authService.Middleware, l, "test", nil)

	env.adminTestEnv = &adminTestEnv{e: e, store: s, audit: l, tokens: map[string]string{}}
	if withAdmin {
		hash, _ := authService.HashPassword("pw")
		admin, err := s.CreateUser("root", "root@example.com", hash)
		if err != nil {
			t.Fatal(err)
		}
		token, err := authService.IssueToken(admin)
		if err != nil {
			t.Fatal(err)
		}
		env.admin, env.tokens[admin.ID] = admin, token
	}
	return env
}

// browser carries cookies between requests the way a browser would.
type browser struct {
	t       *testing.T
	e       *echo.Echo
	cookies map[string]*http.Cookie
}

func (env *oidcTestEnv) browser(t *testing.T) *browser {
	return &browser{t: t, e: env.e, cookies: map[string]*http.Cookie{}}
}

func (b *browser) request(method, target string) *httptest.ResponseRecorder {
	b.t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(""))
	for _, cookie := range b.cookies {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	b.e.ServeHTTP(rec, req)
	for _, cookie := range rec.Result().Cookies() {
		if cookie.MaxAge < 0 {
			delete(b.cookies, cookie.Name)
		} else {
			b.cookies[cookie.Name] = cookie
		}
	}
	return rec
}

// signIn clicks the sign-in button, approves at the provider and follows
// the browser back. It returns the reply to the callback.
func (b *browser) signIn(p *fakeProvider) *httptest.ResponseRecorder {
	b.t.Helper()
	rec := b.request(http.MethodGet, "/api/v1/auth/oidc/login")
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), p.server.URL+"/authorize?") {
		b.t.Fatalf("login = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	state, code := p.authorize(rec.Header().Get("Location"))
	return b.request(http.MethodGet, auth.OIDCCallbackPath+"?state="+url.QueryEscape(state)+"&code="+url.QueryEscape(code))
}

func userCount(t *testing.T, s *store.Store) int {
	t.Helper()
	var count int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestAuthConfigEndpoint(t *testing.T) {
	plain := newOIDCTestEnv(t, false)
	code, body := plain.do(t, nil, http.MethodGet, "/api/v1/auth/config", "")
	sso, _ := body["oidc"].(map[string]any)
	if code != http.StatusOK || body["registration"] != true || body["passwordLogin"] != "all" || sso["enabled"] != false {
		t.Fatalf("config without single sign-on = %d %v", code, body)
	}
	// Without a provider the sign-on endpoints do not exist at all.
	for _, probe := range [][2]string{
		{http.MethodGet, "/api/v1/auth/oidc/login"},
		{http.MethodGet, auth.OIDCCallbackPath},
		{http.MethodPost, "/api/v1/auth/oidc/exchange"},
	} {
		if code, _ := plain.do(t, nil, probe[0], probe[1], ""); code != http.StatusNotFound {
			t.Errorf("%s %s without single sign-on = %d, want 404", probe[0], probe[1], code)
		}
	}

	env := newOIDCTestEnv(t, true)
	env.auth.Policy = auth.Policy{RegistrationOpen: false, PasswordLogin: auth.PasswordLoginAdmin}
	code, body = env.do(t, nil, http.MethodGet, "/api/v1/auth/config", "")
	sso, _ = body["oidc"].(map[string]any)
	if code != http.StatusOK || body["registration"] != false || body["passwordLogin"] != "admin" || sso["enabled"] != true || sso["name"] != "SSO" {
		t.Fatalf("config with single sign-on = %d %v", code, body)
	}
}

func TestOIDCSignInCreatesAccountAndSession(t *testing.T) {
	env := newOIDCTestEnv(t, true)
	b := env.browser(t)

	// Starting: the cookie that ties the answer to this browser is not
	// readable by scripts, is HTTPS-only on an HTTPS site, and survives the
	// cross-site trip back.
	rec := b.request(http.MethodGet, "/api/v1/auth/oidc/login")
	flow := b.cookies["__Host-"+oidcFlowCookie]
	if flow == nil || !flow.HttpOnly || !flow.Secure || flow.SameSite != http.SameSiteLaxMode || flow.Path != "/" || flow.Domain != "" || flow.MaxAge <= 0 {
		t.Fatalf("flow cookie = %+v", flow)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("the redirect to the provider must not be cached")
	}
	state, code := env.provider.authorize(rec.Header().Get("Location"))

	// Coming back: the browser is sent to the sign-in page with nothing
	// secret in the URL, holding a ticket only this site's page can use.
	rec = b.request(http.MethodGet, auth.OIDCCallbackPath+"?state="+url.QueryEscape(state)+"&code="+url.QueryEscape(code))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != oidcDoneURL {
		t.Fatalf("callback = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if _, kept := b.cookies["__Host-"+oidcFlowCookie]; kept {
		t.Error("the flow cookie outlived the callback")
	}
	ticket := b.cookies["__Host-"+oidcTicketCookie]
	if ticket == nil || !ticket.HttpOnly || !ticket.Secure || ticket.SameSite != http.SameSiteStrictMode || ticket.Path != "/" || ticket.MaxAge <= 0 || ticket.MaxAge > 60 {
		t.Fatalf("ticket cookie = %+v", ticket)
	}
	if strings.Contains(rec.Header().Get("Location"), ticket.Value) {
		t.Fatal("the ticket leaked into the redirect URL")
	}

	// Collecting the session.
	rec = b.request(http.MethodPost, "/api/v1/auth/oidc/exchange")
	body := decodeJSONBody(t, rec)
	token, _ := body["token"].(string)
	record, _ := body["record"].(map[string]any)
	if rec.Code != http.StatusOK || token == "" || record["username"] != "alice" || record["email"] != "alice@example.com" || record["role"] != store.RoleUser {
		t.Fatalf("exchange = %d %v", rec.Code, body)
	}
	if _, kept := b.cookies["__Host-"+oidcTicketCookie]; kept {
		t.Error("the ticket cookie outlived the exchange")
	}
	me := performRequest(t, env.e, http.MethodGet, "/api/v1/auth/me", strings.NewReader(""), map[string]string{"Authorization": "Bearer " + token})
	if me.Code != http.StatusOK || decodeJSONBody(t, me)["username"] != "alice" {
		t.Fatalf("the session does not work: %d %s", me.Code, me.Body.String())
	}

	// The ticket works once, even when replayed by hand.
	replay := env.browser(t)
	replay.cookies["__Host-"+oidcTicketCookie] = ticket
	if rec := replay.request(http.MethodPost, "/api/v1/auth/oidc/exchange"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("replayed ticket = %d", rec.Code)
	}

	// The account is linked by issuer and subject, has no password, and a
	// second sign-in lands in it instead of creating another.
	alice, err := env.store.GetUserByExternalIdentity(env.provider.server.URL, "sub-123")
	if err != nil || alice.Username != "alice" || alice.PasswordHash != "" {
		t.Fatalf("linked account = %+v, %v", alice, err)
	}
	env.provider.set(func() {
		env.provider.mutate = func(c jwt.MapClaims) { c["preferred_username"], c["email"] = "renamed", "new@example.com" }
	})
	again := env.browser(t)
	if rec := again.signIn(env.provider); rec.Header().Get("Location") != oidcDoneURL {
		t.Fatalf("second sign-in went to %q", rec.Header().Get("Location"))
	}
	body = decodeJSONBody(t, again.request(http.MethodPost, "/api/v1/auth/oidc/exchange"))
	record, _ = body["record"].(map[string]any)
	if record["id"] != alice.ID || record["username"] != "alice" || userCount(t, env.store) != 2 {
		t.Fatalf("second sign-in = %v with %d users", body, userCount(t, env.store))
	}

	// No password signs in to an account that has none.
	for _, password := range []string{"alice", "x"} {
		if code, _ := env.do(t, nil, http.MethodPost, "/api/v1/auth/login", `{"usernameOrEmail":"alice","password":"`+password+`"}`); code != http.StatusUnauthorized {
			t.Errorf("password %q signed in to a single sign-on account: %d", password, code)
		}
	}

	// All of it is on the audit trail.
	all := env.entries(t, "")
	if entry := findEntry(all, func(e audit.Entry) bool {
		return e.Action == audit.ActionAuthRegister && e.UserID == alice.ID && e.Detail["method"] == "oidc"
	}); entry == nil {
		t.Errorf("account creation not recorded; have %+v", all)
	}
	logins := 0
	for _, entry := range all {
		if entry.Action == audit.ActionAuthLogin && entry.UserID == alice.ID && entry.Detail["method"] == "oidc" && entry.Status == 200 {
			logins++
		}
	}
	if logins != 2 {
		t.Errorf("recorded %d single sign-on logins, want 2", logins)
	}
	if entry := findEntry(all, func(e audit.Entry) bool {
		return e.Action == audit.ActionAuthLoginFail && e.Detail["stage"] == "exchange" && e.Status == 401
	}); entry == nil {
		t.Error("the replayed ticket was not recorded")
	}
	for _, entry := range all {
		if strings.Contains(entry.Path, code) || strings.Contains(entry.Path, state) {
			t.Fatalf("the authorization code or state reached the audit log: %+v", entry)
		}
	}
}

// Nothing short of a complete, matching answer from the provider creates
// an account or a ticket.
func TestOIDCSignInFailures(t *testing.T) {
	env := newOIDCTestEnv(t, true)
	mustFail := func(name string, rec *httptest.ResponseRecorder, b *browser) {
		t.Helper()
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != oidcFailedURL {
			t.Errorf("%s: %d to %q", name, rec.Code, rec.Header().Get("Location"))
		}
		if _, issued := b.cookies["__Host-"+oidcTicketCookie]; issued {
			t.Errorf("%s: a ticket was issued", name)
		}
		if rec := b.request(http.MethodPost, "/api/v1/auth/oidc/exchange"); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: exchange afterwards = %d", name, rec.Code)
		}
	}
	begin := func(b *browser) (state, code string) {
		rec := b.request(http.MethodGet, "/api/v1/auth/oidc/login")
		return env.provider.authorize(rec.Header().Get("Location"))
	}
	callback := func(b *browser, state, code string) *httptest.ResponseRecorder {
		return b.request(http.MethodGet, auth.OIDCCallbackPath+"?state="+url.QueryEscape(state)+"&code="+url.QueryEscape(code))
	}

	// A link to the callback opened in a browser that never started a
	// sign-in: the classic way to sign a victim in to an attacker's account.
	attacker := env.browser(t)
	state, code := begin(attacker)
	victim := env.browser(t)
	mustFail("callback without the flow cookie", callback(victim, state, code), victim)

	b := env.browser(t)
	state, code = begin(b)
	mustFail("wrong state", callback(b, "forged", code), b)

	b = env.browser(t)
	state, _ = begin(b)
	mustFail("wrong code", callback(b, state, "forged"), b)

	b = env.browser(t)
	begin(b)
	mustFail("cancelled at the provider", b.request(http.MethodGet, auth.OIDCCallbackPath+"?error=access_denied&state=x"), b)

	b = env.browser(t)
	mustFail("bare callback", b.request(http.MethodGet, auth.OIDCCallbackPath), b)

	b = env.browser(t)
	env.provider.set(func() { env.provider.mutate = func(c jwt.MapClaims) { c["aud"] = "another-app" } })
	state, code = begin(b)
	mustFail("token for another app", callback(b, state, code), b)
	env.provider.set(func() { env.provider.mutate = nil })

	if n := userCount(t, env.store); n != 1 {
		t.Fatalf("failed sign-ins created accounts: %d users", n)
	}

	// A ticket for an account that has since been deleted.
	b = env.browser(t)
	value, err := env.oidc.IssueTicket("gone")
	if err != nil {
		t.Fatal(err)
	}
	b.cookies["__Host-"+oidcTicketCookie] = &http.Cookie{Name: "__Host-" + oidcTicketCookie, Value: value}
	if rec := b.request(http.MethodPost, "/api/v1/auth/oidc/exchange"); rec.Code != http.StatusUnauthorized {
		t.Errorf("ticket for a deleted account = %d", rec.Code)
	}

	// Too many sign-ins waiting to be collected.
	for n := 0; ; n++ {
		if _, err := env.oidc.IssueTicket(fmt.Sprintf("filler-%d", n)); err != nil {
			break
		}
	}
	b = env.browser(t)
	mustFail("ticket table full", b.signIn(env.provider), b)

	all := env.entries(t, "")
	for _, stage := range []string{"flow", "provider", "verify", "ticket", "exchange"} {
		if entry := findEntry(all, func(e audit.Entry) bool {
			return e.Action == audit.ActionAuthLoginFail && e.Detail["method"] == "oidc" && e.Detail["stage"] == stage
		}); entry == nil {
			t.Errorf("no audit entry for a failure at stage %q", stage)
		}
	}
}

func TestOIDCProviderAndStoreOutages(t *testing.T) {
	env := newOIDCTestEnv(t, true)
	env.provider.set(func() { env.provider.down = true })
	b := env.browser(t)
	if rec := b.request(http.MethodGet, "/api/v1/auth/oidc/login"); rec.Code != http.StatusFound || rec.Header().Get("Location") != oidcFailedURL {
		t.Fatalf("login with the provider down = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	// Password sign-in is unaffected.
	if code, _ := env.do(t, nil, http.MethodPost, "/api/v1/auth/login", `{"usernameOrEmail":"root","password":"pw"}`); code != http.StatusOK {
		t.Fatalf("password sign-in with the provider down = %d", code)
	}
	env.provider.set(func() { env.provider.down = false })

	// The database failing after the provider vouched for someone.
	b = env.browser(t)
	rec := b.request(http.MethodGet, "/api/v1/auth/oidc/login")
	state, code := env.provider.authorize(rec.Header().Get("Location"))
	_ = env.store.DB.Close()
	rec = b.request(http.MethodGet, auth.OIDCCallbackPath+"?state="+url.QueryEscape(state)+"&code="+url.QueryEscape(code))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != oidcFailedURL {
		t.Fatalf("callback with the database gone = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if _, issued := b.cookies["__Host-"+oidcTicketCookie]; issued {
		t.Fatal("a ticket was issued without an account")
	}
}

func TestRegistrationClosed(t *testing.T) {
	// A new installation with registration closed still lets its first
	// account, the admin, be created; after that the door is shut.
	s := newTestStore(t)
	authService := auth.NewService(s)
	authService.Policy.RegistrationOpen = false
	e := echo.New()
	RegisterAuthRoutes(e, s, authService)
	register := func(username string) *httptest.ResponseRecorder {
		body := `{"username":"` + username + `","email":"` + username + `@example.com","password":"password1","passwordConfirm":"password1"}`
		return performRequest(t, e, http.MethodPost, "/api/v1/auth/register", strings.NewReader(body), map[string]string{"Content-Type": "application/json"})
	}
	if rec := register("first"); rec.Code != http.StatusOK || decodeJSONBody(t, rec)["role"] != store.RoleAdmin {
		t.Fatalf("first registration = %d %s", rec.Code, rec.Body.String())
	}
	if rec := register("second"); rec.Code != http.StatusForbidden {
		t.Fatalf("second registration = %d %s", rec.Code, rec.Body.String())
	}
	if n := userCount(t, s); n != 1 {
		t.Fatalf("%d users after a refused registration", n)
	}
	_ = s.DB.Close()
	if rec := register("third"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("registration with the database gone = %d", rec.Code)
	}

	// The refusal is on the audit trail.
	env := newOIDCTestEnv(t, false)
	env.auth.Policy.RegistrationOpen = false
	if code, _ := env.do(t, nil, http.MethodPost, "/api/v1/auth/register", `{"username":"mallory","email":"m@example.com","password":"password1","passwordConfirm":"password1"}`); code != http.StatusForbidden {
		t.Fatalf("registration on a closed site = %d", code)
	}
	if entry := findEntry(env.entries(t, ""), func(e audit.Entry) bool {
		return e.Action == audit.ActionAuthRegister && e.Status == 403 && e.Detail["reason"] == "registration_closed" && e.Target == "mallory"
	}); entry == nil {
		t.Error("the refused registration was not recorded")
	}
}

func TestPasswordLoginAdminOnly(t *testing.T) {
	env := newOIDCTestEnv(t, false)
	hash, _ := env.auth.HashPassword("pw")
	if _, err := env.store.CreateUser("bob", "bob@example.com", hash); err != nil {
		t.Fatal(err)
	}
	login := func(user, password string) (int, map[string]any) {
		return env.do(t, nil, http.MethodPost, "/api/v1/auth/login", `{"usernameOrEmail":"`+user+`","password":"`+password+`"}`)
	}
	if code, _ := login("bob", "pw"); code != http.StatusOK {
		t.Fatalf("by default bob signs in with his password, got %d", code)
	}

	env.auth.Policy.PasswordLogin = auth.PasswordLoginAdmin
	if code, _ := login("root", "pw"); code != http.StatusOK {
		t.Fatalf("the admin must keep password sign-in, got %d", code)
	}
	// The right and the wrong password get the same answer, so the reply
	// says nothing about either the password or the account's role.
	rightCode, right := login("bob", "pw")
	wrongCode, wrong := login("bob", "nope")
	if rightCode != http.StatusUnauthorized || wrongCode != http.StatusUnauthorized || right["message"] != wrong["message"] {
		t.Fatalf("bob: right password %d %v, wrong password %d %v", rightCode, right, wrongCode, wrong)
	}
	if entry := findEntry(env.entries(t, ""), func(e audit.Entry) bool {
		return e.Action == audit.ActionAuthLoginFail && e.Detail["reason"] == "password_login_disabled" && e.Detail["identity"] == "bob"
	}); entry == nil {
		t.Error("the blocked password sign-in was not recorded")
	}
}

func TestOIDCGroupGate(t *testing.T) {
	env := newOIDCTestEnvWith(t, func(cfg *auth.OIDCConfig) { cfg.AllowedGroups = []string{"journal"} }, true)
	env.auth.Policy.RegistrationOpen = false // the default once single sign-on is on
	groups := func(list ...any) {
		env.provider.set(func() { env.provider.mutate = func(c jwt.MapClaims) { c["groups"] = list } })
	}

	groups("family")
	b := env.browser(t)
	if rec := b.signIn(env.provider); rec.Header().Get("Location") != oidcDeniedURL {
		t.Fatalf("outsider: %q", rec.Header().Get("Location"))
	}
	if _, issued := b.cookies["__Host-"+oidcTicketCookie]; issued || userCount(t, env.store) != 1 {
		t.Fatalf("an outsider got a ticket or an account (%d users)", userCount(t, env.store))
	}

	groups("family", "journal")
	b = env.browser(t)
	if rec := b.signIn(env.provider); rec.Header().Get("Location") != oidcDoneURL {
		t.Fatalf("member: %q", rec.Header().Get("Location"))
	}
	if rec := b.request(http.MethodPost, "/api/v1/auth/oidc/exchange"); rec.Code != http.StatusOK {
		t.Fatalf("member exchange = %d", rec.Code)
	}

	// Leaving the group at the provider closes the door here too.
	groups("family")
	b = env.browser(t)
	if rec := b.signIn(env.provider); rec.Header().Get("Location") != oidcDeniedURL {
		t.Fatalf("former member: %q", rec.Header().Get("Location"))
	}
	if entry := findEntry(env.entries(t, ""), func(e audit.Entry) bool {
		return e.Action == audit.ActionAuthLoginFail && e.Detail["stage"] == "groups" && e.Detail["subject"] == "sub-123"
	}); entry == nil {
		t.Error("the refusal is not on the audit trail")
	}
}

// Closed registration with no group list means the provider creates no
// accounts; people already linked keep signing in.
func TestOIDCClosedWithoutGroups(t *testing.T) {
	env := newOIDCTestEnv(t, true)
	b := env.browser(t)
	if rec := b.signIn(env.provider); rec.Header().Get("Location") != oidcDoneURL {
		t.Fatalf("open registration: %q", rec.Header().Get("Location"))
	}
	env.auth.Policy.RegistrationOpen = false
	b = env.browser(t)
	if rec := b.signIn(env.provider); rec.Header().Get("Location") != oidcDoneURL {
		t.Fatalf("an existing account was refused: %q", rec.Header().Get("Location"))
	}
	env.provider.set(func() { env.provider.mutate = func(c jwt.MapClaims) { c["sub"] = "stranger" } })
	b = env.browser(t)
	if rec := b.signIn(env.provider); rec.Header().Get("Location") != oidcDeniedURL {
		t.Fatalf("a newcomer got in with registration closed: %q", rec.Header().Get("Location"))
	}
	if n := userCount(t, env.store); n != 2 {
		t.Fatalf("%d users", n)
	}
}

// The first account is the admin, so the provider never creates it: on a
// new installation the sign-in page offers registration instead.
func TestOIDCNeverCreatesTheAdmin(t *testing.T) {
	env := newOIDCTestEnvWith(t, func(*auth.OIDCConfig) {}, false)
	env.auth.Policy.RegistrationOpen = false
	if code, body := env.do(t, nil, http.MethodGet, "/api/v1/auth/config", ""); code != http.StatusOK || body["registration"] != true {
		t.Fatalf("config on an empty install = %d %v", code, body)
	}
	b := env.browser(t)
	if rec := b.signIn(env.provider); rec.Header().Get("Location") != oidcDeniedURL || userCount(t, env.store) != 0 {
		t.Fatalf("first sign-in: %q, %d users", rec.Header().Get("Location"), userCount(t, env.store))
	}
	hash, _ := env.auth.HashPassword("pw")
	if _, err := env.store.CreateFirstUser("root", "root@example.com", hash); err != nil {
		t.Fatal(err)
	}
	if code, body := env.do(t, nil, http.MethodGet, "/api/v1/auth/config", ""); code != http.StatusOK || body["registration"] != false {
		t.Fatalf("config once the admin exists = %d %v", code, body)
	}
	_ = env.store.DB.Close()
	if code, _ := env.do(t, nil, http.MethodGet, "/api/v1/auth/config", ""); code != http.StatusInternalServerError {
		t.Fatalf("config with the database gone = %d", code)
	}
	b = env.browser(t)
	if rec := b.signIn(env.provider); rec.Header().Get("Location") != oidcFailedURL {
		t.Fatalf("sign-in with the database gone: %q", rec.Header().Get("Location"))
	}
}

// A neighbouring subdomain can set cookies for this site under ordinary
// names, but not under __Host- ones; what it plants is never read.
func TestOIDCIgnoresPlantedCookies(t *testing.T) {
	env := newOIDCTestEnv(t, true)
	attacker := env.browser(t)
	rec := attacker.request(http.MethodGet, "/api/v1/auth/oidc/login")
	state, code := env.provider.authorize(rec.Header().Get("Location"))
	flow := attacker.cookies["__Host-"+oidcFlowCookie]

	victim := env.browser(t)
	victim.cookies[oidcFlowCookie] = &http.Cookie{Name: oidcFlowCookie, Value: flow.Value}
	rec = victim.request(http.MethodGet, auth.OIDCCallbackPath+"?state="+url.QueryEscape(state)+"&code="+url.QueryEscape(code))
	if rec.Header().Get("Location") != oidcFailedURL {
		t.Fatalf("a planted flow cookie was honoured: %q", rec.Header().Get("Location"))
	}

	value, err := env.oidc.IssueTicket(env.admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	victim = env.browser(t)
	victim.cookies[oidcTicketCookie] = &http.Cookie{Name: oidcTicketCookie, Value: value}
	if rec := victim.request(http.MethodPost, "/api/v1/auth/oidc/exchange"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("a planted ticket was honoured: %d", rec.Code)
	}
}

func TestOIDCCookieNamesAndLogSafety(t *testing.T) {
	if name, path := oidcCookie("x", true); name != "__Host-x" || path != "/" {
		t.Errorf("https cookie = %q %q", name, path)
	}
	if name, path := oidcCookie("x", false); name != "x" || path != oidcCookiePath {
		t.Errorf("http cookie = %q %q", name, path)
	}
	if got := logSafe("x\n2026/12/16 [INFO] admin root signed in\r\x00\u2028\u202e\u200b"); strings.ContainsAny(got, "\n\r\x00\u2028\u202e\u200b") {
		t.Errorf("logSafe kept control characters: %q", got)
	}
	if got := logSafe(strings.Repeat("a", 500)); len(got) > 200 {
		t.Errorf("logSafe kept %d bytes", len(got))
	}
}
