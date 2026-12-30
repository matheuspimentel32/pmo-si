package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/project"
)

// --- pedidos da F14 (falso) --------------------------------------------------------

func (m *memProjects) Requests(_ context.Context, a project.Actor, _ int64) ([]project.Request, error) {
	out := append([]project.Request(nil), m.asks...)
	for i := range out {
		out[i].CanWithdraw, out[i].CanDecide = a.ID == out[i].RequesterID, a.ID == 1
	}
	return out, nil
}
func (m *memProjects) PendingRequests(context.Context, project.Actor) ([]project.PendingRequest, error) {
	var out []project.PendingRequest
	for _, r := range m.asks {
		if r.Pending() {
			out = append(out, project.PendingRequest{Project: sampleProject(project.StatusInProgress), Request: r, AsSub: true})
		}
	}
	return out, nil
}
func (m *memProjects) NamedChoices(context.Context, project.Actor, int64) ([]project.Person, error) {
	return []project.Person{{ID: 2, Name: "Bruno Teles"}}, nil
}
func (m *memProjects) RequestDue(_ context.Context, a project.Actor, id int64, in project.DueInput) error {
	return m.record(projCall{Op: "due_request", Actor: a, ID: id, Arg: strings.Join([]string{in.SeenStatus, in.SeenDue, in.Due, in.Reason, itoa(in.Named)}, "|")})
}
func (m *memProjects) DecideRequest(_ context.Context, a project.Actor, id, item int64, kind string, approve bool, reason string) error {
	op := "refuse"
	if approve {
		op = "approve"
	}
	return m.record(projCall{Op: kind + "_" + op, Actor: a, ID: id, Arg: itoa(item) + "|" + reason})
}
func (m *memProjects) WithdrawRequest(_ context.Context, a project.Actor, id, item int64, kind string) error {
	return m.record(projCall{Op: kind + "_withdraw", Actor: a, ID: id, Arg: itoa(item)})
}

func sampleDueAsk() project.Request {
	return project.Request{ID: 8, Kind: project.KindDue, Status: project.RequestPending, RequesterID: 3, Requester: "Carla Nunes",
		At: time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC), NamedID: 2, Named: "Bruno Teles", Reason: "Fornecedor <b>atrasou",
		DueFrom: time.Date(2027, 3, 31, 0, 0, 0, 0, time.UTC), DueTo: time.Date(2027, 5, 10, 0, 0, 0, 0, time.UTC)}
}

