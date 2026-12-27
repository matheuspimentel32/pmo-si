package auth

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/mfa"
)

type fakeMFA struct {
	enc       []byte
	confirmed bool
	last      int64
}

func (f *fakeUsers) PendingMFA(_ context.Context, id int64) ([]byte, error) {
	if m := f.mfa[id]; m != nil && !m.confirmed {
		return m.enc, nil
	}
	return nil, nil
}
func (f *fakeUsers) PutMFA(_ context.Context, id int64, old, enc []byte) error {
	m := f.mfa[id]
	if (old == nil && m == nil) || (m != nil && !m.confirmed && bytes.Equal(m.enc, old)) {
		f.mfa[id] = &fakeMFA{enc: enc}
	}
	return nil
}
func (f *fakeUsers) ConfirmMFA(_ context.Context, id int64, enc []byte, step int64) (bool, error) {
	m := f.mfa[id]
	if m == nil || m.confirmed || !bytes.Equal(m.enc, enc) {
		return false, nil
	}
	m.confirmed, m.last, f.byID[id].MFA = true, step, true
	return true, nil
}
func (f *fakeUsers) CheckCode(ctx context.Context, id int64, now time.Time, match CodeMatch) (CodeResult, error) {
	m := f.mfa[id]
	if m == nil || !m.confirmed {
		return CodeResult{}, nil
	}
	if IsLocked(f.byID[id].LockedUntil, now) {
		return CodeResult{Locked: true}, nil
	}
	step, ok := match(m.enc, m.last)
	if !ok {
		r, err := f.RecordFailure(ctx, id, now)
		return CodeResult{JustLocked: r.JustLocked}, err
	}
	m.last = step
	return CodeResult{OK: true}, f.ResetFailures(ctx, id)
}

const (
	liaEmail = "lia.campos@example.com"
	liaID    = 7
	liaPW    = "Senha-Local-Sintetica-1"
)

// local acrescenta uma pessoa local com senha provisória. sso liga e desliga o login da Microsoft.
func local(t *testing.T) (a *Authenticator, users *fakeUsers, au *fakeAudit, now *time.Time, sso *bool) {
	t.Helper()
	a, users, au, now = setup(t)
	sso = new(bool)
	a.LocalOnly = true
	a.LocalLogin = func(context.Context) (bool, error) { return !*sso, nil }
	a.Box, _ = mfa.NewBox(make([]byte, 32))
	h, _ := hashWith(pw, 1000)
	exp := now.Add(ProvisionalTTL)
	users.byID[liaID] = &UserRecord{ID: liaID, Email: liaEmail, Subject: "local-1", PasswordHash: h, Active: true, Local: true, MustChange: true, ExpiresAt: &exp}
	return a, users, au, now, sso
}

// enrolled conclui o primeiro acesso e devolve o segredo do aplicativo.
func enrolled(t *testing.T, a *Authenticator, now *time.Time) []byte {
	t.Helper()
	ctx := context.Background()
	if err := a.ChangePassword(ctx, liaID, "", "", liaPW); err != nil {
		t.Fatal(err)
	}
	secret, err := a.StartEnrollment(ctx, liaID)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ConfirmEnrollment(ctx, liaID, mfa.Code(secret, *now)); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Minute)
	return secret
}

func (f *fakeAudit) lastReason(ty string) string {
	for i := len(f.events) - 1; i >= 0; i-- {
		if f.events[i].Type == ty && f.events[i].Result == audit.Failure {
			return f.events[i].Detail["reason"]
		}
	}
	return ""
}

func TestLocalFirstAccess(t *testing.T) {
	a, users, au, now, _ := local(t)
	ctx := context.Background()
	if _, err := (PasswordProvider{A: a}).Authenticate(ctx, Credentials{liaEmail, pw}); err != nil {
		t.Fatalf("senha provisória: %v", err)
	}
	if au.count(audit.PasswordStep, audit.Success) != 1 || au.count(audit.LoginSuccess, audit.Success) != 0 {
		t.Fatal("a senha sozinha não é um login")
	}
	if _, err := a.StartEnrollment(ctx, liaID); !errors.Is(err, ErrChangeRefused) {
		t.Fatalf("o aplicativo só é cadastrado depois da troca da senha: %v", err)
	}
	if err := a.ChangePassword(ctx, liaID, "", "", "curta"); !errors.Is(err, ErrWeakRootPassword) {
		t.Fatalf("senha fraca: %v", err)
	}
	if err := a.ChangePassword(ctx, liaID, "", "", liaPW); err != nil {
		t.Fatal(err)
	}
	if u := users.byID[liaID]; u.MustChange || u.ExpiresAt != nil || au.count(audit.PasswordChange, audit.Success) != 1 {
		t.Fatal("troca incompleta")
	}
	secret, err := a.StartEnrollment(ctx, liaID)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := a.StartEnrollment(ctx, liaID); !bytes.Equal(again, secret) {
		t.Fatal("recarregar a tela trocou o segredo")
	}
	for range MaxFailures + 1 {
		if err := a.ConfirmEnrollment(ctx, liaID, "000000"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("código errado no cadastro: %v", err)
		}
	}
	code := mfa.Code(secret, *now)
	if err := a.ConfirmEnrollment(ctx, liaID, code); err != nil {
		t.Fatal(err)
	}
	if au.count(audit.MFAEnroll, audit.Success) != 1 || au.count(audit.LoginSuccess, audit.Success) != 1 {
		t.Fatal("eventos do cadastro")
	}
	if err := a.VerifyCode(ctx, liaID, code); !errors.Is(err, ErrInvalidCredentials) || au.lastReason(audit.CodeRefused) != "code_reused" {
		t.Fatalf("o código do cadastro valeu de novo: %v", err)
	}
	if _, err := a.StartEnrollment(ctx, liaID); !errors.Is(err, ErrChangeRefused) {
		t.Fatal("o segredo confirmado não pode ser mostrado de novo")
	}
	for _, e := range au.events {
		for _, v := range e.Detail {
			if v == code || v == mfa.Key(secret) || v == liaPW {
				t.Fatal("evento contém código, chave ou senha")
			}
		}
	}
}

