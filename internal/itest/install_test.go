package itest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/db"
	"pmo-si/internal/install"
	"pmo-si/internal/seed"
	"pmo-si/migrations"
)

func privateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Instalação do zero, primeiro acesso, servidor diferente e nova instalação sobre banco em uso (5.2).
func TestInstall(t *testing.T) {
	p := open(t)
	ctx := context.Background()
	migs, err := db.Load(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	dir := privateDir(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = db.MigrateDown(ctx, p.mig, migs, 13)
	must(err)
	if err := install.Check(ctx, p.app, dir); !errors.Is(err, install.ErrNotInstalled) {
		t.Fatalf("banco sem a 0014: %v", err)
	}
	_, err = db.MigrateDown(ctx, p.mig, migs, 0)
	must(err)
	_, err = db.MigrateUp(ctx, p.mig, migs)
	must(err)
	if err := install.Check(ctx, p.app, dir); !errors.Is(err, install.ErrNotInstalled) {
		t.Fatalf("migrado, mas sem install: %v", err)
	}
	must(install.Run(ctx, p.app, dir, nil))
	must(install.Check(ctx, p.app, dir))

	rec := audit.PgRecorder{Pool: p.app}
	users := auth.PgUsers{Pool: p.app}
	sessions := auth.PgSessions{Pool: p.app}
	a := &auth.Authenticator{Users: users, Audit: rec}
	root, err := a.BreakGlassLogin(ctx, auth.InitialRootPassword)
	must(err)
	if !root.MustChange {
		t.Fatal("primeiro acesso deveria exigir a troca")
	}
	newSession := func(id int64) {
		t.Helper()
		_, s, err := auth.NewSession(id, time.Now().UTC())
		must(err)
		must(sessions.Create(ctx, s))
	}
	newSession(root.ID)
	newSession(root.ID)

	const chosen = "Senha-Sintetica-123"
	must(a.ChangeRootPassword(ctx, root.ID, "", chosen))
	if n := count(t, p.app, `SELECT count(*) FROM pmo.sessions`); n != 0 {
		t.Fatalf("a troca deixou %d sessões do root abertas", n)
	}
	if _, err := a.BreakGlassLogin(ctx, auth.InitialRootPassword); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("senha inicial depois da troca: %v", err)
	}
	if root, err = a.BreakGlassLogin(ctx, chosen); err != nil || root.MustChange {
		t.Fatalf("senha escolhida: %v", err)
	}

	t.Run("troca voluntária exige a senha atual e encerra as sessões", func(t *testing.T) {
		const other = "Outra-Sintetica-456"
		newSession(root.ID)
		if err := a.ChangeRootPassword(ctx, root.ID, "errada", other); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("senha atual errada: %v", err)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.sessions`); n != 1 {
			t.Fatalf("a recusa não encerra sessões: %d", n)
		}
		must(a.ChangeRootPassword(ctx, root.ID, chosen, other))
		if n := count(t, p.app, `SELECT count(*) FROM pmo.sessions`); n != 0 {
			t.Fatalf("a troca deixou %d sessões", n)
		}
		if _, err := a.BreakGlassLogin(ctx, chosen); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("a senha anterior ainda vale: %v", err)
		}
		must(a.ChangeRootPassword(ctx, root.ID, other, chosen))
		if root, err = a.BreakGlassLogin(ctx, chosen); err != nil || root.MustChange {
			t.Fatalf("senha nova: %v", err)
		}
	})

	t.Run("hash antigo não sobrescreve um reset feito no meio", func(t *testing.T) {
		pw, err := seed.ResetBreakGlass(ctx, p.app, rec)
		must(err)
		if ok, err := users.ReplaceRootPassword(ctx, root.ID, root.PasswordHash, root.PasswordHash); ok || err != nil {
			t.Fatalf("troca com hash antigo: %v %v", ok, err)
		}
		if u, err := a.BreakGlassLogin(ctx, pw); err != nil || !u.MustChange {
			t.Fatalf("senha do reset: %v", err)
		}
		must(a.ChangeRootPassword(ctx, root.ID, "", chosen))
	})

	t.Run("outro servidor precisa de install, que derruba todas as sessões", func(t *testing.T) {
		creds, err := seed.Apply(ctx, p.app, rec)
		must(err)
		u, _, err := users.ByEmail(ctx, creds[0].Email)
		must(err)
		newSession(u.ID)
		newSession(root.ID)
		other := privateDir(t)
		if err := install.Check(ctx, p.app, other); !errors.Is(err, install.ErrNotInstalled) {
			t.Fatalf("servidor sem o arquivo: %v", err)
		}
		must(install.Run(ctx, p.app, other, nil))
		must(install.Check(ctx, p.app, other))
		if err := install.Check(ctx, p.app, dir); !errors.Is(err, install.ErrNotInstalled) {
			t.Fatalf("o servidor antigo não pode mais subir neste banco: %v", err)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.sessions`); n != 0 {
			t.Fatalf("%d sessões sobreviveram", n)
		}
		if _, err := a.BreakGlassLogin(ctx, chosen); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("senha antiga do root: %v", err)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'admin.install' AND break_glass`); n != 2 {
			t.Fatalf("eventos de instalação: %d", n)
		}
	})

	t.Run("falha ao gravar o arquivo desfaz tudo", func(t *testing.T) {
		must(a.ChangeRootPassword(ctx, root.ID, "", chosen))
		if err := install.Run(ctx, p.app, filepath.Join(dir, "inexistente"), nil); err == nil {
			t.Fatal("install deveria falhar")
		}
		if u, err := a.BreakGlassLogin(ctx, chosen); err != nil || u.MustChange {
			t.Fatalf("a senha escolhida deveria continuar valendo: %v", err)
		}
	})

	t.Run("0014: identificador protegido e volta que invalida a senha inicial", func(t *testing.T) {
		mustFail(t, p.app, "INSERT (app)", `INSERT INTO pmo.installation (instance_id) VALUES (gen_random_uuid())`)
		mustFail(t, p.app, "DELETE (app)", `DELETE FROM pmo.installation`)
		mustFail(t, p.mig, "DELETE (migrator)", `DELETE FROM pmo.installation`)
		mustFail(t, p.mig, "TRUNCATE (migrator)", `TRUNCATE pmo.installation`)
		must(install.Run(ctx, p.app, dir, nil))
		_, err := db.MigrateDown(ctx, p.mig, migs, 13)
		must(err)
		var hash string
		must(p.app.QueryRow(ctx, `SELECT password_hash FROM pmo.users WHERE is_break_glass`).Scan(&hash))
		if auth.CheckPassword(hash, auth.InitialRootPassword) {
			t.Fatal("a senha inicial continua valendo sem a troca obrigatória")
		}
		_, err = db.MigrateUp(ctx, p.mig, migs)
		must(err)
	})
}
