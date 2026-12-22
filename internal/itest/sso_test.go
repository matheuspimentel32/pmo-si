package itest

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"pmo-si/internal/db"
	"pmo-si/internal/settings"
	"pmo-si/internal/sso"
	"pmo-si/migrations"
)

// Configuração do Entra ID no banco real: gravar, testar, ligar e desligar ao mudar (5.1).
func TestSSOConfig(t *testing.T) {
	p := open(t)
	ctx := context.Background()
	migs, err := db.Load(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.MigrateDown(ctx, p.mig, migs, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := db.MigrateUp(ctx, p.mig, migs); err != nil {
		t.Fatal(err)
	}
	var admin int64
	if err := p.app.QueryRow(ctx, `INSERT INTO pmo.users (subject, display_name, email)
		VALUES ('adm', 'Administrador', 'adm@example.com') RETURNING id`).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	who := settings.Actor{ID: admin}
	m := sso.New(settings.Store{Pool: p.app}, dir, true, nil)
	status := func() sso.Status {
		t.Helper()
		st, err := m.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if st := status(); st.Ready() || st.Enabled {
		t.Fatal("deveria nascer vazia e desligada")
	}
	in := sso.Input{PublicURL: "http://localhost:8080", TenantID: "11111111-1111-1111-1111-111111111111",
		ClientID: "22222222-2222-2222-2222-222222222222", Secret: "segredo-sintetico", ExpiresOn: time.Now().AddDate(0, 0, 10).Format(time.DateOnly)}
	save := func() error {
		t.Helper()
		errs, err := m.Save(ctx, who, in)
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		return err
	}
	if err := save(); err != nil {
		t.Fatal(err)
	}
	st := status()
	if !st.Ready() || st.Enabled || !st.Expiring || st.RedirectURL != "http://localhost:8080/sso/microsoft/callback" {
		t.Fatalf("situação errada: %+v", st)
	}
	if err := m.SetEnabled(ctx, who, true); !errors.Is(err, settings.ErrInvalid) {
		t.Fatalf("ligou sem teste: %v", err)
	}
	if err := m.MarkTested(ctx, who, st.Version-1); !errors.Is(err, settings.ErrInvalid) {
		t.Fatalf("teste de versão antiga valeu: %v", err)
	}
	if err := m.MarkTested(ctx, who, st.Version); err != nil {
		t.Fatal(err)
	}
	if err := m.SetEnabled(ctx, who, true); err != nil {
		t.Fatal(err)
	}
	if st = status(); !st.Active() {
		t.Fatal("deveria estar ligado")
	}
	in.Secret = ""
	if err := save(); !errors.Is(err, settings.ErrNoChange) {
		t.Fatalf("nada mudou: %v", err)
	}
	in.ExpiresOn = time.Now().AddDate(1, 0, 0).Format(time.DateOnly)
	if err := save(); err != nil || !status().Active() {
		t.Fatalf("corrigir só o vencimento não deveria desligar: %v", err)
	}
	in.ClientID = "33333333-3333-3333-3333-333333333333"
	if err := save(); err != nil {
		t.Fatal(err)
	}
	if st = status(); st.Enabled || st.TestedAt != nil || !st.HasSecret {
		t.Fatalf("mudar o aplicativo deveria desligar: %+v", st)
	}
	if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type LIKE 'identity.sso.%' AND actor_user_id = $1`, admin); n != 5 {
		t.Fatalf("eventos = %d, esperado 5", n)
	}
	if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE detail::text LIKE '%segredo-sintetico%'`); n != 0 {
		t.Fatal("o segredo foi para o log")
	}
}
