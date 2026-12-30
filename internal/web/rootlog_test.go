package web

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

// last devolve o último evento do tipo e quantos existem.
func (m *memAudit) last(typ string) (audit.Event, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out audit.Event
	n := 0
	for _, e := range m.events {
		if e.Type == typ {
			out, n = e, n+1
		}
	}
	return out, n
}

// O evento do root traz o resultado real da resposta (relatório de 2026-12-29, nº 2).
func TestRootEventHasRealResult(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, auth.BreakGlassEmail)
	e.proj.status = project.StatusDone
	_, before := e.audit.last(audit.BreakGlassUse)
	step := func(what string, code, wantCode int, want string) {
		t.Helper()
		ev, n := e.audit.last(audit.BreakGlassUse)
		before++
		if code != wantCode || ev.Result != want || n != before {
			t.Errorf("%s: HTTP %d, evento %q, %d eventos (esperado %d, %q, %d)", what, code, ev.Result, n, wantCode, want, before)
		}
	}
	code, _ := get(t, c, e.srv.URL+"/projetos/5")
	step("ficha", code, http.StatusOK, audit.Success)
	code, _ = get(t, c, e.srv.URL+"/projetos/5/atividades/nova")
	step("nova atividade em projeto concluído", code, http.StatusForbidden, audit.Denied)
	if ev, n := e.audit.last(audit.AccessDenied); n != 1 || !ev.BreakGlass || ev.Detail["reason"] != "plan" {
		t.Errorf("faltou a recusa: %+v (%d)", ev, n)
	}
	code, _ = get(t, c, e.srv.URL+"/projetos/77")
	step("projeto inexistente", code, http.StatusNotFound, audit.Failure)
	resp, _ := post(t, c, e.srv.URL+"/projetos/5/acao", url.Values{"csrf": {tok}, "op": {"apagar"}})
	step("ação inválida", resp.StatusCode, http.StatusBadRequest, audit.Denied)
}

// A mesma tela negada a uma pessoa comum também fica registrada, como a página diz.
func TestPlanRefusalIsRecordedForEveryone(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	e.proj.status = project.StatusDone
	if code, _ := get(t, c, e.srv.URL+"/projetos/5/atividades/nova"); code != http.StatusForbidden {
		t.Fatalf("HTTP %d", code)
	}
	if ev, n := e.audit.last(audit.AccessDenied); n != 1 || *ev.ActorID != 3 || ev.BreakGlass || ev.Result != audit.Denied {
		t.Errorf("recusa: %+v (%d)", ev, n)
	}
}

// Sem registro, o root não recebe a página nem o redirecionamento.
func TestRootGetsNothingWithoutEvent(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, auth.BreakGlassEmail)
	e.audit.fail = audit.BreakGlassUse
	if code, body := get(t, c, e.srv.URL+"/projetos/5"); code != http.StatusInternalServerError || strings.Contains(body, "Revisão de acessos") {
		t.Errorf("página sem registro: %d", code)
	}
	e.proj.status = project.StatusDraft
	resp, _ := post(t, c, e.srv.URL+"/projetos/5/enviar", url.Values{"csrf": {tok}})
	if resp.StatusCode != http.StatusInternalServerError || resp.Header.Get("Location") != "" {
		t.Errorf("redirecionamento sem registro: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// Tela que não escreve nada conta como sucesso; tela que quebra, como falha.
func TestRootEventOnSilentAndBrokenHandler(t *testing.T) {
	au := &memAudit{}
	s := &Server{d: Deps{Audit: au}}
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	r = r.WithContext(rbac.WithPrincipal(r.Context(), &rbac.Principal{UserID: 9, BreakGlass: true}))
	s.serveRoot(httptest.NewRecorder(), r, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	if ev, n := au.last(audit.BreakGlassUse); n != 1 || ev.Result != audit.Success {
		t.Errorf("silenciosa: %+v (%d)", ev, n)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("o pânico deveria seguir para o servidor")
			}
		}()
		s.serveRoot(httptest.NewRecorder(), r, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("x") }))
	}()
	if ev, n := au.last(audit.BreakGlassUse); n != 2 || ev.Result != audit.Failure {
		t.Errorf("quebrada: %+v (%d)", ev, n)
	}
}

// O registro diz qual projeto e qual item foram afetados, em campos próprios.
func TestRootEventNamesAffectedItem(t *testing.T) {
	for _, c := range []struct {
		pattern string
		values  map[string]string
		want    map[string]string
	}{
		{"GET /projetos/{id}", map[string]string{"id": "5"}, map[string]string{"project_id": "5"}},
		{"POST /aprovacoes/{id}", map[string]string{"id": "5"}, map[string]string{"project_id": "5"}},
		{"POST /admin/usuarios/{id}/excluir", map[string]string{"id": "7"}, map[string]string{"user_id": "7"}},
		{"POST /projetos/{id}/atividades/{item}/dependencias/{dep}/remover", map[string]string{"id": "5", "item": "6", "dep": "7"},
			map[string]string{"project_id": "5", "activity_id": "6", "dependency_id": "7"}},
		{"GET /projetos/{id}/evidencias/{item}", map[string]string{"id": "5", "item": "x"}, map[string]string{"project_id": "5"}},
		{"POST /projetos/{id}/pedidos/{item}/decidir", map[string]string{"id": "5", "item": "8"}, map[string]string{"project_id": "5", "request_id": "8"}},
		{"GET /projetos/novo", nil, map[string]string{}},
		{"/", nil, map[string]string{}},
	} {
		r := httptest.NewRequest(http.MethodGet, "/x", nil)
		r.Pattern = c.pattern
		for k, v := range c.values {
			r.SetPathValue(k, v)
		}
		if got := affected(r); !maps.Equal(got, c.want) {
			t.Errorf("%s: %v, esperado %v", c.pattern, got, c.want)
		}
	}
}
