package auth

import (
	"context"
	"strings"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/mfa"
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
	// LocalOnly recusa senha de quem não é o root nem usuário local (modo oidc).
	LocalOnly bool
	// LocalLogin diz se os usuários locais podem entrar agora: só com o SSO desligado (F9). nil = nunca.
	LocalLogin func(ctx context.Context) (bool, error)
	Box        *mfa.Box // cifra os segredos do aplicativo autenticador
}

// LocalAllowed é conferido a cada login e a cada requisição do usuário local.
func (a *Authenticator) LocalAllowed(ctx context.Context) (bool, error) {
	if a.LocalLogin == nil {
		return false, nil
	}
	return a.LocalLogin(ctx)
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

// refusal diz por que a conta não pode se autenticar agora, antes de conferir senha ou código.
func (a *Authenticator) refusal(ctx context.Context, u UserRecord) (string, error) {
	if u.Local {
		ok, err := a.LocalAllowed(ctx)
		if err != nil {
			return "", err
		}
		if !ok {
			return "sso_enabled", nil
		}
		if u.Expired(a.now()) {
			return "provisional_expired", nil
		}
	} else if a.LocalOnly && !u.BreakGlass {
		return "password_disabled", nil
	}
	if IsLocked(u.LockedUntil, a.now()) {
		return "locked", nil
	}
	return "", nil
}

// verify confere a senha de quem não tem segundo fator e conclui a tentativa.
func (a *Authenticator) verify(ctx context.Context, u UserRecord, found bool, password string, at attempt) error {
	if err := a.checkPassword(ctx, u, found, password, at); err != nil {
		return err
	}
	return a.succeed(ctx, u, at)
}

// checkPassword confere senha e bloqueio. Toda falha vira o mesmo erro genérico. A senha certa não zera
// o contador de falhas: para o usuário local, ele só zera com o código certo.
func (a *Authenticator) checkPassword(ctx context.Context, u UserRecord, found bool, password string, at attempt) error {
	if !found || !u.Active {
		burnTime(password)
		return a.fail(ctx, nil, at, "unknown_or_inactive")
	}
	reason, err := a.refusal(ctx, u)
	if err != nil {
		return err
	}
	if reason != "" {
		burnTime(password)
		return a.fail(ctx, audit.ID(u.ID), at, reason)
	}
	if !CheckPassword(u.PasswordHash, password) {
		return a.wrongPassword(ctx, u, at)
	}
	return nil
}

// succeed zera o contador de falhas e registra o sucesso.
func (a *Authenticator) succeed(ctx context.Context, u UserRecord, at attempt) error {
	if err := a.Users.ResetFailures(ctx, u.ID); err != nil {
		return err
	}
	e := audit.Event{ActorID: audit.ID(u.ID), BreakGlass: at.breakGlass, Type: at.success, Result: audit.Success}
	if u.Local {
		e.Detail = map[string]string{"provider": "local"}
	}
	return a.Audit.Record(ctx, e)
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
