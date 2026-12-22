package auth

import (
	"context"
	"errors"
	"testing"

	"pmo-si/internal/audit"
)

const goodRootPW = "Senha-Sintetica-123"

func TestInitialRootPasswordNeverPassesRule(t *testing.T) {
	if CheckRootPassword(InitialRootPassword) == nil {
		t.Fatal("a senha inicial, que é conhecida, não pode cumprir a regra")
	}
}

func TestChangeRootPassword(t *testing.T) {
	provisional := "Provisoria-Forte-123"
	hash, _ := HashPassword(provisional)
	users := newFakeUsers(
		UserRecord{ID: 1, BreakGlass: true, Active: true, MustChange: true, PasswordHash: hash},
		UserRecord{ID: 2, Active: true, PasswordHash: hash})
	rec := &fakeAudit{}
	a := &Authenticator{Users: users, Audit: rec}
	ctx := context.Background()

	for pw, want := range map[string]error{
		"": ErrWeakRootPassword, InitialRootPassword: ErrWeakRootPassword, "curta-A1": ErrWeakRootPassword, provisional: ErrSamePassword,
	} {
		if err := a.ChangeRootPassword(ctx, 1, pw); !errors.Is(err, want) {
			t.Errorf("%q: %v, esperado %v", pw, err, want)
		}
	}
	if err := a.ChangeRootPassword(ctx, 2, goodRootPW); !errors.Is(err, ErrChangeNotRequired) {
		t.Errorf("usuário comum: %v", err)
	}
	if u := users.byID[1]; u.PasswordHash != hash || !u.MustChange || len(rec.events) != 0 {
		t.Fatal("recusa não pode mudar nada")
	}
	if err := a.ChangeRootPassword(ctx, 1, goodRootPW); err != nil {
		t.Fatal(err)
	}
	if u := users.byID[1]; !CheckPassword(u.PasswordHash, goodRootPW) || u.MustChange {
		t.Fatal("senha nova não vale ou troca continua pendente")
	}
	if rec.count(audit.RootPassword, audit.Success) != 1 {
		t.Fatal("faltou o evento da troca")
	}
	if err := a.ChangeRootPassword(ctx, 1, "Outra-Senha-Forte-9"); !errors.Is(err, ErrChangeNotRequired) {
		t.Errorf("segunda troca sem pendência: %v", err)
	}
}
