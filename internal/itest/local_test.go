package itest

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/db"
	"pmo-si/internal/identity"
	"pmo-si/internal/mfa"
	"pmo-si/internal/settings"
	"pmo-si/internal/sso"
	"pmo-si/migrations"
)

const localOID = "77777777-7777-7777-7777-777777777777"

// Usuários locais no banco real (F9): criação, primeiro acesso, SSO ligado e desligado, vínculo e volta da 0022.
func TestLocalUsers(t *testing.T) {
	p := open(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	migs, err := db.Load(migrations.Files)
	must(err)
	_, err = db.MigrateDown(ctx, p.mig, migs, 0)
	must(err)
	_, err = db.MigrateUp(ctx, p.mig, migs)
	must(err)

	rec := audit.PgRecorder{Pool: p.app}
	users := auth.PgUsers{Pool: p.app}
	sessions := auth.PgSessions{Pool: p.app}
	params := settings.Store{Pool: p.app}
	st := identity.Store{Pool: p.app}
	box, _, err := mfa.LoadBox(privateDir(t))
	must(err)
	now := time.Now().UTC()
	a := &auth.Authenticator{Users: users, Audit: rec, Box: box, LocalOnly: true, LocalLogin: params.LocalLogin,
		Now: func() time.Time { return now }}
	provider := auth.PasswordProvider{A: a}
	login := func(email, pw string) error {
		_, err := provider.Authenticate(ctx, auth.Credentials{Email: email, Password: pw})
		return err
	}
	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("%s: %v", what, err)
		}
	}
	events := func(typ string) int {
		t.Helper()
		return count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = $1`, typ)
	}
	openSession := func(id int64) {
		t.Helper()
		_, s, err := auth.NewSession(id, now)
		must(err)
		s.MFAPending = true
		must(sessions.Create(ctx, s))
		got, found, err := sessions.Get(ctx, s.IDHash)
		if err != nil || !found || !got.MFAPending {
			t.Fatalf("sessão pendente: %+v %v", got, err)
		}
	}
	sessionsOf := func(id int64) int {
		return count(t, p.app, `SELECT count(*) FROM pmo.sessions WHERE user_id = $1`, id)
	}

	var root int64
	must(p.app.QueryRow(ctx, `INSERT INTO pmo.users (subject, display_name, email, password_hash, is_break_glass)
		VALUES ('root', 'root', $1, 'pbkdf2-sha256$x', true) RETURNING id`, auth.BreakGlassEmail).Scan(&root))
	who := identity.Actor{ID: root, BreakGlass: true}
	in := identity.UserInput{DisplayName: "Lia Campos", Email: "Lia.Campos@example.com"}
	lia, prov, _, err := st.CreateLocalUser(ctx, who, in)
	must(err)
	if _, _, _, err := st.CreateLocalUser(ctx, who, in); !errors.Is(err, identity.ErrDuplicate) {
		t.Fatalf("e-mail repetido: %v", err)
	}
	u, _, err := users.ByID(ctx, lia)
	must(err)
	if !u.Local || !u.MustChange || u.MFA || u.ExpiresAt == nil || u.PasswordHash == prov.Password {
		t.Fatalf("usuário criado: %+v", u)
	}

	const pw = "Senha-Local-Sintetica-1"
	must(login("lia.campos@example.com", prov.Password))
	openSession(lia)
	must(a.ChangePassword(ctx, lia, "", "", pw))
	if sessionsOf(lia) != 0 {
		t.Fatal("a troca deveria encerrar as sessões")
	}
	refused("provisória depois da troca", login(in.Email, prov.Password))

	enroll := func() []byte {
		t.Helper()
		secret, err := a.StartEnrollment(ctx, lia)
		must(err)
		again, err := a.StartEnrollment(ctx, lia)
		if err != nil || string(again) != string(secret) {
			t.Fatal("recarregar a tela trocou o segredo")
		}
		openSession(lia)
		must(a.ConfirmEnrollment(ctx, lia, mfa.Code(secret, now)))
		if sessionsOf(lia) != 0 {
			t.Fatal("o cadastro deveria encerrar as sessões da etapa anterior")
		}
		now = now.Add(time.Minute)
		return secret
	}
	secret := enroll()
	if n := count(t, p.app, `SELECT count(*) FROM pmo.user_mfa WHERE user_id = $1 AND position($2::bytea IN secret_enc) > 0`, lia, secret); n != 0 {
		t.Fatal("o segredo está em claro no banco")
	}
	if got, ok, err := st.GetUser(ctx, lia); err != nil || !ok || !got.Local || !got.MFA || got.MustChange || got.LastLogin == nil {
		t.Fatalf("tela do usuário: %+v %v", got, err)
	}

	t.Run("um código vale uma vez, mesmo com pedidos ao mesmo tempo", func(t *testing.T) {
		code := mfa.Code(secret, now)
		var wg sync.WaitGroup
		var mu sync.Mutex
		ok := 0
		for range 4 {
			wg.Go(func() {
				if a.VerifyCode(ctx, lia, code) == nil {
					mu.Lock()
					ok++
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		if ok != 1 {
			t.Fatalf("o mesmo código valeu %d vezes", ok)
		}
		now = now.Add(time.Minute)
		must(a.VerifyCode(ctx, lia, mfa.Code(secret, now)))
		now = now.Add(time.Minute)
	})

	t.Run("muitos códigos errados ao mesmo tempo param no limite", func(t *testing.T) {
		before := events(audit.Lockout)
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(func() { _ = a.VerifyCode(ctx, lia, "000000") })
		}
		wg.Wait()
		if n := events(audit.Lockout) - before; n != 1 {
			t.Fatalf("bloqueios: %d", n)
		}
		refused("código certo com a conta bloqueada", a.VerifyCode(ctx, lia, mfa.Code(secret, now)))
		if n := count(t, p.app, `SELECT failed_logins FROM pmo.users WHERE id = $1`, lia); n != 0 {
			t.Fatalf("depois do bloqueio nada mais é contado: %d", n)
		}
		now = now.Add(auth.LockDuration)
		must(a.VerifyCode(ctx, lia, mfa.Code(secret, now)))
		now = now.Add(time.Minute)
	})

	mgr := sso.New(params, privateDir(t), true, nil)
	admin := settings.Actor{ID: root, BreakGlass: true}
	conf := sso.Input{PublicURL: "http://localhost:8080", TenantID: "11111111-1111-1111-1111-111111111111",
		ClientID: "22222222-2222-2222-2222-222222222222", Secret: "segredo-sintetico", ExpiresOn: time.Now().AddDate(1, 0, 0).Format(time.DateOnly)}
	turnOn := func() {
		t.Helper()
		status, err := mgr.Status(ctx)
		must(err)
		must(mgr.MarkTested(ctx, admin, status.Version))
		must(mgr.SetEnabled(ctx, admin, true))
	}
	t.Run("ligar o SSO encerra as sessões e desligar devolve o acesso", func(t *testing.T) {
		if errs, err := mgr.Save(ctx, admin, conf); err != nil || len(errs) > 0 {
			t.Fatal(errs, err)
		}
		if status, err := mgr.Status(ctx); err != nil || status.LocalUsers != 1 {
			t.Fatalf("aviso da tela: %+v %v", status, err)
		}
		openSession(lia)
		openSession(root)
		turnOn()
		if sessionsOf(lia) != 0 || sessionsOf(root) != 1 {
			t.Fatal("só as sessões dos usuários locais são encerradas")
		}
		refused("SSO ligado", login(in.Email, pw))
		refused("código com o SSO ligado", a.VerifyCode(ctx, lia, mfa.Code(secret, now)))
		must(mgr.SetEnabled(ctx, admin, false))
		must(login(in.Email, pw))
		must(a.VerifyCode(ctx, lia, mfa.Code(secret, now)))
		now = now.Add(time.Minute)
		if events(settings.EvLocalBlock) != 1 || events(settings.EvLocalRelease) != 1 {
			t.Fatal("eventos do bloqueio e da liberação")
		}
	})
	t.Run("mudar a conexão também libera; segredo perdido, não", func(t *testing.T) {
		turnOn()
		lost := sso.New(params, privateDir(t), true, nil)
		if status, err := lost.Status(ctx); err != nil || status.Active() || !status.Enabled {
			t.Fatalf("servidor sem o segredo: %+v %v", status, err)
		}
		refused("segredo ausente", login(in.Email, pw))
		conf.ClientID, conf.Secret = "33333333-3333-3333-3333-333333333333", ""
		if errs, err := mgr.Save(ctx, admin, conf); err != nil || len(errs) > 0 {
			t.Fatal(errs, err)
		}
		must(login(in.Email, pw))
		if events(settings.EvLocalRelease) != 2 {
			t.Fatal("faltou o evento da liberação")
		}
	})

	t.Run("redefinir acesso", func(t *testing.T) {
		openSession(lia)
		if _, _, err := st.ResetAccess(ctx, who, root); !errors.Is(err, identity.ErrBreakGlass) {
			t.Fatalf("senha para a root: %v", err)
		}
		again, _, err := st.ResetAccess(ctx, who, lia)
		must(err)
		if sessionsOf(lia) != 0 || count(t, p.app, `SELECT count(*) FROM pmo.user_mfa WHERE user_id = $1`, lia) != 0 {
			t.Fatal("sessões e MFA deveriam sair juntos")
		}
		refused("senha antiga", login(in.Email, pw))
		must(login(in.Email, again.Password))
		must(a.ChangePassword(ctx, lia, "", "", pw))
		secret = enroll()
	})

	t.Run("regras no banco", func(t *testing.T) {
		mustFail(t, p.app, "root como usuário local", `UPDATE pmo.users SET local_login = true WHERE is_break_glass`)
		mustFail(t, p.app, "segredo fora do tamanho", `UPDATE pmo.user_mfa SET secret_enc = 'abc'`)
		mustFail(t, p.app, "validade sem senha provisória", `UPDATE pmo.users SET password_expires_at = now() WHERE id = $1`, lia)
	})

	t.Run("excluir apaga o acesso local", func(t *testing.T) {
		id, _, _, err := st.CreateLocalUser(ctx, who, identity.UserInput{DisplayName: "Saiu", Email: "saiu@example.com"})
		must(err)
		_, err = st.DeleteUser(ctx, who, id)
		must(err)
		if n := count(t, p.app, `SELECT count(*) FROM pmo.users WHERE id = $1 AND (local_login OR must_change_password OR password_hash IS NOT NULL)`, id); n != 0 {
			t.Fatal("sobrou acesso")
		}
	})

	t.Run("vincular à Microsoft preserva grupos e projetos", func(t *testing.T) {
		id, _, _, err := st.CreateLocalUser(ctx, who, identity.UserInput{DisplayName: "Vai para o SSO", Email: "sso@example.com"})
		must(err)
		group, _, err := st.CreateGroup(ctx, who, identity.GroupInput{Name: "Equipe local"})
		must(err)
		_, err = st.AddMember(ctx, who, group, id)
		must(err)
		if _, err := st.LinkMicrosoft(ctx, who, id, "abc"); !errors.Is(err, identity.ErrInvalid) {
			t.Fatalf("Object ID inválido: %v", err)
		}
		_, err = st.LinkMicrosoft(ctx, who, id, localOID)
		must(err)
		linked, found, err := users.BySubject(ctx, localOID)
		if err != nil || !found || linked.ID != id || linked.Local || linked.PasswordHash != "" {
			t.Fatalf("vínculo: %+v %v", linked, err)
		}
		if got, _, err := st.GetUser(ctx, id); err != nil || len(got.Groups) != 1 {
			t.Fatalf("grupos: %+v %v", got, err)
		}
		if _, err := st.LinkMicrosoft(ctx, who, id, localOID); !errors.Is(err, identity.ErrNotLocal) {
			t.Fatalf("vincular de novo: %v", err)
		}
		if _, _, err := st.ResetAccess(ctx, who, id); !errors.Is(err, identity.ErrNotLocal) {
			t.Fatalf("pessoa da Microsoft não volta a ser local: %v", err)
		}
		if _, err := st.LinkMicrosoft(ctx, who, lia, localOID); !errors.Is(err, identity.ErrDuplicate) {
			t.Fatalf("Object ID de outra pessoa: %v", err)
		}
	})

	t.Run("nada secreto na trilha", func(t *testing.T) {
		for _, v := range []string{pw, prov.Password, strings.ReplaceAll(mfa.Key(secret), " ", ""), mfa.Key(secret)} {
			if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE position($1 IN detail::text) > 0`, v); n != 0 {
				t.Fatal("senha ou chave na trilha")
			}
		}
	})

	t.Run("volta da 0022 tira o acesso local e as sessões", func(t *testing.T) {
		openSession(lia)
		_, err := db.MigrateDown(ctx, p.mig, migs, 21)
		must(err)
		if n := count(t, p.app, `SELECT count(*) FROM pmo.users WHERE id = $1 AND password_hash IS NULL`, lia); n != 1 || sessionsOf(lia) != 0 {
			t.Fatal("a volta deixou senha ou sessão")
		}
		_, err = db.MigrateUp(ctx, p.mig, migs)
		must(err)
	})
}
