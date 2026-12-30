// Package itest roda os testes de integração no banco pmo_si_test (G3 §8).
// Sem PMO_TEST_DATABASE_URL e PMO_TEST_MIGRATE_DATABASE_URL, os testes são pulados.
package itest

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/db"
	"pmo-si/internal/identity"
	"pmo-si/internal/rbac"
	"pmo-si/internal/seed"
	"pmo-si/migrations"
)

type pools struct{ app, mig *pgxpool.Pool }

func open(t *testing.T) pools {
	t.Helper()
	appURL, migURL := os.Getenv("PMO_TEST_DATABASE_URL"), os.Getenv("PMO_TEST_MIGRATE_DATABASE_URL")
	if appURL == "" || migURL == "" {
		t.Skip("PULADO: defina PMO_TEST_DATABASE_URL e PMO_TEST_MIGRATE_DATABASE_URL (banco pmo_si_test)")
	}
	ctx := context.Background()
	app, err := db.Open(ctx, appURL)
	if err != nil {
		t.Fatal(err)
	}
	mig, err := db.Open(ctx, migURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close(); mig.Close() })
	return pools{app, mig}
}

func mustFail(t *testing.T, p *pgxpool.Pool, what, sql string, args ...any) {
	t.Helper()
	if _, err := p.Exec(context.Background(), sql, args...); err == nil {
		t.Errorf("deveria falhar: %s", what)
	} else {
		var pe *pgconn.PgError
		if !errors.As(err, &pe) {
			t.Errorf("%s: erro inesperado %v", what, err)
		}
	}
}

