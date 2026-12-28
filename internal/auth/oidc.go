package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/oauth2"
)

const (
	// OIDCCallbackPath is where the identity provider sends the browser back.
	OIDCCallbackPath = "/api/v1/auth/oidc/callback"

	// flowLifetime is how long someone has to finish signing in at the
	// provider; ticketLifetime how long the page then has to collect its
	// session.
	flowLifetime   = 10 * time.Minute
	ticketLifetime = time.Minute

	flowAudience = "diarum-oidc-flow"
	// maxTickets bounds the sign-ins waiting to be collected, so the table
	// cannot be grown without limit; maxTicketsPerUser stops one account
	// from filling it and locking everyone else out.
	maxTickets        = 4096
	maxTicketsPerUser = 4

	oidcHTTPTimeout = 10 * time.Second
)

// ErrOIDCFlow means the browser's sign-in attempt could not be matched to
// the response from the provider: the attempt expired, was started in
// another browser, or was tampered with.
var ErrOIDCFlow = errors.New("sign-in attempt is missing, expired or does not match")

// OIDCConfig describes the OpenID Connect provider users may sign in with.
type OIDCConfig struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	// RedirectURL is the public URL of OIDCCallbackPath, exactly as
	// registered with the provider. It is configured, never derived from the
	// request, so a forged Host header cannot redirect a sign-in.
	RedirectURL string
	Scopes      []string
	// Name labels the sign-in button.
	Name string
	// AllowedGroups, when set, admits only people the provider lists in at
	// least one of these groups, on every sign-in. GroupsClaim names the
	// ID token claim that carries the list.
	AllowedGroups []string
	GroupsClaim   string
}

// oidcEnvKeys are every setting single sign-on reads. Any of them being
// present, even empty, means the operator meant to configure it.
var oidcEnvKeys = []string{
	"DIARUM_OIDC_ISSUER", "DIARUM_OIDC_CLIENT_ID", "DIARUM_OIDC_CLIENT_SECRET",
	"DIARUM_OIDC_CLIENT_SECRET_FILE", "DIARUM_OIDC_REDIRECT_URL", "DIARUM_OIDC_SCOPES",
	"DIARUM_OIDC_NAME", "DIARUM_OIDC_ALLOWED_GROUPS", "DIARUM_OIDC_GROUPS_CLAIM",
}

