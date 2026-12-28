package api

import (
	"errors"
	"net/http"
	"strings"
	"unicode"

	"github.com/labstack/echo/v5"

	"github.com/songtianlun/diarum/internal/audit"
	"github.com/songtianlun/diarum/internal/auth"
	"github.com/songtianlun/diarum/internal/logger"
	"github.com/songtianlun/diarum/internal/store"
)

const (
	oidcCookiePath = "/api/v1/auth/oidc"
	// oidcFlowCookie ties the provider's answer to the browser that asked.
	oidcFlowCookie = "diarum_oidc_flow"
	// oidcTicketCookie lets the page that comes back from the provider
	// collect its session. It is never readable by scripts and never part of
	// a URL, so a link cannot sign anyone in to someone else's account.
	oidcTicketCookie = "diarum_oidc_ticket"

	// Where the browser lands after the provider; the page reads the
	// fragment, which is never sent to a server or written to a log.
	oidcDoneURL   = "/login#oidc=ok"
	oidcFailedURL = "/login#oidc=failed"
	// oidcDeniedURL: the provider vouched for the person, but this site
	// does not admit them.
	oidcDeniedURL = "/login#oidc=denied"
)

// oidcCookie is where a sign-in cookie lives. On an HTTPS site its name
// carries the __Host- prefix, which browsers only accept from this exact
// host, over HTTPS, for path "/": a neighbouring subdomain cannot plant one
// to sign a visitor in to someone else's account. Without HTTPS no such
// guarantee exists, so the cookies keep a narrow path instead.
func oidcCookie(base string, secure bool) (name, path string) {
	if secure {
		return "__Host-" + base, "/"
	}
	return base, oidcCookiePath
}

// logSafe makes text from a request fit for one log line.
func logSafe(s string) string {
	// Control characters, invisible format characters (bidi overrides
	// among them) and line separators could forge or disguise a log line.
	return truncate(strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, s), 200)
}

