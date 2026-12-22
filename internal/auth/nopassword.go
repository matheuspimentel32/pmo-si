package auth

import "context"

// NoPasswordProvider recusa todo login por e-mail e senha. Usado no modo oidc, em que só o root
// tem senha local, por rota própria (BreakGlassLogin).
type NoPasswordProvider struct{ A *Authenticator }

// Authenticate gasta o mesmo tempo de uma conferência real e devolve a recusa genérica.
func (p NoPasswordProvider) Authenticate(ctx context.Context, c Credentials) (Identity, error) {
	burnTime(c.Password)
	return Identity{}, p.A.fail(ctx, nil, loginAttempt, "password_disabled")
}
