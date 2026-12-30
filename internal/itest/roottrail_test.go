package itest

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/project"
	"pmo-si/internal/seed"
	"pmo-si/internal/settings"
)

// rootTrail acompanha o que a conta root deixa na trilha, pelo sistema inteiro e com o banco de verdade (14.3).
type rootTrail struct {
	*browser
	p    pools
	set  settings.Store
	last int64
}

func newRootTrail(t *testing.T, s site, p pools) *rootTrail {
	jar, _ := cookiejar.New(nil)
	b := &browser{site: s, c: &http.Client{Transport: s.srv.Client().Transport, Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	b.t = t
	r := &rootTrail{browser: b, p: p, set: settings.Store{Pool: p.app}}
	r.events()
	return r
}

// events devolve os registros novos da conta root e confere o que todos precisam ter.
func (r *rootTrail) events() []settings.Event {
	r.t.Helper()
	all, err := r.set.Events(context.Background(), settings.EventFilter{RootOnly: true}, 1000)
	if err != nil {
		r.t.Fatal(err)
	}
	var out []settings.Event
	for _, e := range all {
		if e.ID > r.last {
			out = append(out, e)
		}
	}
	if len(all) > 0 {
		r.last = all[0].ID
	}
	return out
}

// want confere que a ação gerou o evento com o resultado e os detalhes pedidos, e que todo registro novo tem data,
// ação, IP e identificador da requisição.
func (r *rootTrail) want(what, typ, result string, detail map[string]string) {
	r.t.Helper()
	found := false
	for _, e := range r.events() {
		if e.At.IsZero() || time.Since(e.At) > time.Minute || !e.BreakGlass || e.Method == "" || e.Path == "" || len(e.RequestID) != 32 {
			r.t.Errorf("%s: registro incompleto: %+v", what, e)
		}
		if ip, err := netip.ParseAddr(e.SourceIP); err != nil || !ip.IsLoopback() {
			r.t.Errorf("%s: IP %q", what, e.SourceIP)
		}
		if e.Type != typ {
			continue
		}
		ok := e.Result == result
		for k, v := range detail {
			ok = ok && e.Detail[k] == v
		}
		if !ok {
			r.t.Errorf("%s: %s %s %v, esperado %s %v", what, e.Type, e.Result, e.Detail, result, detail)
		}
		found = true
	}
	if !found {
		r.t.Errorf("%s: sem o evento %s", what, typ)
	}
}

func (r *rootTrail) signIn(password string) int {
	r.t.Helper()
	r.get("/login")
	code, _ := r.post("/login", url.Values{"email": {auth.BreakGlassEmail}, "password": {password}})
	return code
}

func rootTrailFlow(t *testing.T, p pools, users auth.PgUsers, creds []seed.Credential) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	id, _ := w.project("Projeto da trilha da root")
	first, err := seed.ResetBreakGlass(ctx, p.app, audit.PgRecorder{Pool: p.app})
	w.ok(err)
	s := newSite(t, p, users, creds)
	r := newRootTrail(t, s, p)
	const wrong, second, third = "senha-errada-sintetica-14", "Troca-Sintetica-Um-14", "Troca-Sintetica-Dois-14"
	seen := map[string]bool{} // cookies de sessão e tokens de formulário usados no teste
	remember := func() {
		u, _ := url.Parse(s.srv.URL)
		for _, c := range r.c.Jar.Cookies(u) {
			if len(c.Value) > 20 {
				seen[c.Value] = true
			}
		}
		if r.tok != "" {
			seen[r.tok] = true
		}
	}
	proj := itoa(id)
	onProject := func(more ...string) map[string]string {
		d := map[string]string{"project_id": proj}
		for i := 0; i+1 < len(more); i += 2 {
			d[more[i]] = more[i+1]
		}
		return d
	}
	const use = audit.BreakGlassUse
	run := func(name string, f func(t *testing.T)) {
		t.Run(name, func(t *testing.T) { r.t = t; f(t); remember() })
	}

	run("falha de login", func(*testing.T) {
		r.signIn(wrong)
		r.want("senha errada", audit.BreakGlassLogin, audit.Failure, nil)
		r.signIn("")
		r.want("senha vazia", audit.BreakGlassLogin, audit.Failure, nil) // sem ator, mas com a marca da root
	})
	run("login com sucesso", func(*testing.T) {
		r.signIn(first)
		r.want("login", audit.BreakGlassLogin, audit.Success, nil)
		r.get("/projetos/" + proj)
		r.want("página antes de trocar a senha provisória", use, audit.Denied, onProject("reason", "access_step"))
	})
	run("troca de senha", func(*testing.T) {
		r.get("/trocar-senha")
		r.events()
		r.post("/trocar-senha", url.Values{"password": {"curta"}, "confirm": {"curta"}})
		r.want("senha fraca", use, audit.Denied, nil)
		r.post("/trocar-senha", url.Values{"password": {second}, "confirm": {second}})
		r.want("troca", audit.RootPassword, audit.Success, nil)
		r.get("/trocar-senha")
		r.events()
		r.post("/trocar-senha", url.Values{"current": {wrong}, "password": {third}, "confirm": {third}})
		r.want("senha atual errada", use, audit.Denied, nil)
	})
	run("página acessada", func(*testing.T) {
		r.get("/projetos/" + proj)
		r.want("projeto", use, audit.Success, onProject("path", "/projetos/"+proj))
		r.get("/pagina-que-nao-existe?senha=" + wrong)
		r.want("endereço inexistente", use, audit.Failure, map[string]string{"path": "/pagina-que-nao-existe"})
		r.get("/lang?to=en-US&next=/")
		r.want("troca de idioma", use, audit.Success, map[string]string{"path": "/lang"})
		r.get("/lang?to=pt-BR&next=/")
		r.events()
		r.get("/" + strings.Repeat("x", 3000))
		r.want("endereço enorme", use, audit.Failure, nil)
	})
	run("alteração feita", func(t *testing.T) {
		r.get("/projetos/" + proj)
		r.events()
		if code, _ := r.post("/projetos/"+proj+"/acao", url.Values{"op": {string(project.OpPause)}, "seen": {project.StatusInProgress}, "reason": {"Motivo da pausa"}}); code != http.StatusSeeOther {
			t.Fatalf("pausa: %d", code)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE break_glass AND event_type LIKE 'project.%'
			AND result = 'success' AND detail->>'project_id' = $1 AND id > $2`, proj, r.last); n == 0 {
			t.Error("a alteração não tem registro próprio com o número do projeto")
		}
		r.want("pausa", use, audit.Success, onProject())
	})
	run("tentativa recusada", func(t *testing.T) {
		r.get("/projetos/" + proj)
		r.events()
		pause := url.Values{"op": {string(project.OpPause)}, "seen": {project.StatusInProgress}, "reason": {"De novo"}}
		if code, _ := r.post("/projetos/"+proj+"/acao", pause); code != http.StatusConflict {
			t.Errorf("pausar de novo: %d", code)
		}
		r.want("situação não permite", use, audit.Denied, onProject())
		r.post("/projetos/"+proj+"/acao", url.Values{"op": {"complete"}, "seen": {project.StatusPaused}, "reason": {"Direto"}})
		r.want("concluir sem aceite", use, audit.Denied, onProject())
		good := r.tok
		r.tok = "token-errado"
		r.read(r.c.PostForm(s.srv.URL+"/projetos/"+proj+"/acao", url.Values{"csrf": {"token-errado"}, "op": {string(project.OpResume)}}))
		r.tok = good
		r.want("formulário sem o token da sessão", use, audit.Denied, onProject("reason", "csrf"))
	})
	run("confirmação de senha", func(t *testing.T) {
		if _, err := p.app.Exec(ctx, `UPDATE pmo.sessions SET reauth_at = NULL`); err != nil {
			t.Fatal(err)
		}
		r.get("/admin/eventos")
		r.events()
		r.get("/admin/eventos.csv")
		r.want("exportar sem confirmar", use, audit.Denied, map[string]string{"reason": "reauth"})
		r.get("/reauth")
		r.events()
		r.post("/reauth", url.Values{"password": {wrong}, "next": {"/admin/eventos"}})
		r.want("confirmação errada", audit.ReauthEvent, audit.Failure, nil)
		r.post("/reauth", url.Values{"password": {second}, "next": {"/admin/eventos"}})
		r.want("confirmação", audit.ReauthEvent, audit.Success, nil)
	})
	run("saída", func(*testing.T) {
		r.get("/")
		r.events()
		r.post("/logout", url.Values{})
		r.want("saída", audit.Logout, audit.Success, nil)
	})

	t.Run("senhas e tokens fora da trilha", func(t *testing.T) {
		if len(seen) < 4 {
			t.Fatalf("só %d cookies e tokens para procurar", len(seen))
		}
		for _, secret := range []string{first, wrong, second, third} {
			seen[secret] = true
		}
		for secret := range seen {
			for _, table := range []string{"security_events", "siem_queue"} {
				if n := count(t, p.mig, `SELECT count(*) FROM pmo.`+table+` x WHERE position($1 in x::text) > 0`, secret); n != 0 {
					t.Errorf("%s: %d registros com uma senha ou token", table, n)
				}
			}
		}
	})
	t.Run("ninguém altera nem apaga", func(t *testing.T) {
		for _, pool := range []struct {
			name string
			p    pools
		}{{"aplicação", p}, {"migração", pools{app: p.mig}}} {
			mustFail(t, pool.p.app, pool.name+": alterar", `UPDATE pmo.security_events SET result = 'success' WHERE break_glass`)
			mustFail(t, pool.p.app, pool.name+": apagar", `DELETE FROM pmo.security_events WHERE break_glass`)
			mustFail(t, pool.p.app, pool.name+": esvaziar", `TRUNCATE pmo.security_events CASCADE`)
		}
	})
	t.Run("filtro da conta root", func(t *testing.T) {
		all, err := r.set.Events(ctx, settings.EventFilter{}, 100000)
		w.ok(err)
		root, err := r.set.Events(ctx, settings.EventFilter{RootOnly: true}, 100000)
		w.ok(err)
		n, unknown := 0, 0
		for _, e := range all {
			if e.BreakGlass {
				n++
			}
		}
		for _, e := range root {
			if !e.BreakGlass {
				t.Errorf("evento de outra pessoa: %+v", e)
			}
			if e.ActorID == 0 {
				unknown++
			}
		}
		if len(root) != n || n == len(all) || unknown == 0 {
			t.Errorf("filtro: %d da root, %d esperados, %d no total, %d sem ator", len(root), n, len(all), unknown)
		}
	})
}
