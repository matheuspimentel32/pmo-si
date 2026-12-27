package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/settings"
)

func (m *memSettings) GetSIEM(context.Context) (settings.SIEM, error) { return m.siem, nil }
func (m *memSettings) SetSIEM(_ context.Context, _ settings.Actor, c settings.SIEM) error {
	if !c.Valid() {
		return settings.ErrInvalid
	}
	m.siem = c
	return nil
}
func (m *memSettings) SIEMQueue(context.Context, int) ([]settings.SIEMMessage, error) {
	return []settings.SIEMMessage{{ID: 1, Payload: `{"x":"<b>"}`}}, nil
}
func (m *memSettings) Events(_ context.Context, f settings.EventFilter, limit int) ([]settings.Event, error) {
	m.filter = f
	out := make([]settings.Event, limit)
	for i := range out {
		out[i] = settings.Event{ID: int64(1000 - i), Type: "auth.login", Result: "success", Severity: "info", SourceIP: "10.0.0.9", Actor: "Ana <b>", Detail: map[string]string{"b": "2", "a": "<i>"}}
	}
	return out, nil
}

func (m *memSettings) EventActors(context.Context) ([]settings.EventActor, error) {
	return []settings.EventActor{{ID: 3, Name: "Carla <i>"}}, nil
}

func sampleEvents() eventsData {
	return eventsData{Next: "/admin/eventos?before=5", Categories: settings.SIEMCategories, Severities: settings.Severities, Results: []string{"success", "failure", "denied"},
		Items: []eventView{{Event: settings.Event{Type: "auth.login", Result: "denied", Severity: "critical", Method: "GET", Path: "/x", RequestID: "ab", BreakGlass: true}, What: "Login", Fields: []labelled{{"a", "b"}}}}}
}

// adminEnv entra como administrador com todas as permissões de Administração.
func adminEnv(t *testing.T) (*env, *http.Client, string) {
	t.Helper()
	e := newEnv(t)
	e.users.perms[6] = append(e.users.perms[6], "admin.params.manage", "admin.siem.manage", "admin.audit.view")
	c := e.client(t)
	tok := e.login(t, c, "fabio.lins@example.com")
	reauth(t, e, c, tok)
	return e, c, tok
}

func TestEventsScreen(t *testing.T) {
	e, c, _ := adminEnv(t)
	_, body := get(t, c, e.srv.URL+"/admin/eventos?category=auth&result=denied&before=77")
	wantAll(t, body, "Ana &lt;b&gt;", "<dt>a</dt><dd>&lt;i&gt;</dd>", "before=901", `value="auth" selected`, "Login realizado", "10.0.0.9")
	if e.settings.filter != (settings.EventFilter{Category: "auth", Result: "denied", Before: 77}) {
		t.Errorf("filtro: %+v", e.settings.filter)
	}
	get(t, c, e.srv.URL+"/admin/eventos?category="+url.QueryEscape("x' OR 1=1"))
	if e.settings.filter.Category != "auth" {
		t.Errorf("filtro inválido não chega ao banco: %+v", e.settings.filter)
	}
	if last := e.audit.events[len(e.audit.events)-1]; last.Type != audit.AuditView {
		t.Errorf("a consulta fica registrada: %+v", last)
	}
	e.login(t, c, "carla.nunes@example.com")
	for _, path := range []string{"/admin/eventos", "/admin/siem"} {
		if code, _ := get(t, c, e.srv.URL+path); code != http.StatusForbidden {
			t.Errorf("%s sem permissão: %d", path, code)
		}
	}
}

func TestSIEMSettings(t *testing.T) {
	e, c, tok := adminEnv(t)
	u := e.srv.URL + "/admin/siem"
	post(t, c, u, url.Values{"csrf": {tok}, "enabled": {"1"}, "format": {"syslog"}, "category": {"auth", "breakglass"}})
	if s := e.settings.siem; !s.Enabled || s.Format != "syslog" || len(s.Categories) != 2 {
		t.Errorf("SIEM: %+v", s)
	}
	for _, bad := range []url.Values{{"enabled": {"1"}, "format": {"json"}}, {"format": {"xml"}}, {"format": {"json"}, "category": {"outra"}}} {
		bad.Set("csrf", tok)
		if resp, _ := post(t, c, u, bad); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%v: %d", bad, resp.StatusCode)
		}
	}
	_, body := get(t, c, e.srv.URL+"/admin/siem")
	wantAll(t, body, "&lt;b&gt;", "nada é enviado")
}

func TestTVLock(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	post(t, c, e.srv.URL+"/painel/tv", url.Values{"csrf": {tok}})
	for _, path := range []string{"/", "/painel", "/projetos/5", "/relatorios/projetos.csv", "/meu-acesso"} {
		if code, _ := get(t, c, e.srv.URL+path); code != http.StatusSeeOther {
			t.Errorf("%s abriu com a sessão travada: %d", path, code)
		}
	}
	if resp, _ := post(t, c, e.srv.URL+"/projetos/5/acao", url.Values{"csrf": {tok}, "op": {"pause"}, "reason": {"Motivo"}}); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("ação com a sessão travada: %d", resp.StatusCode)
	}
	if _, n := e.proj.last(); n != 0 {
		t.Error("nenhuma gravação com a sessão travada")
	}
	*e.now = e.now.Add(48 * time.Hour) // sem tempo de inatividade
	if code, body := get(t, c, e.srv.URL+"/painel/tv"); code != http.StatusOK || !strings.Contains(body, `class="tv"`) {
		t.Fatalf("a TV continua aberta: %d", code)
	}
	if resp, _ := post(t, c, e.srv.URL+"/reauth", url.Values{"csrf": {tok}, "password": {"errada"}, "next": {"/painel"}}); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("senha errada: %d", resp.StatusCode)
	}
	reauth(t, e, c, tok)
	if code, _ := get(t, c, e.srv.URL+"/painel"); code != http.StatusOK {
		t.Errorf("com a senha, destrava: %d", code)
	}
	*e.now = e.now.Add(auth.IdleTimeout)
	if code, _ := get(t, c, e.srv.URL+"/painel"); code != http.StatusSeeOther {
		t.Errorf("destravada, a inatividade volta a valer: %d", code)
	}
	tok = e.login(t, c, auth.BreakGlassEmail)
	post(t, c, e.srv.URL+"/painel/tv", url.Values{"csrf": {tok}})
	if code, _ := get(t, c, e.srv.URL+"/painel"); code != http.StatusOK {
		t.Errorf("o root não é travado: %d", code)
	}
}