func count(t *testing.T, p *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := p.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const matrixSQL = `SELECT count(*) FROM pmo.role_permissions`

func TestIntegration(t *testing.T) {
	p := open(t)
	ctx := context.Background()
	migs, err := db.Load(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	rec := audit.PgRecorder{Pool: p.app}

	t.Run("migração sobe, desce e sobe de novo", func(t *testing.T) {
		if _, err := db.MigrateDown(ctx, p.mig, migs, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := db.MigrateUp(ctx, p.mig, migs); err != nil {
			t.Fatal(err)
		}
		if n := count(t, p.mig, matrixSQL); n != 22 {
			t.Fatalf("role_permissions = %d, esperado 22", n)
		}
		if _, err := db.MigrateDown(ctx, p.mig, migs, 0); err != nil {
			t.Fatal(err)
		}
		if n := count(t, p.mig, `SELECT count(*) FROM pg_tables WHERE schemaname='pmo' AND tablename <> 'schema_migrations'`); n != 0 {
			t.Fatalf("volta deixou %d tabelas", n)
		}
		if _, err := db.MigrateUp(ctx, p.mig, migs); err != nil {
			t.Fatal(err)
		}
		if n := count(t, p.mig, matrixSQL); n != 22 {
			t.Fatalf("role_permissions = %d após nova ida", n)
		}
	})

	t.Run("migração alterada depois de aplicada é recusada", func(t *testing.T) {
		changed := append([]db.Migration(nil), migs...)
		changed[0].Checksum = []byte("outro")
		if _, err := db.MigrateUp(ctx, p.mig, changed); err == nil {
			t.Fatal("executor aceitou arquivo alterado")
		}
	})

	t.Run("admin nunca recebe project.approve", func(t *testing.T) {
		mustFail(t, p.mig, "admin + project.approve",
			`INSERT INTO pmo.role_permissions SELECT id, 'project.approve' FROM pmo.roles WHERE code='admin'`)
	})

	t.Run("nenhuma tabela liga usuário a papel ou permissão", func(t *testing.T) {
		n := count(t, p.mig, `SELECT count(*) FROM information_schema.columns
			WHERE table_schema='pmo' AND column_name='user_id'
			AND table_name IN ('roles','group_roles','permissions','role_permissions')`)
		if n != 0 {
			t.Fatalf("%d colunas user_id em tabelas de papel/permissão", n)
		}
	})

	var creds []seed.Credential
	t.Run("seed e root", func(t *testing.T) {
		creds, err = seed.Apply(ctx, p.app, rec)
		if err != nil || len(creds) != 6 {
			t.Fatalf("seed falhou: %v", err)
		}
		if _, err := seed.ResetBreakGlass(ctx, p.app, rec); err != nil {
			t.Fatal(err)
		}
		if _, err := seed.ResetBreakGlass(ctx, p.app, rec); err != nil {
			t.Fatalf("segundo reset deveria só trocar a senha: %v", err)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.users WHERE must_change_password AND is_break_glass`); n != 1 {
			t.Fatal("reset deveria exigir a troca da senha (5.2)")
		}
	})

	t.Run("root protegido no banco", func(t *testing.T) {
		mustFail(t, p.mig, "apagar root", `DELETE FROM pmo.users WHERE is_break_glass`)
		mustFail(t, p.mig, "desativar root", `UPDATE pmo.users SET active=false WHERE is_break_glass`)
		mustFail(t, p.mig, "trocar subject do root", `UPDATE pmo.users SET subject='x' WHERE is_break_glass`)
		mustFail(t, p.mig, "promover a root", `UPDATE pmo.users SET is_break_glass=true WHERE subject='ana.prado'`)
		mustFail(t, p.mig, "segundo root", `INSERT INTO pmo.users (subject, display_name, email, password_hash, is_break_glass)
			VALUES ('root2','r','r2@pmo-si.invalid','pbkdf2-sha256$x',true)`)
		mustFail(t, p.mig, "troca obrigatória para quem não é root (0014)", `UPDATE pmo.users SET must_change_password=true WHERE subject='ana.prado'`)
		mustFail(t, p.mig, "truncate users", `TRUNCATE pmo.users CASCADE`)
	})

	t.Run("log de segurança imutável", func(t *testing.T) {
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events`); n == 0 {
			t.Fatal("nenhum evento gravado")
		}
		mustFail(t, p.app, "UPDATE no log (app)", `UPDATE pmo.security_events SET result='success'`)
		mustFail(t, p.app, "DELETE no log (app)", `DELETE FROM pmo.security_events`)
		mustFail(t, p.mig, "DELETE no log (migrator)", `DELETE FROM pmo.security_events`)
		mustFail(t, p.mig, "TRUNCATE no log (migrator)", `TRUNCATE pmo.security_events`)
	})

	t.Run("aplicação sem DDL e sem apagar usuários", func(t *testing.T) {
		mustFail(t, p.app, "CREATE TABLE", `CREATE TABLE pmo.x (id int)`)
		mustFail(t, p.app, "DROP TABLE", `DROP TABLE pmo.sessions`)
		mustFail(t, p.app, "ALTER TABLE", `ALTER TABLE pmo.users ADD COLUMN x int`)
		mustFail(t, p.app, "DELETE users", `DELETE FROM pmo.users WHERE subject='diego.ramos'`)
		mustFail(t, p.app, "DELETE groups", `DELETE FROM pmo.groups WHERE name='Observadores'`)
	})

	users := auth.PgUsers{Pool: p.app}
	t.Run("permissões pela cadeia de grupos", func(t *testing.T) {
		res := rbac.Resolver{Pool: p.app}
		perms := func(subject string) rbac.Set {
			u, _, err := users.BySubject(ctx, subject)
			if err != nil {
				t.Fatal(err)
			}
			s, err := res.Permissions(ctx, u.ID, u.BreakGlass)
			if err != nil {
				t.Fatal(err)
			}
			return s
		}
		if !perms("ana.prado").Has(rbac.ProjectApprove) {
			t.Error("aprovadora sem project.approve")
		}
		admin := perms("fabio.lins")
		if admin.Has(rbac.ProjectApprove) || !admin.Has(rbac.AdminAccess) {
			t.Error("admin com permissões erradas")
		}
		if perms("elisa.faria").Has(rbac.ProjectCreate) {
			t.Error("leitora não pode criar projeto")
		}
		if !perms("root").Has(rbac.ProjectApprove) {
			t.Error("root deveria ter tudo")
		}
		for _, s := range []string{"ana.prado", "bruno.teles", "carla.nunes", "diego.ramos", "elisa.faria", "fabio.lins"} {
			if s != "ana.prado" && s != "bruno.teles" && perms(s).Has(rbac.ProjectApprove) {
				t.Errorf("%s herdou project.approve", s)
			}
		}
	})

	t.Run("login, bloqueio e sessão ponta a ponta", func(t *testing.T) {
		a := &auth.Authenticator{Users: users, Audit: rec}
		p2 := auth.PasswordProvider{A: a}
		carla := creds[2]
		if _, err := p2.Authenticate(ctx, auth.Credentials{Email: carla.Email, Password: carla.Password}); err != nil {
			t.Fatalf("login do seed falhou: %v", err)
		}
		diego := creds[3]
		for range auth.MaxFailures {
			_, _ = p2.Authenticate(ctx, auth.Credentials{Email: diego.Email, Password: "errada"})
		}
		if _, err := p2.Authenticate(ctx, auth.Credentials{Email: diego.Email, Password: diego.Password}); err == nil {
			t.Fatal("conta deveria estar bloqueada")
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type='auth.lockout'`); n < 1 {
			t.Fatal("faltou evento de bloqueio")
		}
		u, _, _ := users.BySubject(ctx, "carla.nunes")
		sessions := auth.PgSessions{Pool: p.app}
		tok, s, _ := auth.NewSession(u.ID, time.Now().UTC())
		if err := sessions.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
		got, found, err := sessions.Get(ctx, auth.HashToken(tok))
		if err != nil || !found || got.UserID != u.ID {
			t.Fatalf("sessão não encontrada: %v", err)
		}
		if err := sessions.Delete(ctx, got.IDHash); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("edição de identidade (1.1b)", func(t *testing.T) { identityFlow(t, p, users) })
	t.Run("cadastro e aprovação (1.2)", func(t *testing.T) { projectFlow(t, p, users) })
	t.Run("condução do projeto (1.3)", func(t *testing.T) { lifecycleFlow(t, p, users) })
	t.Run("etapas e atividades (1.4)", func(t *testing.T) { planFlow(t, p, users) })
	t.Run("meus itens e início (1.5)", func(t *testing.T) { mineFlow(t, p, users) })
	t.Run("retratos e limites (2.1)", func(t *testing.T) { snapshotFlow(t, p, users) })
	t.Run("dependências (2.2)", func(t *testing.T) { depsFlow(t, p, users) })
	t.Run("alertas (2.3 e 3.2)", func(t *testing.T) { notifyFlow(t, p, users) })
	t.Run("modelos, referência e responsável (2.4 e 8.5)", func(t *testing.T) { extrasFlow(t, p, users) })
	t.Run("visão geral da Administração (8.1)", func(t *testing.T) { overviewFlow(t, p, users) })
	t.Run("trilha de auditoria (8.2)", func(t *testing.T) { auditFlow(t, p, users) })
	t.Run("SIEM, eventos, TV e exclusão (4.1 e 4.2)", func(t *testing.T) { deleteFlow(t, p, users) })
	t.Run("comentários (7.2)", func(t *testing.T) { commentFlow(t, p, users) })
	t.Run("rascunho restrito (7.5)", func(t *testing.T) { draftFlow(t, p, users, creds) })
	t.Run("risco (7.4)", func(t *testing.T) { riskFlow(t, p, users) })
	t.Run("ficha, evidência e importação (F6)", func(t *testing.T) { phase6Flow(t, p, users) })
	t.Run("devolver, retirar, trocar aprovador, reabrir e duplicar (F10)", func(t *testing.T) { correctionFlow(t, p, users) })
	t.Run("acesso por projeto (8.3)", func(t *testing.T) { accessFlow(t, p, users, creds) })
	t.Run("rascunho cancelado (12.1)", func(t *testing.T) { cancelledDraftFlow(t, p, users, creds) })
	t.Run("pedido de prazo (14.1)", func(t *testing.T) { dueRequestFlow(t, p, users, creds) })
	t.Run("aceite da entrega (14.2)", func(t *testing.T) { acceptanceFlow(t, p, users, creds) })
	t.Run("trilha da root (14.3)", func(t *testing.T) { rootTrailFlow(t, p, users, creds) })
	t.Run("dossiê (14.4)", func(t *testing.T) { dossierFlow(t, p, users, creds) })
	t.Run("antivírus (14.5)", func(t *testing.T) { antivirusFlow(t, p, users, creds) })
	t.Run("conta bloqueada (12.3)", func(t *testing.T) { unlockFlow(t, p, users, creds) })
	t.Run("envio de e-mail (F15)", func(t *testing.T) { mailFlow(t, p, users) })
}

// identityFlow cobre o plano F1.1b §6: mudança e evento juntos, regras P1, P3, P4 e o aviso da D4.
func identityFlow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	st := identity.Store{Pool: p.app}
	byS := func(subject string) auth.UserRecord {
		u, found, err := users.BySubject(ctx, subject)
		if err != nil || !found {
			t.Fatalf("%s não encontrado: %v", subject, err)
		}
		return u
	}
	groupID := func(name string) int64 {
		var id int64
		if err := p.app.QueryRow(ctx, `SELECT id FROM pmo.groups WHERE name = $1`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	events := func(ty, result string) int {
		return count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = $1 AND result = $2`, ty, result)
	}
	fabio, root := byS("fabio.lins"), byS("root")
	asFabio, asRoot := identity.Actor{ID: fabio.ID}, identity.Actor{ID: root.ID, BreakGlass: true}
	adminG, gestaoG := groupID("Administração"), groupID("Gestão SI")

	gid, _, err := st.CreateUser(ctx, asFabio, identity.UserInput{Subject: "gabriel.souza", DisplayName: "Gabriel Souza", Email: "gabriel.souza@example.com"})
	if err != nil {
		t.Fatalf("criar usuário: %v", err)
	}
	if n := count(t, p.app, `SELECT count(*) FROM pmo.users WHERE id = $1 AND password_hash IS NULL`, gid); n != 1 {
		t.Error("D3 = C: usuário novo deveria ficar sem senha local")
	}
	if events(identity.EvUserCreate, "success") != 1 {
		t.Error("faltou evento de criação")
	}
	before := count(t, p.app, `SELECT count(*) FROM pmo.security_events`)
	if _, _, err := st.CreateUser(ctx, asFabio, identity.UserInput{Subject: "outro", DisplayName: "Outro", Email: "GABRIEL.SOUZA@example.com"}); !errors.Is(err, identity.ErrDuplicate) {
		t.Errorf("e-mail repetido: %v", err)
	}
	if count(t, p.app, `SELECT count(*) FROM pmo.security_events`) != before {
		t.Error("falha de gravação não pode deixar evento de sucesso (rollback)")
	}

	t.Run("P1: root intocável", func(t *testing.T) {
		if _, err := st.UpdateUser(ctx, asFabio, root.ID, identity.UserInput{DisplayName: "x", Email: "x@example.com"}); !errors.Is(err, identity.ErrBreakGlass) {
			t.Errorf("editar root: %v", err)
		}
		if _, err := st.SetActive(ctx, asRoot, root.ID, false); !errors.Is(err, identity.ErrBreakGlass) {
			t.Errorf("desativar root: %v", err)
		}
		if _, err := st.AddMember(ctx, asFabio, adminG, root.ID); !errors.Is(err, identity.ErrBreakGlass) {
			t.Errorf("root em grupo: %v", err)
		}
		if events(identity.EvUserUpdate, "denied") < 1 || events(identity.EvMembershipAdd, "denied") < 1 {
			t.Error("recusas deveriam virar evento denied")
		}
	})

	t.Run("P4 e P3: próprio acesso e último administrador", func(t *testing.T) {
		if _, err := st.RemoveMember(ctx, asFabio, adminG, fabio.ID); !errors.Is(err, identity.ErrSelfLockout) {
			t.Errorf("tirar a si mesmo: %v", err)
		}
		if _, err := st.SetActive(ctx, asFabio, fabio.ID, false); !errors.Is(err, identity.ErrSelfLockout) {
			t.Errorf("desativar a si mesmo: %v", err)
		}
		if _, err := st.RemoveMember(ctx, asRoot, adminG, fabio.ID); !errors.Is(err, identity.ErrLastAdmin) {
			t.Errorf("tirar o último admin: %v", err)
		}
		if _, err := st.RevokeRole(ctx, asRoot, adminG, identity.RoleAdmin); !errors.Is(err, identity.ErrLastAdmin) {
			t.Errorf("tirar o papel do último admin: %v", err)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.user_groups WHERE user_id = $1 AND group_id = $2`, fabio.ID, adminG); n != 1 {
			t.Error("recusa não pode deixar mudança gravada")
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE result = 'denied' AND detail->>'reason' = 'last_admin'`); n < 2 {
			t.Error("faltou evento com o motivo last_admin")
		}
	})

	t.Run("D4 = B: Administrador + Aprovador permitido com aviso", func(t *testing.T) {
		if _, err := st.AddMember(ctx, asFabio, adminG, gid); err != nil {
			t.Fatal(err)
		}
		res, err := st.AddMember(ctx, asFabio, gestaoG, gid)
		if err != nil || len(res.AdminApprover) != 1 || res.AdminApprover[0] != gid {
			t.Fatalf("aviso da combinação: %v %+v", err, res)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = $1 AND detail ? 'admin_approver_users'`, identity.EvMembershipAdd); n != 1 {
			t.Error("evento deveria registrar a combinação")
		}
		if _, err := st.AddMember(ctx, asFabio, gestaoG, gid); !errors.Is(err, identity.ErrNoChange) {
			t.Errorf("incluir de novo: %v", err)
		}
	})

	t.Run("desativar encerra sessões; com dois admins, tirar um é permitido", func(t *testing.T) {
		_, sess, _ := auth.NewSession(gid, time.Now().UTC())
		if err := (auth.PgSessions{Pool: p.app}).Create(ctx, sess); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SetActive(ctx, asFabio, gid, false); err != nil {
			t.Fatal(err)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.sessions WHERE user_id = $1`, gid); n != 0 {
			t.Error("sessões do usuário desativado continuam")
		}
		if _, err := st.SetActive(ctx, asFabio, gid, true); err != nil {
			t.Fatal(err)
		}
		if _, err := st.RemoveMember(ctx, asRoot, adminG, gid); err != nil {
			t.Errorf("com dois admins, tirar um deveria passar: %v", err)
		}
	})

	t.Run("grupos e papéis", func(t *testing.T) {
		g, _, err := st.CreateGroup(ctx, asFabio, identity.GroupInput{Name: "Resposta a incidentes"})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := st.CreateGroup(ctx, asFabio, identity.GroupInput{Name: "resposta a INCIDENTES"}); !errors.Is(err, identity.ErrDuplicate) {
			t.Errorf("nome repetido: %v", err)
		}
		if _, err := st.UpdateGroup(ctx, asFabio, g, identity.GroupInput{Name: "Resposta a incidentes", Description: "Plantão"}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.GrantRole(ctx, asFabio, g, "reader"); err != nil {
			t.Fatal(err)
		}
		if _, err := st.GrantRole(ctx, asFabio, g, "reader"); !errors.Is(err, identity.ErrNoChange) {
			t.Errorf("papel repetido: %v", err)
		}
		if _, err := st.GrantRole(ctx, asFabio, g, "root"); !errors.Is(err, identity.ErrInvalid) {
			t.Errorf("papel fora do catálogo: %v", err)
		}
		d, found, err := st.GetGroup(ctx, g)
		if err != nil || !found || d.Description != "Plantão" || len(d.Roles) != 1 {
			t.Fatalf("grupo lido errado: %v %+v", err, d)
		}
		for _, c := range d.Candidates {
			if c.ID == root.ID {
				t.Error("root não pode aparecer como candidato a grupo")
			}
		}
		if _, err := st.RevokeRole(ctx, asFabio, g, "reader"); err != nil {
			t.Fatal(err)
		}
		if events(identity.EvGroupRoleGrant, "success") < 1 || events(identity.EvGroupRoleRevoke, "success") < 1 {
			t.Error("faltaram eventos de papel")
		}
	})

	t.Run("P5: autoatribuição configurável (migração 0002)", func(t *testing.T) {
		st0, err := st.GetSettings(ctx)
		if err != nil || st0.AllowSelfAssign {
			t.Fatalf("D6 = A: deveria começar desligada: %v %+v", err, st0)
		}
		if _, err := st.AddMember(ctx, asFabio, gestaoG, fabio.ID); !errors.Is(err, identity.ErrSelfAssign) {
			t.Errorf("incluir a si mesmo com a opção desligada: %v", err)
		}
		if _, err := st.GrantRole(ctx, asFabio, adminG, "reader"); !errors.Is(err, identity.ErrSelfAssign) {
			t.Errorf("papel no próprio grupo com a opção desligada: %v", err)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE result = 'denied' AND detail->>'reason' = 'self_assign'`); n != 2 {
			t.Errorf("eventos self_assign: %d", n)
		}
		if _, err := st.SetSelfAssign(ctx, asFabio, true); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SetSelfAssign(ctx, asFabio, true); !errors.Is(err, identity.ErrNoChange) {
			t.Errorf("ligar de novo: %v", err)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = $1
			AND detail->>'from' = 'false' AND detail->>'to' = 'true'`, identity.EvSettingsUpdate); n != 1 {
			t.Error("evento da configuração sem antes e depois")
		}
		res, err := st.AddMember(ctx, asFabio, gestaoG, fabio.ID)
		if err != nil || len(res.AdminApprover) != 1 {
			t.Errorf("com a opção ligada deveria passar, com aviso D4: %v %+v", err, res)
		}
		if _, err := st.RemoveMember(ctx, asFabio, gestaoG, fabio.ID); err != nil {
			t.Errorf("S8: remover a si mesmo de grupo sem admin deveria passar: %v", err)
		}
		if _, err := st.SetSelfAssign(ctx, asRoot, false); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("0002: linha única e protegida", func(t *testing.T) {
		mustFail(t, p.app, "INSERT (app)", `INSERT INTO pmo.identity_settings (id, allow_self_assign) VALUES (true, true)`)
		mustFail(t, p.app, "DELETE (app)", `DELETE FROM pmo.identity_settings`)
		mustFail(t, p.mig, "segunda linha", `INSERT INTO pmo.identity_settings (id, allow_self_assign) VALUES (false, true)`)
		mustFail(t, p.mig, "DELETE (migrator)", `DELETE FROM pmo.identity_settings`)
		mustFail(t, p.mig, "TRUNCATE (migrator)", `TRUNCATE pmo.identity_settings`)
		if n := count(t, p.app, `SELECT count(*) FROM pmo.identity_settings`); n != 1 {
			t.Errorf("linhas de configuração: %d", n)
		}
	})

	t.Run("eventos sem dados pessoais (S5)", func(t *testing.T) {
		n := count(t, p.app, `SELECT count(*) FROM pmo.security_events
			WHERE event_type LIKE 'identity.%' AND (detail::text ILIKE '%@%' OR detail::text ILIKE '%Gabriel%')`)
		if n != 0 {
			t.Errorf("%d eventos com e-mail ou nome", n)
		}
	})
}
