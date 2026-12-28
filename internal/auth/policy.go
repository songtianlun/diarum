package auth

import (
	"fmt"
	"strings"
)

// Who may sign in with a password.
const (
	// PasswordLoginAll lets every account with a password use it.
	PasswordLoginAll = "all"
	// PasswordLoginAdmin keeps passwords for admins only, as the way back in
	// when the identity provider is down.
	PasswordLoginAdmin = "admin"
)

// Policy is who may create an account and who may sign in with a password.
type Policy struct {
	// RegistrationOpen lets anyone who can reach the site create an account.
	// When false, only the very first account can be registered with a
	// password, and single sign-on creates accounts only for members of the
	// provider's allowed groups (none, if no groups are configured).
	RegistrationOpen bool
	PasswordLogin    string
}

// DefaultPolicy is the behaviour without any configuration.
func DefaultPolicy() Policy {
	return Policy{RegistrationOpen: true, PasswordLogin: PasswordLoginAll}
}

// PolicyFromEnv reads DIARUM_REGISTRATION (open or closed) and
// DIARUM_PASSWORD_LOGIN (all or admin). Registration defaults to closed
// once single sign-on is configured, because accounts then come from the
// identity provider. Unknown values are errors rather than defaults: a typo
// must not leave registration open.
func PolicyFromEnv(getenv func(string) string, ssoEnabled bool) (Policy, error) {
	policy := DefaultPolicy()
	switch value := strings.ToLower(strings.TrimSpace(getenv("DIARUM_REGISTRATION"))); value {
	case "":
		policy.RegistrationOpen = !ssoEnabled
	case "open":
		policy.RegistrationOpen = true
	case "closed":
		policy.RegistrationOpen = false
	default:
		return Policy{}, fmt.Errorf("DIARUM_REGISTRATION must be open or closed, got %q", value)
	}
	switch value := strings.ToLower(strings.TrimSpace(getenv("DIARUM_PASSWORD_LOGIN"))); value {
	case "", PasswordLoginAll:
	case PasswordLoginAdmin:
		policy.PasswordLogin = PasswordLoginAdmin
	default:
		return Policy{}, fmt.Errorf("DIARUM_PASSWORD_LOGIN must be all or admin, got %q", value)
	}
	return policy, nil
}