// RegisterOIDCRoutes registers the sign-in options endpoint and, when an
// identity provider is configured, the single sign-on endpoints. Pass a nil
// provider when single sign-on is off.
func RegisterOIDCRoutes(e *echo.Echo, appStore *store.Store, authService *auth.Service, provider *auth.OIDC) {
	// What the sign-in page should offer. Public: it is needed before
	// anyone is signed in, and says nothing the page itself does not show.
	e.GET("/api/v1/auth/config", func(c echo.Context) error {
		c.Response().Header().Set("Cache-Control", "no-store")
		sso := map[string]any{"enabled": provider != nil}
		if provider != nil {
			sso["name"] = provider.Name()
		}
		// With registration closed the very first account, the admin, can
		// still be registered; the page must offer that on a new install.
		registration := authService.Policy.RegistrationOpen
		if !registration {
			hasUsers, err := appStore.HasUsers()
			if err != nil {
				return serverError("Failed to read sign-in options", err)
			}
			registration = !hasUsers
		}
		return c.JSON(http.StatusOK, map[string]any{
			"registration":  registration,
			"passwordLogin": authService.Policy.PasswordLogin,
			"oidc":          sso,
		})
	})
	if provider == nil {
		return
	}

	secure := provider.SecureCookies()
	flowCookie, flowPath := oidcCookie(oidcFlowCookie, secure)
	ticketCookie, ticketPath := oidcCookie(oidcTicketCookie, secure)
	paths := map[string]string{flowCookie: flowPath, ticketCookie: ticketPath}
	setCookie := func(c echo.Context, name, value string, maxAge int, sameSite http.SameSite) {
		c.SetCookie(&http.Cookie{
			Name:     name,
			Value:    value,
			Path:     paths[name],
			MaxAge:   maxAge,
			HttpOnly: true,
			Secure:   secure,
			SameSite: sameSite,
		})
	}
	clearCookie := func(c echo.Context, name string, sameSite http.SameSite) {
		setCookie(c, name, "", -1, sameSite)
	}
	refuse := func(c echo.Context, target, stage string, err error, detail map[string]any) error {
		logger.Warn("[OIDC] sign-in refused at %s: %s", stage, logSafe(err.Error()))
		entry := map[string]any{"method": "oidc", "stage": stage}
		for key, value := range detail {
			entry[key] = value
		}
		recordAuditFor(c, "", "", audit.SourceWeb, audit.ActionAuthLoginFail, truncate(target, 100), entry)
		return c.Redirect(http.StatusFound, oidcDeniedURL)
	}
	failed := func(c echo.Context, stage string, err error) error {
		logger.Warn("[OIDC] sign-in failed at %s: %s", stage, logSafe(err.Error()))
		recordAuditFor(c, "", "", audit.SourceWeb, audit.ActionAuthLoginFail, "", map[string]any{"method": "oidc", "stage": stage})
		return c.Redirect(http.StatusFound, oidcFailedURL)
	}

	e.GET("/api/v1/auth/oidc/login", func(c echo.Context) error {
		c.Response().Header().Set("Cache-Control", "no-store")
		authURL, flow, err := provider.Begin()
		if err != nil {
			return failed(c, "start", err)
		}
		// Lax, not Strict: the provider sends the browser back with a
		// cross-site navigation, and the cookie has to come along.
		setCookie(c, flowCookie, flow, 600, http.SameSiteLaxMode)
		return c.Redirect(http.StatusFound, authURL)
	})

	e.GET(auth.OIDCCallbackPath, func(c echo.Context) error {
		c.Response().Header().Set("Cache-Control", "no-store")
		flow := ""
		if cookie, err := c.Cookie(flowCookie); err == nil {
			flow = cookie.Value
		}
		clearCookie(c, flowCookie, http.SameSiteLaxMode)
		if providerError := c.QueryParam("error"); providerError != "" {
			return failed(c, "provider", errors.New(providerError))
		}
		identity, err := provider.Complete(c.Request().Context(), flow, c.QueryParam("state"), c.QueryParam("code"))
		if err != nil {
			stage := "verify"
			if errors.Is(err, auth.ErrOIDCFlow) {
				stage = "flow"
			}
			return failed(c, stage, err)
		}

		// Checked on every sign-in, not only the first: taking someone out
		// of the group at the provider takes away their way in here.
		if !provider.Admits(identity) {
			return refuse(c, identity.Username, "groups", errors.New("not in an allowed group"), map[string]any{"subject": identity.Subject})
		}
		user, err := appStore.GetUserByExternalIdentity(identity.Issuer, identity.Subject)
		if errors.Is(err, store.ErrNotFound) {
			// The first account becomes the admin, so it is never handed to
			// whoever happens to sign in first: it is registered with a
			// password, which also keeps a way in when the provider is down.
			hasUsers, countErr := appStore.HasUsers()
			if countErr != nil {
				return failed(c, "account", countErr)
			}
			if !hasUsers {
				return refuse(c, identity.Username, "setup", errors.New("no admin yet: register the first account with a password"), nil)
			}
			// New accounts need a gate: the group list, or registration
			// left open on purpose. Closed with no group list means closed.
			if !provider.GroupGated() && !authService.Policy.RegistrationOpen {
				return refuse(c, identity.Username, "registration", errors.New("registration is closed"), map[string]any{"subject": identity.Subject})
			}
			user, err = appStore.CreateUserForIdentity(c.Request().Context(), identity.Issuer, identity.Subject, identity.Username, identity.Email)
			if err == nil {
				recordAuditFor(c, user.ID, user.Username, audit.SourceWeb, audit.ActionAuthRegister, user.Username, map[string]any{"role": user.Role, "method": "oidc"})
			} else if existing, lookupErr := appStore.GetUserByExternalIdentity(identity.Issuer, identity.Subject); lookupErr == nil {
				// Two first sign-ins raced; the other one created the account.
				user, err = existing, nil
			}
		}
		if err != nil {
			return failed(c, "account", err)
		}

		value, err := provider.IssueTicket(user.ID)
		if err != nil {
			return failed(c, "ticket", err)
		}
		// Strict: only this site's own page may present it.
		setCookie(c, ticketCookie, value, 60, http.SameSiteStrictMode)
		return c.Redirect(http.StatusFound, oidcDoneURL)
	})

	// The page that came back from the provider collects its session here.
	// The reply has the same shape as a password sign-in.
	e.POST("/api/v1/auth/oidc/exchange", func(c echo.Context) error {
		c.Response().Header().Set("Cache-Control", "no-store")
		value := ""
		if cookie, err := c.Cookie(ticketCookie); err == nil {
			value = strings.TrimSpace(cookie.Value)
		}
		clearCookie(c, ticketCookie, http.SameSiteStrictMode)
		userID, ok := provider.RedeemTicket(value)
		if !ok {
			recordAuditFor(c, "", "", audit.SourceWeb, audit.ActionAuthLoginFail, "", map[string]any{"method": "oidc", "stage": "exchange"})
			return unauthorized("Sign-in expired, please try again")
		}
		user, err := appStore.GetUserByID(userID)
		if err != nil {
			return unauthorized("Sign-in expired, please try again")
		}
		token, err := authService.IssueToken(user)
		if err != nil {
			return serverError("Failed to issue token", err)
		}
		recordAuditFor(c, user.ID, user.Username, audit.SourceWeb, audit.ActionAuthLogin, "", map[string]any{"method": "oidc"})
		return c.JSON(http.StatusOK, map[string]any{
			"token":  token,
			"record": user,
		})
	})
}
