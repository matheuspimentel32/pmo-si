package itest

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/notify"
	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
	"pmo-si/internal/seed"
	"pmo-si/internal/settings"
	"pmo-si/internal/web"
)

// site é o sistema inteiro sobre o banco de teste, com uma sessão por pessoa.
type site struct {
	t     *testing.T
	srv   *httptest.Server
	creds map[string]string
}

func newSite(t *testing.T, p pools, users auth.PgUsers, creds []seed.Credential) site {
	return newSiteWith(t, p, users, creds, testScanner{})
}

// newSiteWith sobe o site com o antivírus dado; nil = não configurado.
func newSiteWith(t *testing.T, p pools, users auth.PgUsers, creds []seed.Credential, scanner project.Scanner) site {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	rec := audit.PgRecorder{Pool: p.app}
	a := &auth.Authenticator{Users: users, Audit: rec}
	st := project.Store{Pool: p.app, Scanner: scanner}
	deps := web.Deps{Provider: auth.PasswordProvider{A: a}, Auth: a, Users: users, Sessions: auth.PgSessions{Pool: p.app},
		Perms: rbac.Resolver{Pool: p.app}, Audit: rec, Logger: log, Projects: st, Settings: settings.Store{Pool: p.app},
		Notify: notify.Store{Pool: p.app, Projects: st}}
	if scanner != nil {
		deps.Antivirus = scanner
	}
	h, err := web.New(deps)
	if err != nil {
		t.Fatal(err)
	}
	s := site{t, httptest.NewTLSServer(h), map[string]string{}}
	t.Cleanup(s.srv.Close)
	for _, c := range creds {
		s.creds[c.Email] = c.Password
	}
	return s
}

var tokenRe = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

type browser struct {
	site
	c   *http.Client
	tok string
}