// OIDCConfigFromEnv reads the DIARUM_OIDC_* settings. It returns nil only
// when none is present at all. A partial, empty or invalid configuration is
// an error, so a typo or a missing .env stops the server instead of quietly
// leaving single sign-on off (and, with it, registration open).
func OIDCConfigFromEnv(lookup func(string) (string, bool), readFile func(string) ([]byte, error)) (*OIDCConfig, error) {
	present := false
	for _, key := range oidcEnvKeys {
		if _, ok := lookup(key); ok {
			present = true
		}
	}
	if !present {
		return nil, nil
	}
	get := func(key string) string {
		value, _ := lookup(key)
		return strings.TrimSpace(value)
	}
	cfg := OIDCConfig{
		Issuer:       get("DIARUM_OIDC_ISSUER"),
		ClientID:     get("DIARUM_OIDC_CLIENT_ID"),
		ClientSecret: get("DIARUM_OIDC_CLIENT_SECRET"),
		RedirectURL:  get("DIARUM_OIDC_REDIRECT_URL"),
		Scopes:       strings.Fields(strings.ReplaceAll(get("DIARUM_OIDC_SCOPES"), ",", " ")),
		Name:         get("DIARUM_OIDC_NAME"),
		GroupsClaim:  get("DIARUM_OIDC_GROUPS_CLAIM"),
	}
	// Commas only: group names may contain spaces, and splitting "Family
	// Members" in two would admit anyone in either.
	if raw, ok := lookup("DIARUM_OIDC_ALLOWED_GROUPS"); ok {
		for _, group := range strings.Split(raw, ",") {
			if group = strings.TrimSpace(group); group != "" {
				cfg.AllowedGroups = append(cfg.AllowedGroups, group)
			}
		}
		// Present but naming no group would quietly mean "no limit".
		if len(cfg.AllowedGroups) == 0 {
			return nil, errors.New("DIARUM_OIDC_ALLOWED_GROUPS is set but names no group; remove it for no group limit")
		}
	}
	if _, ok := lookup("DIARUM_OIDC_GROUPS_CLAIM"); ok && cfg.GroupsClaim == "" {
		return nil, errors.New("DIARUM_OIDC_GROUPS_CLAIM is set but empty")
	}
	secretFile := get("DIARUM_OIDC_CLIENT_SECRET_FILE")
	if secretFile != "" {
		if cfg.ClientSecret != "" {
			return nil, errors.New("set only one of DIARUM_OIDC_CLIENT_SECRET and DIARUM_OIDC_CLIENT_SECRET_FILE")
		}
		raw, err := readFile(secretFile)
		if err != nil {
			return nil, fmt.Errorf("DIARUM_OIDC_CLIENT_SECRET_FILE: %w", err)
		}
		if cfg.ClientSecret = strings.TrimSpace(string(raw)); cfg.ClientSecret == "" {
			return nil, errors.New("DIARUM_OIDC_CLIENT_SECRET_FILE is empty")
		}
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// validate checks the configuration and fills in defaults.
func (cfg *OIDCConfig) validate() error {
	if cfg.Issuer == "" || cfg.ClientID == "" || cfg.RedirectURL == "" {
		return errors.New("single sign-on needs DIARUM_OIDC_ISSUER, DIARUM_OIDC_CLIENT_ID and DIARUM_OIDC_REDIRECT_URL")
	}
	if err := CheckIssuer(cfg.Issuer); err != nil {
		return err
	}
	redirect, err := url.Parse(cfg.RedirectURL)
	if err != nil || !isHTTPURL(redirect) || redirect.Path != OIDCCallbackPath || redirect.RawQuery != "" || redirect.Fragment != "" {
		return fmt.Errorf("DIARUM_OIDC_REDIRECT_URL must be this site's public URL followed by %s, got %q", OIDCCallbackPath, cfg.RedirectURL)
	}
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{oidc.ScopeOpenID, "profile", "email"}
	}
	hasOpenID := false
	for _, scope := range cfg.Scopes {
		hasOpenID = hasOpenID || scope == oidc.ScopeOpenID
	}
	if !hasOpenID {
		return errors.New("DIARUM_OIDC_SCOPES must include openid")
	}
	if cfg.Name == "" {
		cfg.Name = "SSO"
	}
	if cfg.GroupsClaim == "" {
		cfg.GroupsClaim = "groups"
	}
	for _, group := range cfg.AllowedGroups {
		// "/", "a//b" or "a/" can never be a provider's group path: a typo
		// that would lock everyone out, or match something unintended.
		if group == "/" || strings.Contains(group, "//") || (len(group) > 1 && strings.HasSuffix(group, "/")) {
			return fmt.Errorf("DIARUM_OIDC_ALLOWED_GROUPS has an impossible group %q", group)
		}
	}
	return nil
}

// CheckIssuer reports whether raw can be used as the provider's issuer. The
// server and the command line use the same rules, so a link the command
// line writes is one the server can match.
func CheckIssuer(raw string) error {
	issuer, err := url.Parse(raw)
	if err != nil || !isHTTPURL(issuer) || issuer.RawQuery != "" || issuer.Fragment != "" || issuer.ForceQuery {
		return fmt.Errorf("DIARUM_OIDC_ISSUER must be an http(s) URL, got %q", raw)
	}
	// The client secret and the provider's signing keys travel to the
	// issuer; over plain HTTP anyone on the path could read or replace them.
	if issuer.Scheme != "https" && !isLoopback(issuer.Hostname()) {
		return fmt.Errorf("DIARUM_OIDC_ISSUER must use https (plain http is only accepted on localhost), got %q", raw)
	}
	// The provider's own issuer must match this string exactly, and
	// providers publish it in lower case; catch a mismatch at startup
	// rather than at every sign-in.
	if !strings.HasPrefix(raw, issuer.Scheme+"://") || issuer.Host != strings.ToLower(issuer.Host) {
		return fmt.Errorf("DIARUM_OIDC_ISSUER must be written in lower case, exactly as the provider publishes it, got %q", raw)
	}
	return nil
}

func isHTTPURL(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Identity is who the provider says signed in.
type Identity struct {
	// Issuer and Subject together identify the person; nothing else here
	// may be used to decide which account they get.
	Issuer  string
	Subject string
	// Username is the provider's suggestion for a new account's username.
	Username string
	// Email is set only when the provider vouches for it.
	Email string
	// Groups the provider lists the person in, from the configured claim.
	Groups []string
}

type flowClaims struct {
	State    string `json:"st"`
	Nonce    string `json:"no"`
	Verifier string `json:"pv"`
	jwt.RegisteredClaims
}

type ticket struct {
	userID  string
	expires time.Time
	issued  int64
}

// OIDC signs users in through an OpenID Connect provider using the
// authorization code flow with PKCE.
type OIDC struct {
	cfg     OIDCConfig
	oauth   oauth2.Config
	client  *http.Client
	flowKey []byte
	now     func() time.Time

	providerMu sync.Mutex
	provider   *oidc.Provider

	ticketMu  sync.Mutex
	tickets   map[string]ticket
	ticketSeq int64
}

// NewOIDC prepares single sign-on. The provider is not contacted until the
// first sign-in, so the server starts (and password sign-in keeps working)
// while the provider is down.
func NewOIDC(cfg OIDCConfig, authSecret []byte) (*OIDC, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if len(authSecret) == 0 {
		return nil, errors.New("single sign-on needs the server's auth secret")
	}
	// The key that signs sign-in attempts is derived from, not equal to, the
	// one that signs sessions, so neither can stand in for the other.
	mac := hmac.New(sha256.New, authSecret)
	mac.Write([]byte("diarum oidc flow v1"))
	return &OIDC{
		cfg: cfg,
		oauth: oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			RedirectURL:  cfg.RedirectURL,
			Scopes:       cfg.Scopes,
		},
		client:  &http.Client{Timeout: oidcHTTPTimeout},
		flowKey: mac.Sum(nil),
		now:     time.Now,
		tickets: map[string]ticket{},
	}, nil
}

// Name labels the sign-in button.
func (o *OIDC) Name() string { return o.cfg.Name }

// SecureCookies reports whether the site is served over HTTPS, in which
// case its sign-in cookies must never travel over plain HTTP. The scheme is
// read the way browsers read it: case does not matter.
func (o *OIDC) SecureCookies() bool {
	redirect, err := url.Parse(o.cfg.RedirectURL)
	return err == nil && redirect.Scheme == "https"
}

// GroupGated reports whether sign-in is limited to members of AllowedGroups.
func (o *OIDC) GroupGated() bool { return len(o.cfg.AllowedGroups) > 0 }

// Admits reports whether identity may use this site. Without AllowedGroups
// everyone the provider vouches for is admitted.
//
// An allowed group written as a path ("/journal", "/family/journal") only
// matches that exact path, and needs a provider that sends full paths. A
// plain name ("journal") matches a plain name, or the top-level path
// "/journal". Beware: a provider sending plain names sends the same
// "journal" for every group of that name anywhere in its tree.
func (o *OIDC) Admits(identity *Identity) bool {
	if !o.GroupGated() {
		return true
	}
	for _, have := range identity.Groups {
		for _, want := range o.cfg.AllowedGroups {
			if have == want || (!strings.HasPrefix(want, "/") && have == "/"+want) {
				return true
			}
		}
	}
	return false
}

// kubernetesServiceVar matches the variables Kubernetes injects for a
// Service named, say, diarum-oidc-proxy; they are not settings. Kubernetes
// always injects NAME_SERVICE_HOST and NAME_SERVICE_PORT together, so a
// variable is only excused when both are present: a lone typo such as
// DIARUM_OIDC_ALLOWED_GROUPS_PORT is still refused.
var kubernetesServiceVar = regexp.MustCompile(`^(.+?)_(SERVICE_HOST|SERVICE_PORT(_[A-Z0-9_]+)?|PORT(_[0-9]+_(TCP|UDP|SCTP)(_PROTO|_PORT|_ADDR)?)?)$`)

// UnknownOIDCSettings returns DIARUM_OIDC_* variables in environ that
// single sign-on does not read: almost always a typo, and a mistyped
// DIARUM_OIDC_ALLOWED_GROUPS would otherwise mean "no group limit".
func UnknownOIDCSettings(environ []string) []string {
	known := map[string]bool{}
	for _, key := range oidcEnvKeys {
		known[key] = true
	}
	present := map[string]bool{}
	for _, entry := range environ {
		key, _, _ := strings.Cut(entry, "=")
		present[key] = true
	}
	injected := func(key string) bool {
		match := kubernetesServiceVar.FindStringSubmatch(key)
		return match != nil && present[match[1]+"_SERVICE_HOST"] && present[match[1]+"_SERVICE_PORT"]
	}
	var unknown []string
	for _, entry := range environ {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(strings.ToUpper(key), "DIARUM_OIDC") && !known[key] && !injected(key) {
			unknown = append(unknown, key)
		}
	}
	return unknown
}

// discover fetches the provider's endpoints and keys once. A failure is not
// remembered, so the next sign-in tries again. The lock is not held during
// the fetch: a provider that hangs must not queue every sign-in behind it.
func (o *OIDC) discover() (*oidc.Provider, error) {
	o.providerMu.Lock()
	known := o.provider
	o.providerMu.Unlock()
	if known != nil {
		return known, nil
	}
	// The provider keeps this context for refreshing its signing keys later,
	// so it must outlive the request; the client's timeout bounds each call.
	provider, err := oidc.NewProvider(oidc.ClientContext(context.Background(), o.client), o.cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("identity provider unavailable: %w", err)
	}
	o.providerMu.Lock()
	defer o.providerMu.Unlock()
	if o.provider == nil {
		o.provider = provider
	}
	return o.provider, nil
}

// Begin starts a sign-in. It returns the provider URL to send the browser
// to and the value of the cookie that ties the provider's answer to this
// browser.
func (o *OIDC) Begin() (authURL, flowCookie string, err error) {
	provider, err := o.discover()
	if err != nil {
		return "", "", err
	}
	state, err := randomToken()
	if err != nil {
		return "", "", err
	}
	nonce, err := randomToken()
	if err != nil {
		return "", "", err
	}
	verifier := oauth2.GenerateVerifier()
	now := o.now()
	flowCookie, err = jwt.NewWithClaims(jwt.SigningMethodHS256, flowClaims{
		State:    state,
		Nonce:    nonce,
		Verifier: verifier,
		RegisteredClaims: jwt.RegisteredClaims{
			Audience:  jwt.ClaimStrings{flowAudience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(flowLifetime)),
		},
	}).SignedString(o.flowKey)
	if err != nil {
		return "", "", err
	}
	config := o.oauth
	config.Endpoint = provider.Endpoint()
	return config.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), flowCookie, nil
}

