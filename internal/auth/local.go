package auth

import (
	"context"
	"errors"

	"pmo-si/internal/audit"
	"pmo-si/internal/mfa"
)

// Recusas da troca de senha e do cadastro do aplicativo.
var (
	ErrSamePassword  = errors.New("a senha nova é igual à atual")
	ErrChangeRefused = errors.New("a conta não tem senha no sistema ou mudou durante a operação")
)

var codeAttempt = attempt{false, audit.LoginSuccess, audit.CodeRefused}

// Reauthenticate confere de novo quem já está logado: a senha e, para o usuário local, também o código.
func (a *Authenticator) Reauthenticate(ctx context.Context, userID int64, password, code string) error {
	at := reauthAttempt
	u, found, err := a.Users.ByID(ctx, userID)
	if err != nil {
		return err
	}
	at.breakGlass = found && u.BreakGlass
	if !validPassword(password) {
		burnTime(password)
		return a.fail(ctx, actorID(found, u), at, "invalid_input")
	}
	if err := a.checkPassword(ctx, u, found, password, at); err != nil {
		return err
	}
	if u.Local {
		if err := a.checkCode(ctx, u, code); err != nil {
			return err
		}
	}
	return a.succeed(ctx, u, at)
}

// VerifyCode conclui o login do usuário local, depois da senha.
func (a *Authenticator) VerifyCode(ctx context.Context, userID int64, code string) error {
	u, found, err := a.Users.ByID(ctx, userID)
	if err != nil {
		return err
	}
	if !found || !u.Active || !u.Local || !u.MFA {
		return a.fail(ctx, actorID(found, u), codeAttempt, "not_enrolled")
	}
	reason, err := a.refusal(ctx, u)
	if err != nil {
		return err
	}
	if reason != "" {
		return a.fail(ctx, audit.ID(u.ID), codeAttempt, reason)
	}
	if err := a.checkCode(ctx, u, code); err != nil {
		return err
	}
	return a.succeed(ctx, u, loginAttempt)
}

// checkCode confere o código do aplicativo. Errado, repetido ou vencido conta no mesmo bloqueio da senha.
func (a *Authenticator) checkCode(ctx context.Context, u UserRecord, code string) error {
	now, reason := a.now(), "wrong_code"
	res, err := a.Users.CheckCode(ctx, u.ID, now, func(enc []byte, last int64) (int64, bool) {
		secret, err := a.openSecret(u.ID, enc)
		if err != nil {
			reason = "mfa_key_mismatch" // banco de outro servidor: o administrador redefine o acesso (S7)
			return 0, false
		}
		step, ok := mfa.Match(secret, code, now)
		if ok && step <= last {
			reason, ok = "code_reused", false
		}
		return step, ok
	})
	if err != nil {
		return err
	}
	if res.OK {
		return nil
	}
	if res.Locked {
		reason = "locked"
	}
	if res.JustLocked {
		_ = a.Audit.Record(ctx, audit.Event{ActorID: audit.ID(u.ID), Type: audit.Lockout, Result: audit.Denied})
	}
	return a.fail(ctx, audit.ID(u.ID), codeAttempt, reason)
}

func (a *Authenticator) openSecret(userID int64, enc []byte) ([]byte, error) {
	if a.Box == nil {
		return nil, errors.New("auth: chave do MFA não carregada")
	}
	return a.Box.Open(userID, enc)
}

// enrolling busca a pessoa que está cadastrando o aplicativo: local, com senha definitiva e ainda sem MFA.
func (a *Authenticator) enrolling(ctx context.Context, userID int64) (UserRecord, error) {
	u, found, err := a.Users.ByID(ctx, userID)
	if err == nil && (!found || !u.Active || !u.Local || u.MustChange || u.MFA) {
		err = ErrChangeRefused
	}
	return u, err
}

// StartEnrollment devolve o segredo para o QR code. Recarregar a tela mostra o mesmo segredo, até a confirmação.
func (a *Authenticator) StartEnrollment(ctx context.Context, userID int64) ([]byte, error) {
	if a.Box == nil {
		return nil, errors.New("auth: chave do MFA não carregada")
	}
	if _, err := a.enrolling(ctx, userID); err != nil {
		return nil, err
	}
	for range 3 { // lê de novo depois de gravar: com duas telas abertas, as duas mostram o mesmo segredo
		old, err := a.Users.PendingMFA(ctx, userID)
		if err != nil {
			return nil, err
		}
		if old != nil {
			if secret, err := a.Box.Open(userID, old); err == nil {
				return secret, nil
			}
		}
		secret, err := mfa.NewSecret()
		if err != nil {
			return nil, err
		}
		enc, err := a.Box.Seal(userID, secret)
		if err != nil {
			return nil, err
		}
		if err := a.Users.PutMFA(ctx, userID, old, enc); err != nil {
			return nil, err
		}
	}
	return nil, errors.New("auth: o cadastro do aplicativo não foi gravado")
}

// ConfirmEnrollment conclui o cadastro com o primeiro código e o login. Código errado aqui não bloqueia a conta:
// a própria tela mostra o segredo. As sessões são encerradas; quem chama abre a nova.
func (a *Authenticator) ConfirmEnrollment(ctx context.Context, userID int64, code string) error {
	u, err := a.enrolling(ctx, userID)
	if err != nil {
		return err
	}
	enc, err := a.Users.PendingMFA(ctx, userID)
	if err != nil {
		return err
	}
	secret, err := a.openSecret(userID, enc)
	if err != nil {
		return ErrChangeRefused // a tela é mostrada de novo, com outro segredo
	}
	step, ok := mfa.Match(secret, code, a.now())
	if !ok {
		return a.fail(ctx, audit.ID(userID), codeAttempt, "wrong_code_enroll")
	}
	done, err := a.Users.ConfirmMFA(ctx, userID, enc, step)
	if err != nil {
		return err
	}
	if !done {
		return ErrChangeRefused
	}
	if err := a.Audit.Record(ctx, audit.Event{ActorID: audit.ID(userID), Type: audit.MFAEnroll, Result: audit.Success}); err != nil {
		return err
	}
	return a.succeed(ctx, u, loginAttempt)
}

// ChangePassword troca a senha do root ou do usuário local: a provisória ou, quando a pessoa quiser, a definitiva,
// que exige a senha atual (e o código do usuário local) com o mesmo bloqueio do login. Encerra todas as sessões
// da conta; quem chama abre uma nova.
func (a *Authenticator) ChangePassword(ctx context.Context, userID int64, current, code, password string) error {
	u, found, err := a.Users.ByID(ctx, userID)
	if err != nil {
		return err
	}
	if !found || !(u.BreakGlass || u.Local) || u.Expired(a.now()) {
		return ErrChangeRefused
	}
	if !validPassword(password) || CheckRootPassword(password) != nil {
		return ErrWeakRootPassword // antes do código, que só vale uma vez
	}
	if !u.MustChange {
		if err := a.Reauthenticate(ctx, userID, current, code); err != nil {
			return err
		}
	}
	if CheckPassword(u.PasswordHash, password) {
		return ErrSamePassword
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	changed, err := a.Users.ReplacePassword(ctx, userID, u.PasswordHash, hash)
	if err != nil {
		return err
	}
	if !changed {
		return ErrChangeRefused
	}
	event := audit.PasswordChange
	if u.BreakGlass {
		event = audit.RootPassword
	}
	return a.Audit.Record(ctx, audit.Event{ActorID: audit.ID(userID), BreakGlass: u.BreakGlass, Type: event, Result: audit.Success})
}
