package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"pmo-si/internal/audit"
)

type fakeUsers struct {
	byID   map[int64]*UserRecord
	failed map[int64]int
	mfa    map[int64]*fakeMFA
}

func newFakeUsers(users ...UserRecord) *fakeUsers {
	f := &fakeUsers{byID: map[int64]*UserRecord{}, failed: map[int64]int{}, mfa: map[int64]*fakeMFA{}}
	for i := range users {
		u := users[i]
		f.byID[u.ID] = &u
	}
	return f
}

func (f *fakeUsers) find(match func(UserRecord) bool) (UserRecord, bool, error) {
	for _, u := range f.byID {
		if match(*u) {
			return *u, true, nil
		}
	}
	return UserRecord{}, false, nil
}

func (f *fakeUsers) ByEmail(_ context.Context, e string) (UserRecord, bool, error) {
	return f.find(func(u UserRecord) bool { return u.Email == e })
}
func (f *fakeUsers) ByID(_ context.Context, id int64) (UserRecord, bool, error) {
	return f.find(func(u UserRecord) bool { return u.ID == id })
}
func (f *fakeUsers) BreakGlass(context.Context) (UserRecord, bool, error) {
	return f.find(func(u UserRecord) bool { return u.BreakGlass })
}
func (f *fakeUsers) GroupNames(context.Context, int64) ([]string, error) {
	return []string{"Equipe SI"}, nil
}
func (f *fakeUsers) RecordFailure(_ context.Context, id int64, now time.Time) (FailureResult, error) {
	f.failed[id]++
	if f.failed[id] >= MaxFailures {
		f.failed[id] = 0
		until := LockUntil(now)
		f.byID[id].LockedUntil = &until
		return FailureResult{JustLocked: true}, nil
	}
	return FailureResult{}, nil
}
func (f *fakeUsers) ResetFailures(_ context.Context, id int64) error {
	f.failed[id] = 0
	f.byID[id].LockedUntil = nil
	return nil
}

func (f *fakeUsers) ReplacePassword(_ context.Context, id int64, oldHash, newHash string) (bool, error) {
	u := f.byID[id]
	if !(u.BreakGlass || u.Local) || u.PasswordHash != oldHash {
		return false, nil
	}
	u.PasswordHash, u.MustChange, u.ExpiresAt = newHash, false, nil
	return true, nil
}

type fakeAudit struct{ events []audit.Event }

func (f *fakeAudit) Record(_ context.Context, e audit.Event) error {
	if _, err := audit.Validate(e); err != nil {
		return err
	}
	f.events = append(f.events, e)
	return nil
}

func (f *fakeAudit) count(ty, result string) int {
	n := 0
	for _, e := range f.events {
		if e.Type == ty && e.Result == result {
			n++
		}
	}
	return n
}

const pw = "senha-sintetica-de-teste"

func setup(t *testing.T) (*Authenticator, *fakeUsers, *fakeAudit, *time.Time) {
	t.Helper()
	minIterations = 1000
	t.Cleanup(func() { minIterations = Iterations })
	h, _ := hashWith(pw, 1000)
	users := newFakeUsers(
		UserRecord{ID: 1, Subject: "carla", Email: "carla.nunes@example.com", PasswordHash: h, Active: true},
		UserRecord{ID: 2, Subject: "inativo", Email: "inativo@example.com", PasswordHash: h},
		UserRecord{ID: 99, Subject: "root", Email: BreakGlassEmail, PasswordHash: h, Active: true, BreakGlass: true},
	)
	now := t0
	au := &fakeAudit{}
	a := &Authenticator{Users: users, Audit: au, Now: func() time.Time { return now }}
	return a, users, au, &now
}

func TestSimulatedLoginSuccess(t *testing.T) {
	a, _, au, _ := setup(t)
	id, err := PasswordProvider{A: a}.Authenticate(context.Background(), Credentials{" Carla.Nunes@Example.com ", pw})
	if err != nil {
		t.Fatalf("login válido recusado: %v", err)
	}
	if id.Subject != "carla" || len(id.Groups) != 1 {
		t.Fatalf("identidade errada: %+v", id)
	}
	if au.count(audit.LoginSuccess, audit.Success) != 1 {
		t.Fatal("faltou evento de login")
	}
}

