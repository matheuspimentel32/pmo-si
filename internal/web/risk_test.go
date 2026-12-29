package web

import (
	"net/http"
	"strings"
	"testing"

	"pmo-si/internal/project"
)

func TestRiskOnProjectForm(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	u := e.srv.URL + "/projetos/novo"
	draft := e.srv.URL + "/projetos/5/editar" // o envio pelo formulário é só do rascunho já salvo (F11)
	const open, shut = `<details class="stage" open>`, `<details class="stage">`
	_, body := get(t, c, u)
	wantAll(t, body, `name="risk_data"`, `name="risk_vendor"`, `name="risk_access"`, "Ainda não respondida", open, `name="detail_scope"`)

	form := func(action, data, vendor, access string, details bool) map[string][]string {
		f := projectForm(tok, action)
		f.Set("risk_data", data)
		f.Set("risk_vendor", vendor)
		f.Set("risk_access", access)
		for _, s := range project.Sections {
			if !details {
				f.Del("na_" + s)
			}
		}
		return f
	}
	for name, tc := range map[string]struct {
		f    map[string][]string
		want int
		msg  string
	}{
		"rascunho sem responder":          {form("draft", "", "", "", false), 303, ""},
		"rascunho pela metade":            {form("draft", "yes", "", "", false), 400, "Responda às três perguntas ou deixe"},
		"enviar sem responder":            {form("submit", "", "", "", true), 400, "Faltam as perguntas de risco"},
		"enviar com resposta inválida":    {form("submit", "no", "no", "x", true), 400, "Faltam as perguntas de risco"},
		"enviar, tudo não, sem detalhes":  {form("submit", "no", "no", "no", false), 303, ""},
		"enviar, um sim, sem detalhes":    {form("submit", "no", "no", "yes", false), 400, "Faltam detalhes"},
		"enviar, um sim, com os detalhes": {form("submit", "no", "no", "yes", true), 303, ""},
		"enviar, dados sem descrição":     {form("submit", "yes", "no", "no", true), 400, "descreva os dados na seção"},
		"rascunho, dados sem descrição":   {form("draft", "yes", "no", "no", true), 303, ""},
	} {
		_, before := e.proj.last()
		resp, body := post(t, c, draft, tc.f)
		call, now := e.proj.last()
		if resp.StatusCode != tc.want || !strings.Contains(body, tc.msg) || (now > before) != (tc.want == 303) {
			t.Errorf("%s: %d, gravou: %t", name, resp.StatusCode, now > before)
		}
		if now > before && call.In.Risk.Answer("data") != tc.f["risk_data"][0] {
			t.Errorf("%s: %v", name, call.In.Risk)
		}
	}
	// Tudo "não" e erro em outro campo: as respostas voltam marcadas e os detalhes, recolhidos.
	f := form("draft", "no", "no", "no", false)
	f["title"] = []string{""}
	_, body = post(t, c, u, f)
	if strings.Count(body, `value="no" selected`) != 3 || !strings.Contains(body, shut) {
		t.Error("respostas perdidas ou detalhes abertos com tudo não")
	}
	f["detail_scope"], f["na_scope"] = []string{"texto"}, []string{"1"}
	if _, body = post(t, c, u, f); !strings.Contains(body, open) {
		t.Error("com erro numa seção, ela precisa aparecer")
	}
	e.proj.nextErr = project.ErrRiskMissing
	resp, body := post(t, c, e.srv.URL+"/projetos/5/enviar", map[string][]string{"csrf": {tok}})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Faltam as perguntas de risco") {
		t.Errorf("enviar pela ficha: %d", resp.StatusCode)
	}
	for path, f := range map[string]map[string][]string{"/projetos/5/enviar": {"csrf": {tok}}, "/projetos/5/editar": form("submit", "no", "no", "no", false)} {
		e.proj.nextErr = project.ErrNoActivities
		resp, body := post(t, c, e.srv.URL+path, f)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "ainda não tem atividade") {
			t.Errorf("sem atividade, %s: %d", path, resp.StatusCode)
		}
	}
}

func TestRiskIsShown(t *testing.T) {
	e, c, _ := planEnv(t, "ana.prado@example.com")
	const question = "Envolve dado pessoal ou sigiloso?"
	for _, path := range []string{"/projetos/5", "/projetos/5/exportar", "/aprovacoes"} {
		e.proj.risk = nil
		_, body := get(t, c, e.srv.URL+path)
		wantAll(t, body, question, `<dd><span class="muted">Não informado</span></dd>`)
		e.proj.risk = project.Risk{"data": true, "vendor": false, "access": false}
		_, body = get(t, c, e.srv.URL+path)
		wantAll(t, body, `<span class="badge warn">Sim</span>`)
		if strings.Count(body, `<span class="badge">Não</span>`) != 2 {
			t.Errorf("%s: respostas", path)
		}
	}
	_, body := get(t, c, e.srv.URL+"/projetos/5/exportar.csv")
	wantAll(t, body, question+";Sim", "ou serviço crítico?;Não")
	e.proj.risk = nil
	_, body = get(t, c, e.srv.URL+"/projetos/5/exportar.csv")
	wantAll(t, body, question+";Não informado")
}