func (s site) login(name string) *browser {
	s.t.Helper()
	jar, _ := cookiejar.New(nil)
	b := &browser{site: s, c: &http.Client{Transport: s.srv.Client().Transport, Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	email := name + "@example.com"
	b.get("/login")
	if code, _ := b.post("/login", url.Values{"email": {email}, "password": {s.creds[email]}}); code != http.StatusSeeOther {
		s.t.Fatalf("login de %s: %d", name, code)
	}
	b.get("/")
	return b
}

func (b *browser) read(resp *http.Response, err error) (int, string) {
	b.t.Helper()
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if m := tokenRe.FindSubmatch(body); m != nil {
		b.tok = string(m[1])
	}
	return resp.StatusCode, string(body)
}

func (b *browser) get(path string) (int, string) { return b.read(b.c.Get(b.srv.URL + path)) }

func (b *browser) post(path string, f url.Values) (int, string) {
	f.Set("csrf", b.tok)
	return b.read(b.c.PostForm(b.srv.URL+path, f))
}

// draftFlow cobre o plano F7.5 pela tela, com o banco de verdade: cada papel, antes e depois do envio.
func draftFlow(t *testing.T, p pools, users auth.PgUsers, creds []seed.Credential) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	s := newSite(t, p, users, creds)
	if _, err := p.app.Exec(ctx, `UPDATE pmo.users SET failed_logins = 0, locked_until = NULL`); err != nil { // um teste anterior bloqueia o Diego
		t.Fatal(err)
	}
	const title = "F7.5: segredo do rascunho"
	in := project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: title, Objective: "Objetivo", OwnerID: w.carla, ApproverID: w.ana, Due: w.due}
	id, err := w.st.Create(ctx, as(w.diego), in)
	w.ok(err)
	w.ok(w.st.AddComment(ctx, as(w.diego), id, "Comentário no rascunho"))
	base := "/projetos/" + itoa(id)
	denied := func() int {
		return count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'access.denied' AND detail->>'reason' = 'draft'`)
	}

	// Alerta do comentário criado quando Carla era a responsável; depois ela deixa de ser.
	n := notify.Store{Pool: p.app, Projects: w.st, Now: func() time.Time { return project.Today(time.Now()).AddDate(0, 0, 60).Add(15 * time.Hour) }}
	if _, err := p.mig.Exec(ctx, `ALTER TABLE pmo.outbox DISABLE TRIGGER USER; DELETE FROM pmo.outbox; ALTER TABLE pmo.outbox ENABLE TRIGGER USER`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.app.Exec(ctx, `INSERT INTO pmo.outbox (channel, user_id, kind, lang, items, dedupe_key)
		VALUES ('email', $1, 'daily', 'pt-BR', jsonb_build_array(jsonb_build_object('event', 'comment', 'project_id', $2::bigint)), 'teste-f75')`, w.carla, id); err != nil {
		t.Fatal(err)
	}
	seen := func(viewer project.Actor, user int64) string {
		t.Helper()
		ms, err := n.Messages(ctx, viewer, user, 1)
		w.ok(err)
		if len(ms) != 1 || len(ms[0].Items) != 1 {
			t.Fatalf("alerta: %+v", ms)
		}
		return ms[0].Items[0].Project
	}
	if seen(as(w.carla), w.carla) != title || seen(w.root, 0) != title || seen(as(w.fab), 0) != "" {
		t.Error("título no alerta: só para envolvidos e root")
	}

	people := map[string]*browser{}
	for name, involved := range map[string]bool{"diego.ramos": true, "carla.nunes": true, "ana.prado": true,
		"bruno.teles": false /* substituto de Ana */, "elisa.faria": false, "fabio.lins": false} {
		b := s.login(name)
		people[name] = b
		want := http.StatusNotFound
		if involved {
			want = http.StatusOK
		}
		for _, path := range []string{"", "/exportar", "/exportar.csv"} {
			if code, body := b.get(base + path); code != want || !involved && strings.Contains(body, title) {
				t.Errorf("%s em %q no rascunho: %d", name, path, code)
			}
		}
		if !involved {
			before := denied()
			if code, _ := b.post(base+"/comentarios", url.Values{"body": {"Intruso"}}); code != want {
				t.Errorf("%s comenta no rascunho: %d", name, code)
			}
			if denied() != before+1 {
				t.Errorf("%s: recusa sem evento", name)
			}
		}
		for _, path := range []string{"/", "/projetos", "/projetos?q=segredo", "/arquivados", "/travando", "/meus-itens", "/alertas"} {
			if _, body := b.get(path); !involved && strings.Contains(body, title) {
				t.Errorf("%s vê o título do rascunho em %s", name, path)
			}
		}
	}
	if code, _ := people["bruno.teles"].post("/aprovacoes/"+itoa(id), url.Values{"decision": {"approve"}, "reason": {"Tentativa"}}); code != http.StatusNotFound {
		t.Errorf("substituto decide rascunho: %d", code)
	}
	if code, _ := people["bruno.teles"].post(base+"/editar", url.Values{"action": {"draft"}, "title": {"X"}}); code != http.StatusNotFound {
		t.Errorf("substituto edita rascunho: %d", code)
	}
	if n := count(t, p.app, `SELECT count(*) FROM pmo.project_comments WHERE project_id = $1`, id); n != 1 {
		t.Errorf("comentários no rascunho: %d", n)
	}

	in.OwnerID = w.diego
	w.ok(w.st.UpdateDraft(ctx, as(w.diego), id, in, false))
	if code, _ := people["carla.nunes"].get(base); code != http.StatusNotFound {
		t.Errorf("quem deixou de ser responsável: %d", code)
	}
	if _, body := people["carla.nunes"].get("/alertas"); strings.Contains(body, title) || !strings.Contains(body, "projeto restrito") {
		t.Error("alerta antigo não pode mostrar o título a quem saiu do rascunho")
	}

	undo := p.fill(t, id, w.diego)
	w.ok(w.st.Submit(ctx, as(w.diego), id))
	undo()
	for name, b := range people {
		for _, path := range []string{"", "/exportar", "/exportar.csv"} {
			if code, _ := b.get(base + path); code != http.StatusOK {
				t.Errorf("%s em %q depois do envio: %d", name, path, code)
			}
		}
	}
}
