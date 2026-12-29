package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"pmo-si/internal/project"
)

func TestProjectListShowsFiltersAndSlip(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "fabio.lins@example.com") // só project.view já basta
	code, body := get(t, c, e.srv.URL+"/projetos?status=in_progress&owner=3")
	if code != http.StatusOK {
		t.Fatalf("GET /projetos: %d", code)
	}
	for _, want := range []string{`href="/projetos/5"`, "Revisão de acessos &lt;b&gt;", "+12 dias", "Em andamento",
		"Aguardando aprovação", `<option value="in_progress" selected>`, `<option value="3" selected>`,
		`aria-current="page">Projetos em andamento`} {
		if !strings.Contains(body, want) {
			t.Errorf("lista sem %q", want)
		}
	}
	if f := e.proj.lastFilter; f.Archived || f.Status != "in_progress" || f.OwnerID != 3 {
		t.Errorf("filtro: %+v", f)
	}
}

// Filtro que não existe na tela é avisado, sem lista e sem consulta (relatório de 2026-12-29, nº 7).
func TestInvalidListFilter(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "fabio.lins@example.com")
	seen := project.ListFilter{Text: "nenhuma consulta"}
	csv := e.srv.URL + "/relatorios/projetos.csv"
	for path, bad := range map[string][]string{
		"/projetos": {"status=" + url.QueryEscape("draft' OR 1=1"), "status=draft", "owner=abc", "owner=-3", "owner=999", "health=xx",
			"q=" + url.QueryEscape("a\x00b"), "q=%ff", "q=" + strings.Repeat("a", project.MaxSearch+1), "status=done&owner=abc"},
		"/arquivados": {"status=in_progress", "health=red", "owner=999"},
	} {
		for _, q := range bad {
			e.proj.lastFilter = seen
			code, body := get(t, c, e.srv.URL+path+"?"+q)
			if code != http.StatusOK || !strings.Contains(body, "Filtro inválido") || strings.Contains(body, `href="/projetos/5"`) ||
				!strings.Contains(body, `href="`+path+`">Limpar filtros`) || strings.Contains(body, "projetos.csv") {
				t.Errorf("%s?%s: %d", path, q, code)
			}
			if path == "/arquivados" {
				q += "&archived=1"
			}
			if code, _ := get(t, c, csv+"?"+q); code != http.StatusBadRequest {
				t.Errorf("CSV com %s: %d", q, code)
			}
			if e.proj.lastFilter != seen {
				t.Errorf("%s: não deveria consultar a lista", q)
			}
		}
	}
	// Campo vazio, como o formulário manda, vale como "todos"; o que era válido continua marcado.
	if _, body := get(t, c, e.srv.URL+"/projetos?q=&status=&owner=&health="); strings.Contains(body, "Filtro inválido") || !strings.Contains(body, `href="/projetos/5"`) {
		t.Error("filtros vazios deveriam listar tudo")
	}
	_, body := get(t, c, e.srv.URL+"/projetos?status=done&owner=abc")
	wantAll(t, body, `<option value="done" selected>`)
}

func TestArchivedList(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	code, body := get(t, c, e.srv.URL+"/arquivados")
	if code != http.StatusOK || !e.proj.lastFilter.Archived {
		t.Fatalf("GET /arquivados: %d %+v", code, e.proj.lastFilter)
	}
	if !strings.Contains(body, "Concluído") || strings.Contains(body, `<option value="in_progress"`) {
		t.Error("arquivados mostra só status encerrados no filtro")
	}
}

func TestProjectViewManageButtonsByRole(t *testing.T) {
	e := newEnv(t)
	e.proj.status = project.StatusInProgress
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	_, body := get(t, c, e.srv.URL+"/projetos/5")
	for _, want := range []string{`action="/projetos/5/acao"`, `value="pause"`, `value="complete"`,
		`name="seen" value="in_progress"`, `href="/projetos/5/editar"`, "no prazo"} {
		if !strings.Contains(body, want) {
			t.Errorf("ficha do responsável sem %q", want)
		}
	}
	if strings.Contains(body, `value="cancel"`) {
		t.Error("responsável não cancela (D2 = A)")
	}
	c2 := e.client(t)
	e.login(t, c2, "fabio.lins@example.com")
	if _, body := get(t, c2, e.srv.URL+"/projetos/5"); strings.Contains(body, "/acao") || strings.Contains(body, "/prazo") {
		t.Error("quem não conduz não vê ações")
	}
}

func TestProjectActCallsStore(t *testing.T) {
	e := newEnv(t)
	e.proj.status = project.StatusInProgress
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	f := url.Values{"csrf": {tok}, "op": {"pause"}, "seen": {"in_progress"}, "reason": {"  Aguardando fornecedor "}}
	resp, _ := post(t, c, e.srv.URL+"/projetos/5/acao", f)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/projetos/5?m=pause" {
		t.Fatalf("pausar: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	call, _ := e.proj.last()
	if call.Op != "act:pause" || call.Actor.ID != 3 || call.Arg != "in_progress|Aguardando fornecedor" {
		t.Fatalf("chamada: %+v", call)
	}
	// Concluir sem motivo é aceito (S3).
	f = url.Values{"csrf": {tok}, "op": {"complete"}, "seen": {"in_progress"}}
	if resp, _ := post(t, c, e.srv.URL+"/projetos/5/acao", f); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("concluir: %d", resp.StatusCode)
	}
}

