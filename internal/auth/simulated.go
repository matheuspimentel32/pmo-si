package auth

import "context"

// SimulatedProvider valida e-mail e senha de usuários sintéticos.
// Só sobe com PMO_ENV=test (conferido em config.ValidateServer).
type SimulatedProvider struct {
	A *Authenticator
}

// Authenticate nunca aceita a conta break glass: ela tem rota própria.
func (p SimulatedProvider) Authenticate(ctx context.Context, c Credentials) (Identity, error) {
	email, ok := NormalizeEmail(c.Email)
	if !ok || !validPassword(c.Password) {
		burnTime(c.Password)
		return Identity{}, p.A.fail(ctx, nil, loginAttempt, "invalid_input")
	}
	u, found, err := p.A.Users.ByEmail(ctx, email)
	if err != nil {
		return Identity{}, err
	}
	if found && u.BreakGlass {
		found = false
	}
	if err := p.A.verify(ctx, u, found, c.Password, loginAttempt); err != nil {
		return Identity{}, err
	}
	groups, err := p.A.Users.GroupNames(ctx, u.ID)
	if err != nil {
		return Identity{}, err
	}
	return Identity{Subject: u.Subject, DisplayName: u.DisplayName, Email: u.Email, Groups: groups}, nil
}