// Complete finishes a sign-in: it checks the provider's answer belongs to
// the attempt recorded in flowCookie, trades the code for an ID token and
// verifies it. Errors wrapping ErrOIDCFlow are the browser's doing; others
// come from the provider.
func (o *OIDC) Complete(ctx context.Context, flowCookie, state, code string) (*Identity, error) {
	if flowCookie == "" || state == "" || code == "" {
		return nil, ErrOIDCFlow
	}
	claims := &flowClaims{}
	parsed, err := jwt.ParseWithClaims(flowCookie, claims, func(*jwt.Token) (any, error) {
		return o.flowKey, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithAudience(flowAudience), jwt.WithExpirationRequired(), jwt.WithTimeFunc(o.now))
	if err != nil || !parsed.Valid || claims.State == "" || claims.Nonce == "" || claims.Verifier == "" {
		return nil, ErrOIDCFlow
	}
	if subtle.ConstantTimeCompare([]byte(claims.State), []byte(state)) != 1 {
		return nil, ErrOIDCFlow
	}

	provider, err := o.discover()
	if err != nil {
		return nil, err
	}
	config := o.oauth
	config.Endpoint = provider.Endpoint()
	token, err := config.Exchange(oidc.ClientContext(ctx, o.client), code, oauth2.VerifierOption(claims.Verifier))
	if err != nil {
		return nil, fmt.Errorf("code exchange failed: %w", err)
	}
	rawIDToken, _ := token.Extra("id_token").(string)
	if rawIDToken == "" {
		return nil, errors.New("identity provider returned no id_token")
	}
	idToken, err := provider.Verifier(&oidc.Config{ClientID: o.cfg.ClientID, Now: o.now}).Verify(ctx, rawIDToken)
	if err != nil {
		return nil, fmt.Errorf("id_token rejected: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(claims.Nonce)) != 1 {
		return nil, fmt.Errorf("%w: nonce", ErrOIDCFlow)
	}
	if idToken.Subject == "" || idToken.Issuer == "" {
		return nil, errors.New("id_token has no subject")
	}
	// Read loosely: only the subject is required, and a profile claim of an
	// unexpected type is ignored rather than locking the person out.
	var profile map[string]any
	if err := idToken.Claims(&profile); err != nil {
		return nil, fmt.Errorf("id_token claims unreadable: %w", err)
	}
	text := func(key string) string {
		value, _ := profile[key].(string)
		return strings.TrimSpace(value)
	}
	identity := &Identity{Issuer: idToken.Issuer, Subject: idToken.Subject, Groups: stringList(claimAt(profile, o.cfg.GroupsClaim))}
	// Most providers send a boolean; a few send the string "true".
	if verified := profile["email_verified"]; verified == true || verified == "true" {
		identity.Email = text("email")
	}
	for _, candidate := range []string{text("preferred_username"), text("email"), text("name")} {
		if candidate != "" {
			identity.Username = candidate
			break
		}
	}
	return identity, nil
}

// claimAt finds a claim by its exact name or, when no claim has that name,
// by a dotted path through nested objects. Keycloak's client-role mapper
// turns "resource_access.diarum.roles" into nested objects; Auth0-style
// namespaced claims ("https://example.com/roles") keep their dots, which is
// why the exact name is tried first.
func claimAt(profile map[string]any, name string) any {
	if value, ok := profile[name]; ok {
		return value
	}
	var current any = profile
	for _, part := range strings.Split(name, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = object[part]
	}
	return current
}

// stringList reads a claim that should be a list of strings; a single
// string counts as a list of one and anything else, objects included, as
// empty. Reading an object's keys would let a differently shaped claim (a
// client named "diarum.roles.journal" nests an object exactly where the
// roles list should be) pass for membership.
func stringList(value any) []string {
	switch v := value.(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// IssueTicket records that userID has just signed in and returns a
// single-use value the browser trades for a session within ticketLifetime.
func (o *OIDC) IssueTicket(userID string) (string, error) {
	value, err := randomToken()
	if err != nil {
		return "", err
	}
	now := o.now()
	o.ticketMu.Lock()
	defer o.ticketMu.Unlock()
	oldestKey, oldest, held := "", ticket{}, 0
	for key, t := range o.tickets {
		if !now.Before(t.expires) {
			delete(o.tickets, key)
			continue
		}
		if t.userID == userID {
			held++
			if oldestKey == "" || t.issued < oldest.issued {
				oldestKey, oldest = key, t
			}
		}
	}
	// Someone signing in again and again only ever displaces their own
	// uncollected sign-ins, never anyone else's.
	if held >= maxTicketsPerUser {
		delete(o.tickets, oldestKey)
	}
	if len(o.tickets) >= maxTickets {
		return "", errors.New("too many sign-ins in progress, try again in a minute")
	}
	o.ticketSeq++
	o.tickets[value] = ticket{userID: userID, expires: now.Add(ticketLifetime), issued: o.ticketSeq}
	return value, nil
}

// RedeemTicket returns the user a ticket was issued for. A ticket works
// once, and only until it expires.
func (o *OIDC) RedeemTicket(value string) (userID string, ok bool) {
	o.ticketMu.Lock()
	defer o.ticketMu.Unlock()
	t, found := o.tickets[value]
	if !found {
		return "", false
	}
	delete(o.tickets, value)
	if !o.now().Before(t.expires) {
		return "", false
	}
	return t.userID, true
}

func randomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