func TestLocalProvisionalExpires(t *testing.T) {
	a, _, au, now, _ := local(t)
	ctx := context.Background()
	*now = now.Add(ProvisionalTTL)
	if _, err := (PasswordProvider{A: a}).Authenticate(ctx, Credentials{liaEmail, pw}); !errors.Is(err, ErrInvalidCredentials) || au.lastReason(audit.LoginFailure) != "provisional_expired" {
		t.Fatalf("senha provisória vencida: %v", err)
	}
	if err := a.ChangePassword(ctx, liaID, "", "", liaPW); !errors.Is(err, ErrChangeRefused) {
		t.Fatalf("troca com a provisória vencida: %v", err)
	}
}

func TestLocalFollowsSSO(t *testing.T) {
	a, _, au, now, sso := local(t)
	ctx := context.Background()
	secret := enrolled(t, a, now)
	login := func() error {
		_, err := PasswordProvider{A: a}.Authenticate(ctx, Credentials{liaEmail, liaPW})
		return err
	}
	*sso = true
	if err := login(); !errors.Is(err, ErrInvalidCredentials) || au.lastReason(audit.LoginFailure) != "sso_enabled" {
		t.Fatalf("SSO ligado: %v", err)
	}
	if err := a.VerifyCode(ctx, liaID, mfa.Code(secret, *now)); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("código com o SSO ligado: %v", err)
	}
	*sso = false
	if err := login(); err != nil {
		t.Fatalf("SSO desligado de novo: %v", err)
	}
	if err := a.VerifyCode(ctx, liaID, mfa.Code(secret, *now)); err != nil {
		t.Fatalf("mesma senha e mesmo aplicativo: %v", err)
	}
	a.LocalLogin = func(context.Context) (bool, error) { return false, errors.New("banco fora do ar") }
	if err := login(); err == nil {
		t.Fatal("estado do SSO ilegível deveria recusar")
	}
	a.LocalLogin = nil
	if err := login(); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("sem a conferência do SSO, ninguém entra")
	}
}

func TestLocalOnlyRefusesOtherPasswords(t *testing.T) {
	a, _, au, _, _ := local(t)
	if _, err := (PasswordProvider{A: a}).Authenticate(context.Background(), Credentials{"carla.nunes@example.com", pw}); err == nil || au.lastReason(audit.LoginFailure) != "password_disabled" {
		t.Fatalf("pessoa da Microsoft com senha: %v", err)
	}
}

func TestCodeLockout(t *testing.T) {
	a, users, au, now, _ := local(t)
	ctx := context.Background()
	secret := enrolled(t, a, now)
	p := PasswordProvider{A: a}
	// A senha certa entre os códigos errados não zera o contador.
	for range MaxFailures {
		if _, err := p.Authenticate(ctx, Credentials{liaEmail, liaPW}); err != nil {
			t.Fatal(err)
		}
		if err := a.VerifyCode(ctx, liaID, "000000"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatal(err)
		}
	}
	if au.count(audit.Lockout, audit.Denied) != 1 || users.byID[liaID].LockedUntil == nil {
		t.Fatal("cinco códigos errados deveriam bloquear")
	}
	if err := a.VerifyCode(ctx, liaID, mfa.Code(secret, *now)); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("conta bloqueada aceitou o código certo")
	}
	*now = now.Add(LockDuration)
	if err := a.VerifyCode(ctx, liaID, mfa.Code(secret, now.Add(-time.Minute))); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("código vencido aceito")
	}
	if err := a.VerifyCode(ctx, liaID, mfa.Code(secret, *now)); err != nil || users.failed[liaID] != 0 {
		t.Fatalf("depois do bloqueio: %v, falhas %d", err, users.failed[liaID])
	}
	a.Box, _ = mfa.NewBox(bytes.Repeat([]byte{1}, 32))
	*now = now.Add(time.Minute)
	if err := a.VerifyCode(ctx, liaID, mfa.Code(secret, *now)); !errors.Is(err, ErrInvalidCredentials) || au.lastReason(audit.CodeRefused) != "mfa_key_mismatch" {
		t.Fatalf("chave de outro servidor: %v", err)
	}
}

func TestLocalReauthAndPasswordChangeNeedCode(t *testing.T) {
	a, users, _, now, _ := local(t)
	ctx := context.Background()
	secret := enrolled(t, a, now)
	const other = "Outra-Senha-Forte-9"
	if err := a.Reauthenticate(ctx, liaID, liaPW, ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("confirmação só com a senha")
	}
	if err := a.Reauthenticate(ctx, liaID, "errada", mfa.Code(secret, *now)); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("confirmação só com o código")
	}
	if err := a.Reauthenticate(ctx, liaID, liaPW, mfa.Code(secret, *now)); err != nil {
		t.Fatal(err)
	}
	if err := a.ChangePassword(ctx, liaID, liaPW, mfa.Code(secret, *now), other); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("o código da confirmação valeu de novo na troca")
	}
	*now = now.Add(time.Minute)
	if err := a.ChangePassword(ctx, liaID, liaPW, mfa.Code(secret, *now), other); err != nil || !CheckPassword(users.byID[liaID].PasswordHash, other) {
		t.Fatalf("troca voluntária: %v", err)
	}
}
