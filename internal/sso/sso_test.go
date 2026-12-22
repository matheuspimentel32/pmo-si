package sso

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/oidc"
	"pmo-si/internal/settings"
)

const guid = "11111111-1111-1111-1111-111111111111"

type memStore struct {
	c    settings.SSO
	fail error
}

func (m *memStore) GetSSO(context.Context) (settings.SSO, error) { return m.c, nil }
func (m *memStore) SaveSSO(_ context.Context, _ settings.Actor, in settings.SSO, at *time.Time) error {
	if m.fail != nil {
		return m.fail
	}
	if at == nil {
		at = m.c.SecretSetAt
	}
	in.SecretSetAt, in.Version = at, m.c.Version+1
	m.c = in
	return nil
}
func (m *memStore) MarkSSOTested(context.Context, settings.Actor, int64) error { return nil }
func (m *memStore) SetSSOEnabled(_ context.Context, _ settings.Actor, on bool) error {
	m.c.Enabled = on
	return nil
}

func valid() Input {
	return Input{PublicURL: " https://pmo.example.com/ ", TenantID: strings.ToUpper(guid), ClientID: guid,
		Secret: "abc~123", ExpiresOn: time.Now().AddDate(1, 0, 0).Format(time.DateOnly)}
}

func setup(t *testing.T) (*Manager, *memStore, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st := &memStore{}
	return New(st, dir, false, nil), st, dir
}

func files(t *testing.T, dir string) []string {
	t.Helper()
	f, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestSaveKeepsSecretOnlyInPrivateFile(t *testing.T) {
	m, st, dir := setup(t)
	ctx := context.Background()
	if errs, err := m.Save(ctx, settings.Actor{}, valid()); err != nil || len(errs) > 0 {
		t.Fatalf("dados válidos recusados: %v %v", errs, err)
	}
	if st.c.PublicURL != "https://pmo.example.com" || st.c.TenantID != guid {
		t.Fatalf("dados não normalizados: %+v", st.c)
	}
	f := files(t, dir)
	info, err := os.Stat(f[0])
	if err != nil || len(f) != 1 || info.Mode().Perm() != 0o600 {
		t.Fatalf("arquivo do segredo errado: %v %v", f, err)
	}
	in := valid()
	in.Secret = ""
	if errs, err := m.Save(ctx, settings.Actor{}, in); err != nil || len(errs) > 0 || files(t, dir)[0] != f[0] {
		t.Fatal("segredo em branco deveria manter o atual")
	}
	time.Sleep(time.Millisecond)
	if _, err := m.Save(ctx, settings.Actor{}, valid()); err != nil {
		t.Fatal(err)
	}
	if now := files(t, dir); len(now) != 1 || now[0] == f[0] {
		t.Fatalf("o segredo antigo deveria sair: %v", now)
	}
}

func TestFailedSaveKeepsOldSecret(t *testing.T) {
	m, st, dir := setup(t)
	ctx := context.Background()
	_, _ = m.Save(ctx, settings.Actor{}, valid())
	before := files(t, dir)
	st.fail = errors.New("banco fora do ar")
	time.Sleep(time.Millisecond)
	if _, err := m.Save(ctx, settings.Actor{}, valid()); err == nil {
		t.Fatal("esperava erro")
	}
	if after := files(t, dir); len(after) != 1 || after[0] != before[0] {
		t.Fatalf("a falha mexeu no segredo atual: %v", after)
	}
}

func TestValidation(t *testing.T) {
	cases := map[string]func(*Input){
		"public_url":    func(in *Input) { in.PublicURL = "http://pmo.example.com" },
		"tenant_id":     func(in *Input) { in.TenantID = "common" },
		"client_id":     func(in *Input) { in.ClientID = "" },
		"client_secret": func(in *Input) { in.Secret = guid },
		"expires_on":    func(in *Input) { in.ExpiresOn = "2020-01-01" },
	}
	for field, change := range cases {
		m, _, dir := setup(t)
		in := valid()
		change(&in)
		errs, err := m.Save(context.Background(), settings.Actor{}, in)
		if err != nil || len(errs) != 1 || errs[field] == "" || len(files(t, dir)) != 0 {
			t.Errorf("%s: %v %v", field, errs, err)
		}
	}
	m, _, _ := setup(t)
	for _, secret := range []string{"", "com espaço", "a\nb", strings.Repeat("a", maxSecret)} {
		in := valid()
		in.Secret = secret
		if errs, _ := m.Save(context.Background(), settings.Actor{}, in); errs["client_secret"] == "" {
			t.Errorf("segredo inválido aceito: %.10q", secret)
		}
	}
}

// Banco restaurado em outro servidor: a configuração volta, o segredo não.
func TestRestoredDatabaseHasNoSecret(t *testing.T) {
	m, st, _ := setup(t)
	ctx := context.Background()
	_, _ = m.Save(ctx, settings.Actor{}, valid())
	st.c.Enabled = true
	if s, err := m.Status(ctx); err != nil || !s.Active() {
		t.Fatalf("deveria estar ativo: %+v %v", s, err)
	}
	_, _, other := setup(t)
	m2 := New(st, other, false, nil)
	s, err := m2.Status(ctx)
	if err != nil || s.HasSecret || s.Active() {
		t.Fatalf("sem o segredo, o login não pode estar ativo: %+v %v", s, err)
	}
	var e *oidc.Error
	if _, err := m2.AuthURL(ctx, oidc.Attempt{}); !errors.As(err, &e) || e.Reason != ReasonOff {
		t.Fatalf("login sem segredo: %v", err)
	}
}

func TestClientRules(t *testing.T) {
	m, st, _ := setup(t)
	ctx := context.Background()
	built := 0
	m.NewClient = func(c oidc.Config) *oidc.Client {
		built++
		if c.ClientSecret != "abc~123" {
			t.Fatal("segredo errado")
		}
		return oidc.New(c)
	}
	_, _ = m.Save(ctx, settings.Actor{}, valid())
	if _, err := m.clientFor(ctx, oidc.Attempt{}); err == nil {
		t.Fatal("login desligado aceito")
	}
	if _, err := m.clientFor(ctx, oidc.Attempt{Test: true, Version: st.c.Version + 1}); err == nil {
		t.Fatal("teste de outra versão aceito")
	}
	for range 2 {
		if _, err := m.clientFor(ctx, oidc.Attempt{Test: true, Version: st.c.Version}); err != nil {
			t.Fatal(err)
		}
	}
	in := valid()
	in.ClientID = strings.ReplaceAll(guid, "1", "2")
	_, _ = m.Save(ctx, settings.Actor{}, in)
	if _, err := m.clientFor(ctx, oidc.Attempt{Test: true, Version: st.c.Version}); err != nil || built != 2 {
		t.Fatalf("o cliente deveria mudar só com a configuração: %d %v", built, err)
	}
}

func TestSecretReadableByOthersIsRefused(t *testing.T) {
	m, _, dir := setup(t)
	_, _ = m.Save(context.Background(), settings.Actor{}, valid())
	if err := os.Chmod(files(t, dir)[0], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Status(context.Background()); err == nil {
		t.Fatal("segredo legível por outros aceito")
	}
}

func TestCheckDir(t *testing.T) {
	_, _, dir := setup(t)
	if err := CheckDir(dir); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(dir, 0o750)
	for _, bad := range []string{"", "relativo", dir, filepath.Join(dir, "nao-existe")} {
		if CheckDir(bad) == nil {
			t.Errorf("pasta aceita: %q", bad)
		}
	}
}
