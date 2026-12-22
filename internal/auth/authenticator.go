package auth

import (
	"context"
	"strings"
	"time"

	"pmo-si/internal/audit"
)

// Limites de entrada do formulário de login.
const (
	maxEmailLen    = 254
	maxPasswordLen = 1024
)

// Authenticator verifica senha, aplica bloqueio e registra eventos.
type Authenticator struct {
	Users UserStore
	Audit audit.Recorder
	Now   func() time.Time
	// RootOnly recusa senha de qualquer conta que não seja o root (modo oidc, S5).
	RootOnly bool
}

func (a *Authenticator) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now().UTC()
}

// attempt descreve uma tentativa para escolher os tipos de evento.
type attempt struct {
	breakGlass bool
	success    string
	failure    string
}

var (
	loginAttempt      = attempt{false, audit.LoginSuccess, audit.LoginFailure}
	breakGlassAttempt = attempt{true, audit.BreakGlassLogin, audit.BreakGlassLogin}
	reauthAttempt     = attempt{false, audit.ReauthEvent, audit.ReauthEvent}
)

// verify confere senha e bloqueio. Toda falha vira o mesmo erro genérico.
func (a *Authenticator) verify(ctx context.Context, u UserRecord, found bool, password string, at attempt) error {
	if !found || !u.Active {
		burnTime(password)
		return a.fail(ctx, nil, at, "unknown_or_inactive")
	}
	id := audit.ID(u.ID)
	if a.RootOnly && !u.BreakGlass {
		burnTime(password)
		return a.fail(ctx, id, at, "password_disabled")
	}
	if IsLocked(u.LockedUntil, a.now()) {
		burnTime(password)
		return a.fail(ctx, id, at, "locked")
	}
	if !CheckPassword(u.PasswordHash, password) {
		return a.wrongPassword(ctx, u, at)
	}
	if err := a.Users.ResetFailures(ctx, u.ID); err != nil {
		return err
	}
	return a.Audit.Record(ctx, audit.Event{ActorID: id, BreakGlass: at.breakGlass, Type: at.success, Result: audit.Success})
}

func (a *Authenticator) wrongPassword(ctx context.Context, u UserRecord, at attempt) error {
	res, err := a.Users.RecordFailure(ctx, u.ID, a.now())
	if err != nil {
		return err
	}
	id := audit.ID(u.ID)
	if res.JustLocked {
		_ = a.Audit.Record(ctx, audit.Event{ActorID: id, BreakGlass: at.breakGlass, Type: audit.Lockout, Result: audit.Denied})
	}
	return a.fail(ctx, id, at, "wrong_password")
}

func (a *Authenticator) fail(ctx context.Context, id *int64, at attempt, reason string) error {
	err := a.Audit.Record(ctx, audit.Event{
		ActorID: id, BreakGlass: at.breakGlass, Type: at.failure, Result: audit.Failure,
		Detail: map[string]string{"reason": reason},
	})
	if err != nil {
		return err
	}
	return ErrInvalidCredentials
}

// NormalizeEmail limpa espaços e caixa. Entrada fora do limite é recusada.
func NormalizeEmail(email string) (string, bool) {
	e := strings.ToLower(strings.TrimSpace(email))
	if len(e) < 3 || len(e) > maxEmailLen || !strings.Contains(e, "@") {
		return "", false
	}
	return e, true
}

func validPassword(p string) bool { return p != "" && len(p) <= maxPasswordLen }