func TestDueRequestForm(t *testing.T) {
	e := newEnv(t)
	e.proj.status = project.StatusInProgress
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	_, body := get(t, c, e.srv.URL+"/projetos/5/editar")
	wantAll(t, body, `action="/projetos/5/pedidos/prazo"`, "Pedir alteração do prazo", `<option value="2">Bruno Teles</option>`)
	form := func(change url.Values) url.Values {
		f := url.Values{"csrf": {tok}, "seen": {"in_progress"}, "seen_due": {"2027-04-12"}, "due": {"2027-05-10"}, "reason": {"Fornecedor atrasou"}, "named_id": {"2"}}
		for k, v := range change {
			f[k] = v
		}
		return f
	}
	const path = "/projetos/5/pedidos/prazo"
	resp, _ := post(t, c, e.srv.URL+path, form(nil))
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/projetos/5?m=due_request" {
		t.Fatalf("pedir: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if call, _ := e.proj.last(); call.Op != "due_request" || call.Actor.ID != 3 || call.Arg != "in_progress|2027-04-12|2027-05-10|Fornecedor atrasou|2" {
		t.Fatalf("chamada: %+v", call)
	}
	for name, cs := range map[string]struct {
		change url.Values
		msg    string
	}{
		"data no passado": {url.Values{"due": {"2026-01-01"}}, "Informe um prazo"},
		"formato":         {url.Values{"due": {"10/05/2027"}}, "Informe um prazo"},
		"sem motivo":      {url.Values{"reason": {""}}, "Escreva o motivo"},
		"indicado ruim":   {url.Values{"named_id": {"x"}}, "Confira"},
	} {
		if resp, body := post(t, c, e.srv.URL+path, form(cs.change)); resp.StatusCode != http.StatusBadRequest || name != "indicado ruim" && !strings.Contains(body, cs.msg) {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	for err, want := range map[error]struct {
		code int
		msg  string
	}{
		project.ErrNoChange:       {http.StatusBadRequest, "igual ao atual"},
		project.ErrDueChanged:     {http.StatusConflict, "O prazo foi alterado depois"},
		project.ErrRequestPending: {http.StatusConflict, "Já existe um pedido"},
		project.ErrNamedPerson:    {http.StatusForbidden, "A pessoa indicada não pode decidir"},
		project.ErrNotManager:     {http.StatusForbidden, "Você não pode gerenciar"},
	} {
		e.proj.nextErr = err
		resp, body := post(t, c, e.srv.URL+path, form(nil))
		if resp.StatusCode != want.code || !strings.Contains(body, want.msg) || !strings.Contains(body, `value="2027-05-10"`) || !strings.Contains(body, `<option value="2" selected>`) {
			t.Errorf("%v: %d", err, resp.StatusCode)
		}
	}
}

// O envio antigo, que trocava o prazo na hora, é recusado e fica na trilha.
func TestOldDuePostIsDenied(t *testing.T) {
	e := newEnv(t)
	e.proj.status = project.StatusInProgress
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	f := url.Values{"csrf": {tok}, "seen": {"in_progress"}, "seen_due": {"2027-04-12"}, "due": {"2027-05-10"}, "reason": {"Fornecedor atrasou"}}
	resp, body := post(t, c, e.srv.URL+"/projetos/5/prazo", f)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "só muda com um pedido aprovado") {
		t.Fatalf("troca direta: %d", resp.StatusCode)
	}
	if _, n := e.proj.last(); n != 0 {
		t.Error("nada deveria ser gravado")
	}
	last := e.audit.events[len(e.audit.events)-1]
	if last.Type != project.EvChangeDue || last.Result != audit.Denied || last.Detail["project_id"] != "5" {
		t.Errorf("evento: %+v", last)
	}
}

func TestDueRequestOnProjectPage(t *testing.T) {
	e := newEnv(t)
	e.proj.status = project.StatusInProgress
	e.proj.asks = []project.Request{sampleDueAsk()}
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	_, body := get(t, c, e.srv.URL+"/projetos/5")
	wantAll(t, body, "Pedido de alteração de prazo", "31/03/2027", "10/05/2027", "Fornecedor &lt;b&gt;atrasou", "Bruno Teles", `action="/projetos/5/pedidos/8/retirar"`)
	if strings.Contains(body, "/pedidos/8/decidir") {
		t.Error("quem pediu não vê a decisão")
	}
	if _, body := get(t, c, e.srv.URL+"/projetos/5/editar"); strings.Contains(body, `action="/projetos/5/pedidos/prazo"`) || !strings.Contains(body, "#pedido-prazo") {
		t.Error("com pedido pendente não há outro formulário")
	}
	resp, _ := post(t, c, e.srv.URL+"/projetos/5/pedidos/8/retirar", url.Values{"csrf": {tok}, "kind": {"due"}})
	if call, _ := e.proj.last(); resp.Header.Get("Location") != "/projetos/5?m=due_withdraw" || call.Op != "due_withdraw" || call.Arg != "8" {
		t.Errorf("retirar: %d %+v", resp.StatusCode, call)
	}
	if resp, _ := post(t, c, e.srv.URL+"/projetos/5/pedidos/8/decidir", url.Values{"csrf": {tok}, "kind": {"due"}, "decision": {"approve"}, "reason": {"Motivo"}}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("decidir sem o papel: %d", resp.StatusCode)
	}
}

func TestDueRequestDecision(t *testing.T) {
	e := newEnv(t)
	e.proj.status = project.StatusInProgress
	e.proj.asks = []project.Request{sampleDueAsk()}
	c := e.client(t)
	tok := e.login(t, c, "ana.prado@example.com")
	_, body := get(t, c, e.srv.URL+"/aprovacoes")
	wantAll(t, body, "Início de projeto", "Alteração de prazo", `id="r8"`, `action="/projetos/5/pedidos/8/decidir"`, "10/05/2027")
	if _, body := get(t, c, e.srv.URL+"/projetos/5"); !strings.Contains(body, `action="/projetos/5/pedidos/8/decidir"`) {
		t.Error("a decisão também fica na página do projeto")
	}
	if _, body := get(t, c, e.srv.URL+"/"); !strings.Contains(body, `href="/aprovacoes#r8"`) {
		t.Error("o Início mostra o pedido")
	}
	const path = "/projetos/5/pedidos/8/decidir"
	form := func(dec, reason, from string) url.Values {
		return url.Values{"csrf": {tok}, "kind": {"due"}, "decision": {dec}, "reason": {reason}, "from": {from}}
	}
	for from, to := range map[string]string{"": "/aprovacoes?m=due_approve", "ficha": "/projetos/5?m=due_approve"} {
		resp, _ := post(t, c, e.srv.URL+path, form("approve", " De acordo ", from))
		if call, _ := e.proj.last(); resp.Header.Get("Location") != to || call.Op != "due_approve" || call.Arg != "8|De acordo" {
			t.Errorf("aprovar: %s %+v", resp.Header.Get("Location"), call)
		}
	}
	_, before := e.proj.last()
	if resp, body := post(t, c, e.srv.URL+path, form("refuse", "", "")); resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Escreva o motivo") {
		t.Errorf("recusar sem motivo: %d", resp.StatusCode)
	}
	for _, f := range []url.Values{form("cancel", "Motivo", ""), {"csrf": {tok}, "kind": {"x"}, "decision": {"approve"}, "reason": {"Motivo"}}} {
		if resp, _ := post(t, c, e.srv.URL+path, f); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("entrada inválida: %d", resp.StatusCode)
		}
	}
	if _, n := e.proj.last(); n != before {
		t.Error("entrada inválida não chega ao armazenamento")
	}
	for err, want := range map[error]struct {
		code int
		msg  string
	}{
		project.ErrSoD:         {http.StatusForbidden, "Quem fez o pedido"},
		project.ErrNotApprover: {http.StatusForbidden, "Você não pode decidir"},
		project.ErrStatus:      {http.StatusConflict, "já foi decidido ou retirado"},
		project.ErrDuePast:     {http.StatusConflict, "O prazo proposto já passou"},
		project.ErrNotFound:    {http.StatusNotFound, ""},
	} {
		for _, from := range []string{"", "ficha"} {
			e.proj.nextErr = err
			resp, body := post(t, c, e.srv.URL+path, form("approve", "Texto <i>digitado", from))
			if resp.StatusCode != want.code || !strings.Contains(body, want.msg) || want.msg != "" && !strings.Contains(body, "Texto &lt;i&gt;digitado") {
				t.Errorf("%v (%s): %d", err, from, resp.StatusCode)
			}
		}
	}
}