func TestProjectActInputErrors(t *testing.T) {
	e := newEnv(t)
	e.proj.status = project.StatusInProgress
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	f := url.Values{"csrf": {tok}, "op": {"pause"}, "seen": {"in_progress"}}
	resp, body := post(t, c, e.srv.URL+"/projetos/5/acao", f)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Escreva o motivo") {
		t.Fatalf("pausar sem motivo: %d", resp.StatusCode)
	}
	for _, op := range []string{"change_due", "approve", "apagar"} {
		f := url.Values{"csrf": {tok}, "op": {op}, "seen": {"in_progress"}, "reason": {"motivo qualquer"}}
		if resp, _ := post(t, c, e.srv.URL+"/projetos/5/acao", f); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("ação %q: %d", op, resp.StatusCode)
		}
	}
	if _, n := e.proj.last(); n != 0 {
		t.Fatal("nada deveria ser gravado")
	}
	if resp, _ := post(t, c, e.srv.URL+"/projetos/5/acao", url.Values{"csrf": {"errado"}, "op": {"complete"}}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("CSRF inválido: %d", resp.StatusCode)
	}
}

func TestProjectActRuleErrors(t *testing.T) {
	e := newEnv(t)
	e.proj.status = project.StatusInProgress
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	cases := []struct {
		err  error
		code int
		msg  string
	}{
		{project.ErrNotManager, http.StatusForbidden, "Você não pode gerenciar este projeto"},
		{project.ErrNotApprover, http.StatusForbidden, "Você não pode decidir este pedido"},
		{project.ErrStatus, http.StatusConflict, "O status do projeto mudou"},
	}
	for _, cs := range cases {
		e.proj.nextErr = cs.err
		f := url.Values{"csrf": {tok}, "op": {"complete"}, "seen": {"in_progress"}, "reason": {"<b>ok</b>"}}
		resp, body := post(t, c, e.srv.URL+"/projetos/5/acao", f)
		if resp.StatusCode != cs.code || !strings.Contains(body, cs.msg) || !strings.Contains(body, "&lt;b&gt;ok&lt;/b&gt;") {
			t.Errorf("%v: %d", cs.err, resp.StatusCode)
		}
	}
	e.proj.nextErr = project.ErrNotFound
	f := url.Values{"csrf": {tok}, "op": {"complete"}, "seen": {"in_progress"}}
	if resp, _ := post(t, c, e.srv.URL+"/projetos/5/acao", f); resp.StatusCode != http.StatusNotFound {
		t.Errorf("projeto sumiu: %d", resp.StatusCode)
	}
}

func TestProjectChangeDue(t *testing.T) {
	e := newEnv(t)
	e.proj.status = project.StatusInProgress
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	f := url.Values{"csrf": {tok}, "seen": {"in_progress"}, "seen_due": {"2027-04-12"}, "due": {"2027-05-10"}, "reason": {"Fornecedor atrasou"}}
	resp, _ := post(t, c, e.srv.URL+"/projetos/5/prazo", f)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/projetos/5?m=due" {
		t.Fatalf("mudar prazo: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if call, _ := e.proj.last(); call.Op != "due" || call.Arg != "in_progress|2027-04-12|2027-05-10|Fornecedor atrasou" {
		t.Fatalf("chamada: %+v", call)
	}
	bad := map[string]url.Values{
		"Informe um prazo":  {"csrf": {tok}, "seen": {"in_progress"}, "seen_due": {"2027-04-12"}, "due": {"2026-01-01"}, "reason": {"Fornecedor atrasou"}},
		"Escreva o motivo":  {"csrf": {tok}, "seen": {"in_progress"}, "seen_due": {"2027-04-12"}, "due": {"2027-05-10"}, "reason": {""}},
		"Informe um prazo ": {"csrf": {tok}, "seen": {"in_progress"}, "seen_due": {"2027-04-12"}, "due": {"10/05/2027"}, "reason": {"Fornecedor atrasou"}},
	}
	for msg, f := range bad {
		resp, body := post(t, c, e.srv.URL+"/projetos/5/prazo", f)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, strings.TrimSpace(msg)) {
			t.Errorf("%s: %d", msg, resp.StatusCode)
		}
	}
	e.proj.nextErr = project.ErrNoChange
	resp, body := post(t, c, e.srv.URL+"/projetos/5/prazo", f)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "igual ao atual") || !strings.Contains(body, `value="2027-05-10"`) {
		t.Errorf("mesmo prazo: %d", resp.StatusCode)
	}
	e.proj.nextErr = project.ErrDueChanged // S5: outra aba mudou o prazo antes
	resp, body = post(t, c, e.srv.URL+"/projetos/5/prazo", f)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "O prazo foi alterado depois") {
		t.Errorf("prazo desatualizado: %d", resp.StatusCode)
	}
}

func TestProjectViewShowsDueHistory(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	_, body := get(t, c, e.srv.URL+"/projetos/5")
	for _, want := range []string{"Prazo alterado", "31/03/2027 → 12/04/2027", "Fornecedor atrasou"} {
		if !strings.Contains(body, want) {
			t.Errorf("histórico sem %q", want)
		}
	}
}