func TestSameErrorForUnknownUserAndWrongPassword(t *testing.T) {
	a, _, au, _ := setup(t)
	p := PasswordProvider{A: a}
	_, e1 := p.Authenticate(context.Background(), Credentials{"ninguem@example.com", pw})
	_, e2 := p.Authenticate(context.Background(), Credentials{"carla.nunes@example.com", "errada"})
	_, e3 := p.Authenticate(context.Background(), Credentials{"inativo@example.com", pw})
	for _, e := range []error{e1, e2, e3} {
		if !errors.Is(e, ErrInvalidCredentials) {
			t.Fatalf("erro deveria ser genérico, veio %v", e)
		}
	}
	if au.count(audit.LoginFailure, audit.Failure) != 3 {
		t.Fatal("cada falha deveria gerar evento")
	}
	for _, ev := range au.events {
		for _, v := range ev.Detail {
			if v == "ninguem@example.com" || v == "errada" {
				t.Fatal("evento contém e-mail ou senha")
			}
		}
	}
}

func TestLockoutAfterFiveFailures(t *testing.T) {
	a, _, au, now := setup(t)
	p := PasswordProvider{A: a}
	ctx := context.Background()
	for range MaxFailures {
		_, _ = p.Authenticate(ctx, Credentials{"carla.nunes@example.com", "errada"})
	}
	if au.count(audit.Lockout, audit.Denied) != 1 {
		t.Fatal("faltou evento de bloqueio")
	}
	if _, err := p.Authenticate(ctx, Credentials{"carla.nunes@example.com", pw}); err == nil {
		t.Fatal("conta bloqueada aceitou senha certa")
	}
	*now = now.Add(LockDuration)
	if _, err := p.Authenticate(ctx, Credentials{"carla.nunes@example.com", pw}); err != nil {
		t.Fatalf("bloqueio deveria ter acabado: %v", err)
	}
}

func TestSimulatedRefusesBreakGlassAccount(t *testing.T) {
	a, _, _, _ := setup(t)
	if _, err := (PasswordProvider{A: a}).Authenticate(context.Background(), Credentials{BreakGlassEmail, pw}); err == nil {
		t.Fatal("root não pode entrar pelo login comum")
	}
}

func TestBreakGlassLoginAlwaysAudited(t *testing.T) {
	a, _, au, _ := setup(t)
	ctx := context.Background()
	if _, err := a.BreakGlassLogin(ctx, "errada"); err == nil {
		t.Fatal("senha errada aceita")
	}
	u, err := a.BreakGlassLogin(ctx, pw)
	if err != nil || !u.BreakGlass {
		t.Fatalf("login do root falhou: %v", err)
	}
	for _, e := range au.events {
		if !e.BreakGlass {
			t.Fatalf("evento do root sem marca break glass: %s", e.Type)
		}
	}
	if au.count(audit.BreakGlassLogin, audit.Success) != 1 || au.count(audit.BreakGlassLogin, audit.Failure) != 1 {
		t.Fatal("eventos do root incompletos")
	}
}

func TestReauthenticate(t *testing.T) {
	a, _, au, _ := setup(t)
	ctx := context.Background()
	if err := a.Reauthenticate(ctx, 1, "errada", ""); err == nil {
		t.Fatal("reautenticação com senha errada aceita")
	}
	if err := a.Reauthenticate(ctx, 1, pw, ""); err != nil {
		t.Fatalf("reautenticação válida recusada: %v", err)
	}
	if au.count(audit.ReauthEvent, audit.Success) != 1 || au.count(audit.ReauthEvent, audit.Failure) != 1 {
		t.Fatal("eventos de reautenticação incompletos")
	}
}

func TestInputLimits(t *testing.T) {
	a, _, _, _ := setup(t)
	long := make([]byte, 2000)
	for i := range long {
		long[i] = 'a'
	}
	p := PasswordProvider{A: a}
	if _, err := p.Authenticate(context.Background(), Credentials{"carla.nunes@example.com", string(long)}); err == nil {
		t.Fatal("senha acima do limite aceita")
	}
	if _, err := p.Authenticate(context.Background(), Credentials{"sem-arroba", pw}); err == nil {
		t.Fatal("e-mail inválido aceito")
	}
}
