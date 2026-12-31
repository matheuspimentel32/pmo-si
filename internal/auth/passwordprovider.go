package auth

import (
	"context"

	"pmo-si/internal/audit"
)

// PasswordProvider valida e-mail e senha. Quem pode ter senha é decidido em refusal: sempre os usuários
// locais (F9) e, só no modo simulado, os usuários sem MFA dos testes.
type PasswordProvider struct {
	A *Authenticator
}

// Authenticate nunca aceita a conta break glass: ela tem rota própria.
// Para o usuário local, a senha certa ainda não é o login: falta o código (VerifyCode).
func (p PasswordProvider) Authenticate(ctx context.Context, c Credentials) (Identity, error) {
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
	if err := p.A.checkPassword(ctx, u, found, c.Password, loginAttempt); err != nil {
		return Identity{}, err
	}
	if u.Local {
		err = p.A.Audit.Record(ctx, audit.Event{ActorID: audit.ID(u.ID), Type: audit.PasswordStep, Result: audit.Success})
	} else {
		err = p.A.succeed(ctx, u, loginAttempt)
	}
	if err != nil {
		return Identity{}, err
	}
	groups, err := p.A.Users.GroupNames(ctx, u.ID)
	if err != nil {
		return Identity{}, err
	}
	return Identity{Subject: u.Subject, DisplayName: u.DisplayName, Email: u.Email, Groups: groups}, nil
}
