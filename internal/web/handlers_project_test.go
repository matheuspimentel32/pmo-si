package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"pmo-si/internal/project"
)

// --- armazenamento falso de projetos --------------------------------------------

type projCall struct {
	Op     string
	Actor  project.Actor
	ID     int64
	Submit bool
	Arg    string
	In     project.Input
}

type memProjects struct {
	mu      sync.Mutex
	calls   []projCall
	nextErr error
	status  string // status do projeto 5 em Get ("" = rascunho)
	// lastFilter é o último filtro recebido por List.
	lastFilter project.ListFilter
	depReason  string
	file       *project.File // último arquivo recebido por SetActivityStatus (6.3)
	details    project.Details
	risk       project.Risk           // respostas do projeto 5
	mineUsers  []int64                // usuários consultados por MyActivities (1.5)
	restricted bool                   // projeto 5 restrito (8.3)
	history    []project.HistoryEntry // substitui sampleHistory
	moved      int                    // atividades passadas ao responsável em Duplicate
}

func samplePeople() []project.Person {
	return []project.Person{{ID: 1, Name: "Ana Prado"}, {ID: 3, Name: "Carla Nunes"}}
}

func sampleProject(status string) project.Project {
	base := time.Date(2027, 3, 31, 0, 0, 0, 0, time.UTC)
	p := project.Project{ID: 5, Title: "Revisão de acessos <b>", Objective: "Revisar\nacessos", RequesterID: 3,
		RequesterName: "Carla Nunes", OwnerID: 3, OwnerName: "Carla Nunes", ApproverID: 1, ApproverName: "Ana Prado",
		Due: base, Status: status}
	if status == project.StatusInProgress {
		p.Baseline = &base
	}
	return p
}

func sampleHistory() []project.HistoryEntry {
	at := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)
	return []project.HistoryEntry{
		{At: at, ActorName: "Carla Nunes", Action: project.ActCreate, To: project.StatusDraft},
		{At: at, ActorName: "Carla Nunes", Action: project.ActSubmit, From: project.StatusDraft, To: project.StatusPending},
		{At: at, ActorName: "root", BreakGlass: true, Substitute: true, Action: project.ActApprove,
			From: project.StatusPending, To: project.StatusInProgress, Reason: "Ok <script>"},
		{At: at, ActorName: "Carla Nunes", Action: "change_due", From: project.StatusInProgress, To: project.StatusInProgress,
			Reason: "Fornecedor atrasou", DueFrom: time.Date(2027, 3, 31, 0, 0, 0, 0, time.UTC),
			DueTo: time.Date(2027, 4, 12, 0, 0, 0, 0, time.UTC)},
	}
}

func sampleSubstitutes() []project.SubstituteRow {
	return []project.SubstituteRow{
		{ApproverID: 1, ApproverName: "Ana Prado", SubstituteID: 2, SubstituteName: "Bruno Teles", SubstituteOK: false, ApproverOK: true, CanSet: true},
		{ApproverID: 21, ApproverName: "Sem acesso, com pedido", CanSet: true, Stuck: 1},
		{ApproverID: 22, ApproverName: "Sem acesso, sem pedido", SubstituteID: 2, SubstituteName: "Bruno Teles", SubstituteOK: true},
		{ApproverID: 2, ApproverName: "Bruno Teles"},
	}
}

func (m *memProjects) record(c projCall) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, c)
	err := m.nextErr
	m.nextErr = nil
	return err
}

func (m *memProjects) last() (projCall, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.calls) == 0 {
		return projCall{}, 0
	}
	return m.calls[len(m.calls)-1], len(m.calls)
}

func (m *memProjects) Owners(context.Context) ([]project.Person, error) { return samplePeople(), nil }
func (m *memProjects) Approvers(context.Context) ([]project.Person, error) {
	return append(samplePeople(), project.Person{ID: 2, Name: "Bruno Teles"}), nil
}
func (m *memProjects) Get(_ context.Context, id int64) (project.Project, bool, error) {
	if id != 5 {
		return project.Project{}, false, nil
	}
	st := m.status
	if st == "" {
		st = project.StatusDraft
	}
	p := sampleProject(st)
	p.Risk, p.Restricted = m.risk, m.restricted
	return p, true, nil
}
func (m *memProjects) Drafts(context.Context, int64) ([]project.Project, error) {
	return []project.Project{sampleProject(project.StatusDraft)}, nil
}
func (m *memProjects) Pending(context.Context, project.Actor) ([]project.Pending, error) {
	p := sampleProject(project.StatusPending)
	p.Risk = m.risk
	return []project.Pending{{Project: p}}, nil
}
func (m *memProjects) Comments(context.Context, int64, int) ([]project.Comment, error) {
	at := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)
	return []project.Comment{{ID: 31, AuthorID: 3, Author: "Carla Nunes", Body: "Falta o <b>fornecedor", At: at},
		{ID: 32, AuthorID: 1, Author: "Ana Prado", Body: "Ok", At: at}, {ID: 33, AuthorID: 3, Author: "Carla Nunes", At: at, RemovedAt: &at}}, nil
}
func (m *memProjects) CanComment(_ context.Context, a project.Actor, p project.Project) (bool, error) {
	return a.ID == 3 && !p.Archived, nil
}
func (m *memProjects) AddComment(_ context.Context, a project.Actor, id int64, body string) error {
	return m.record(projCall{Op: "comment", Actor: a, ID: id, Arg: body})
}
func (m *memProjects) RemoveComment(_ context.Context, a project.Actor, id, item int64) error {
	return m.record(projCall{Op: "comment_remove", Actor: a, ID: id, Arg: strconv.FormatInt(item, 10)})
}
func (m *memProjects) History(context.Context, project.Actor, int64) ([]project.HistoryEntry, error) {
	if m.history != nil {
		return m.history, nil
	}
	return sampleHistory(), nil
}
func (m *memProjects) Create(_ context.Context, a project.Actor, in project.Input) (int64, error) {
	return 42, m.record(projCall{Op: "create", Actor: a, In: in})
}
func (m *memProjects) UpdateDraft(_ context.Context, a project.Actor, id int64, in project.Input, submit bool) error {
	return m.record(projCall{Op: "update", Actor: a, ID: id, Submit: submit, In: in})
}
func (m *memProjects) Submit(_ context.Context, a project.Actor, id int64) error {
	return m.record(projCall{Op: "submit", Actor: a, ID: id})
}
func (m *memProjects) CancelDraft(_ context.Context, a project.Actor, id int64, reason string) error {
	return m.record(projCall{Op: "cancel_draft", Actor: a, ID: id, Arg: reason})
}
func (m *memProjects) Decide(_ context.Context, a project.Actor, id int64, dec project.Decision, reason string) error {
	return m.record(projCall{Op: "decide:" + string(dec), Actor: a, ID: id, Arg: reason})
}
func (m *memProjects) Substitutes(context.Context) ([]project.SubstituteRow, error) {
	return sampleSubstitutes(), nil
}
func (m *memProjects) SetSubstitute(_ context.Context, a project.Actor, approverID, subID int64) error {
	return m.record(projCall{Op: "set_substitute", Actor: a, ID: approverID, Arg: itoa(subID)})
}
func (m *memProjects) RemoveSubstitute(_ context.Context, a project.Actor, approverID int64) error {
	return m.record(projCall{Op: "remove_substitute", Actor: a, ID: approverID})
}

func projectForm(tok, action string) url.Values {
	return url.Values{"csrf": {tok}, "title": {"Revisão de acessos"}, "objective": {"Revisar acessos privilegiados"},
		"owner_id": {"3"}, "approver_id": {"1"}, "due": {"2027-01-31"}, "action": {action}, "risk_data": {"no"}, "risk_vendor": {"yes"}, "risk_access": {"no"}, "na_scope": {"1"}, "na_architecture": {"1"}, "na_suppliers": {"1"}, "na_data": {"1"},
		"na_authentication": {"1"}, "na_audit": {"1"}, "na_backup": {"1"}, "na_continuity": {"1"}, "na_risks": {"1"}}
}

// --- cadastro ----------------------------------------------------------------------

func TestProjectNewFormShowsFieldsAndDrafts(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	code, body := get(t, c, e.srv.URL+"/projetos/novo")
	if code != http.StatusOK {
		t.Fatalf("GET /projetos/novo: %d", code)
	}
	for _, want := range []string{`name="title"`, `name="objective"`, `name="owner_id"`, `name="approver_id"`,
		`type="date"`, `min="2026-12-20"`, `value="plan"`, `value="draft"`, `href="/projetos/5"`, "Revisão de acessos &lt;b&gt;"} {
		if !strings.Contains(body, want) {
			t.Errorf("tela de cadastro sem %s", want)
		}
	}
	if strings.Contains(body, `value="submit"`) {
		t.Error("projeto novo não tem atividade: a tela não oferece o envio")
	}
	if !strings.Contains(body, `aria-current="page">Novo projeto`) {
		t.Error("aba Novo projeto deveria estar marcada")
	}
}

func TestProjectCreateIsAlwaysDraft(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	for action, want := range map[string]string{"draft": "/projetos/42?m=draft", "plan": "/projetos/42?m=draft#etapas"} {
		resp, _ := post(t, c, e.srv.URL+"/projetos/novo", projectForm(tok, action))
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != want {
			t.Fatalf("%s: %d %s", action, resp.StatusCode, resp.Header.Get("Location"))
		}
		call, _ := e.proj.last()
		if call.Op != "create" || call.Actor.ID != 3 || call.In.ApproverID != 1 {
			t.Fatalf("%s: chamada inesperada %+v", action, call)
		}
	}
	// Tela aberta antes da F11 ainda manda "submit": nada é gravado e o digitado volta.
	_, before := e.proj.last()
	resp, body := post(t, c, e.srv.URL+"/projetos/novo", projectForm(tok, "submit"))
	if _, n := e.proj.last(); resp.StatusCode != http.StatusBadRequest || n != before {
		t.Fatalf("envio sem atividade: %d", resp.StatusCode)
	}
	wantAll(t, body, "ainda não tem atividade", `value="Revisão de acessos"`)
}

func TestProjectCreateInvalidNotSaved(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	f := projectForm(tok, "submit")
	f.Set("title", "")
	f.Set("due", "2026-12-01")
	resp, body := post(t, c, e.srv.URL+"/projetos/novo", f)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Informe um título") ||
		!strings.Contains(body, "Informe um prazo") {
		t.Fatalf("entrada inválida: %d", resp.StatusCode)
	}
	f = projectForm(tok, "publicar")
	if resp, _ := post(t, c, e.srv.URL+"/projetos/novo", f); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("ação desconhecida: %d", resp.StatusCode)
	}
	if _, n := e.proj.last(); n != 0 {
		t.Fatal("nada deveria ser gravado")
	}
}

func TestProjectCreateRuleErrorsShowMessage(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	cases := map[error]string{
		project.ErrSoD:          "O aprovador não pode ser quem cadastrou",
		project.ErrApproverRole: "O aprovador escolhido não está ativo",
		project.ErrOwnerRole:    "O responsável escolhido não está ativo",
	}
	for err, msg := range cases {
		e.proj.nextErr = err
		resp, body := post(t, c, e.srv.URL+"/projetos/novo", projectForm(tok, "draft"))
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, msg) {
			t.Errorf("%v: %d", err, resp.StatusCode)
		}
	}
}

func TestProjectCreateRequiresPermissionAndCSRF(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "fabio.lins@example.com") // administrador, sem project.create
	if code, _ := get(t, c, e.srv.URL+"/projetos/novo"); code != http.StatusForbidden {
		t.Fatalf("GET sem permissão: %d", code)
	}
	if resp, _ := post(t, c, e.srv.URL+"/projetos/novo", projectForm(tok, "submit")); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST sem permissão: %d", resp.StatusCode)
	}
	if !e.audit.has("access.denied") {
		t.Fatal("negação deveria virar evento")
	}
	c2 := e.client(t)
	e.login(t, c2, "carla.nunes@example.com")
	if resp, _ := post(t, c2, e.srv.URL+"/projetos/novo", projectForm("errado", "submit")); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("CSRF inválido: %d", resp.StatusCode)
	}
	if _, n := e.proj.last(); n != 0 {
		t.Fatal("nada deveria ser gravado")
	}
}

// --- resumo e rascunho -------------------------------------------------------------

func TestProjectViewEscapesAndShowsDraftActions(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	code, body := get(t, c, e.srv.URL+"/projetos/5")
	if code != http.StatusOK {
		t.Fatalf("GET /projetos/5: %d", code)
	}
	for _, want := range []string{"Rascunho", "Revisão de acessos &lt;b&gt;", "Ok &lt;script&gt;", "pelo substituto",
		"conta de emergência", `href="/projetos/5/editar"`, `action="/projetos/5/enviar"`, "20/12/2026 12:00"} {
		if !strings.Contains(body, want) {
			t.Errorf("resumo sem %q", want)
		}
	}
	c2 := e.client(t)
	e.login(t, c2, "ana.prado@example.com")
	if _, body := get(t, c2, e.srv.URL+"/projetos/5"); strings.Contains(body, `/projetos/5/editar`) {
		t.Error("quem não cadastrou não vê as ações do rascunho")
	}
	if code, _ := get(t, c, e.srv.URL+"/projetos/77"); code != http.StatusNotFound {
		t.Errorf("projeto inexistente: %d", code)
	}
	if code, _ := get(t, c, e.srv.URL+"/projetos/abc"); code != http.StatusNotFound {
		t.Errorf("id inválido: %d", code)
	}
}

func TestProjectEditDraft(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	code, body := get(t, c, e.srv.URL+"/projetos/5/editar")
	if code != http.StatusOK || !strings.Contains(body, `value="2027-03-31"`) || !strings.Contains(body, `<option value="1" selected>`) {
		t.Fatalf("formulário de edição: %d", code)
	}
	resp, _ := post(t, c, e.srv.URL+"/projetos/5/editar", projectForm(tok, "submit"))
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/projetos/5?m=submitted" {
		t.Fatalf("salvar e enviar: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if call, _ := e.proj.last(); call.Op != "update" || call.ID != 5 || !call.Submit {
		t.Fatalf("chamada inesperada %+v", call)
	}
	e.proj.nextErr = project.ErrNotRequester
	if resp, _ := post(t, c, e.srv.URL+"/projetos/5/editar", projectForm(tok, "draft")); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("recusa do servidor: %d", resp.StatusCode)
	}
}

func TestProjectSubmitAndCancelDraft(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	resp, _ := post(t, c, e.srv.URL+"/projetos/5/enviar", url.Values{"csrf": {tok}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/projetos/5?m=submitted" {
		t.Fatalf("enviar: %d", resp.StatusCode)
	}
	_, before := e.proj.last()
	resp, body := post(t, c, e.srv.URL+"/projetos/5/cancelar-rascunho", url.Values{"csrf": {tok}, "reason": {" "}})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Escreva o motivo") {
		t.Fatalf("cancelar sem motivo: %d", resp.StatusCode)
	}
	if _, n := e.proj.last(); n != before {
		t.Fatal("cancelar sem motivo não pode gravar")
	}
	resp, _ = post(t, c, e.srv.URL+"/projetos/5/cancelar-rascunho", url.Values{"csrf": {tok}, "reason": {"Duplicado"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/projetos/5?m=cancelled" {
		t.Fatalf("cancelar: %d", resp.StatusCode)
	}
	if call, _ := e.proj.last(); call.Op != "cancel_draft" || call.Arg != "Duplicado" {
		t.Fatalf("chamada inesperada %+v", call)
	}
	e.proj.nextErr = project.ErrApproverRole
	resp, body = post(t, c, e.srv.URL+"/projetos/5/enviar", url.Values{"csrf": {tok}})
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "Edite o rascunho") {
		t.Fatalf("aprovador perdeu o papel: %d", resp.StatusCode)
	}
}

// --- aprovações --------------------------------------------------------------------

func TestApprovalsOnlyForApprovers(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	if code, _ := get(t, c, e.srv.URL+"/aprovacoes"); code != http.StatusForbidden {
		t.Fatalf("membro em Aprovações: %d", code)
	}
	resp, _ := post(t, c, e.srv.URL+"/aprovacoes/5", url.Values{"csrf": {tok}, "decision": {"approve"}, "reason": {"ok ok"}})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("membro decidindo: %d", resp.StatusCode)
	}
	if _, n := e.proj.last(); n != 0 {
		t.Fatal("nada deveria ser gravado")
	}
	c2 := e.client(t)
	e.login(t, c2, "ana.prado@example.com")
	code, body := get(t, c2, e.srv.URL+"/aprovacoes")
	if code != http.StatusOK || !strings.Contains(body, `action="/aprovacoes/5"`) || !strings.Contains(body, `value="reject"`) {
		t.Fatalf("aprovador em Aprovações: %d", code)
	}
}

func TestApprovalDecide(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "ana.prado@example.com")
	for _, dec := range []string{"approve", "reject", "cancel", "return"} {
		resp, _ := post(t, c, e.srv.URL+"/aprovacoes/5", url.Values{"csrf": {tok}, "decision": {dec}, "reason": {"Motivo " + dec}})
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/aprovacoes?m="+dec {
			t.Fatalf("%s: %d %s", dec, resp.StatusCode, resp.Header.Get("Location"))
		}
		if call, _ := e.proj.last(); call.Op != "decide:"+dec || call.ID != 5 || call.Actor.ID != 1 || call.Arg != "Motivo "+dec {
			t.Fatalf("%s: chamada inesperada %+v", dec, call)
		}
	}
}

// Devolução (F10): da ficha, volta sempre para Aprovações; o motivo aparece na ficha e na edição do rascunho.
func TestReturnForChanges(t *testing.T) {
	e := newEnv(t)
	e.proj.status = project.StatusPending
	c := e.client(t)
	tok := e.login(t, c, "ana.prado@example.com")
	_, body := get(t, c, e.srv.URL+"/projetos/5")
	wantAll(t, body, `name="decision" value="return"`)
	resp, _ := post(t, c, e.srv.URL+"/aprovacoes/5", url.Values{"csrf": {tok}, "decision": {"return"}, "reason": {"Falta o prazo"}, "from": {"ficha"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/aprovacoes?m=return" {
		t.Fatalf("devolver: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	e.proj.status = project.StatusDraft
	e.proj.history = []project.HistoryEntry{{Action: project.ActReturn, ActorName: "Ana Prado", Reason: "Falta <b>prazo",
		From: project.StatusPending, To: project.StatusDraft}}
	c2 := e.client(t)
	e.login(t, c2, "carla.nunes@example.com")
	for _, path := range []string{"/projetos/5", "/projetos/5/editar"} {
		_, body := get(t, c2, e.srv.URL+path)
		wantAll(t, body, "Projeto devolvido para correção.", "Falta &lt;b&gt;prazo")
	}
	e.proj.history = append(e.proj.history, project.HistoryEntry{Action: project.ActSubmit})
	if _, body := get(t, c2, e.srv.URL+"/projetos/5"); strings.Contains(body, "Projeto devolvido para correção.") {
		t.Error("reenviado, o aviso some")
	}
}

// Retirar (F10): botão só para quem cadastrou, motivo opcional; decidido antes, a retirada é recusada.
func TestWithdrawRequest(t *testing.T) {
	e := newEnv(t)
	e.proj.status = project.StatusPending
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	_, body := get(t, c, e.srv.URL+"/projetos/5")
	wantAll(t, body, `name="op" value="withdraw"`, "Retirar pedido")
	f := url.Values{"csrf": {tok}, "op": {"withdraw"}, "seen": {"pending_approval"}}
	resp, _ := post(t, c, e.srv.URL+"/projetos/5/acao", f)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/projetos/5?m=withdraw" {
		t.Fatalf("retirar: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if call, _ := e.proj.last(); call.Op != "act:withdraw" || call.Arg != "pending_approval|" {
		t.Errorf("chamada: %+v", call)
	}
	e.proj.nextErr = project.ErrStatus
	if resp, body := post(t, c, e.srv.URL+"/projetos/5/acao", f); resp.StatusCode != http.StatusConflict || !strings.Contains(body, "O status do projeto mudou") {
		t.Errorf("já decidido: %d", resp.StatusCode)
	}
	c2 := e.client(t)
	e.login(t, c2, "ana.prado@example.com")
	if _, body := get(t, c2, e.srv.URL+"/projetos/5"); strings.Contains(body, `value="withdraw"`) {
		t.Error("o aprovador não retira")
	}
}

// Reabrir (F10): botão no concluído, motivo obrigatório.
func TestReopen(t *testing.T) {
	e := newEnv(t)
	e.proj.status = project.StatusDone
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	_, body := get(t, c, e.srv.URL+"/projetos/5")
	wantAll(t, body, `name="op" value="reopen"`, "Reabrir")
	f := url.Values{"csrf": {tok}, "op": {"reopen"}, "seen": {"done"}}
	if resp, _ := post(t, c, e.srv.URL+"/projetos/5/acao", f); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("sem motivo: %d", resp.StatusCode)
	}
	if _, n := e.proj.last(); n != 0 {
		t.Error("sem motivo não chega ao armazenamento")
	}
	f.Set("reason", "Faltou um item")
	if resp, _ := post(t, c, e.srv.URL+"/projetos/5/acao", f); resp.Header.Get("Location") != "/projetos/5?m=reopen" {
		t.Errorf("reabrir: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if call, _ := e.proj.last(); call.Op != "act:reopen" || call.Arg != "done|Faltou um item" {
		t.Errorf("chamada: %+v", call)
	}
}

func TestApprovalNeedsReasonAndValidDecision(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "ana.prado@example.com")
	resp, body := post(t, c, e.srv.URL+"/aprovacoes/5", url.Values{"csrf": {tok}, "decision": {"approve"}, "reason": {"ok"}})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Escreva o motivo") {
		t.Fatalf("motivo curto: %d", resp.StatusCode)
	}
	resp, _ = post(t, c, e.srv.URL+"/aprovacoes/5", url.Values{"csrf": {tok}, "decision": {"archive"}, "reason": {"Motivo"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("decisão desconhecida: %d", resp.StatusCode)
	}
	if _, n := e.proj.last(); n != 0 {
		t.Fatal("nada deveria ser gravado")
	}
}

func TestApprovalDeniedShowsMessage(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "ana.prado@example.com")
	cases := map[error]int{project.ErrNotApprover: http.StatusForbidden, project.ErrSoD: http.StatusForbidden,
		project.ErrStatus: http.StatusConflict}
	for err, want := range cases {
		e.proj.nextErr = err
		resp, _ := post(t, c, e.srv.URL+"/aprovacoes/5", url.Values{"csrf": {tok}, "decision": {"approve"}, "reason": {"Motivo"}})
		if resp.StatusCode != want {
			t.Errorf("%v: %d, esperado %d", err, resp.StatusCode, want)
		}
	}
}

// --- substitutos -----------------------------------------------------------------------

func TestSubstitutesPermissionAndReauth(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "ana.prado@example.com") // aprovadora, sem admin.identity.manage
	if code, _ := get(t, c, e.srv.URL+"/admin/substitutos"); code != http.StatusForbidden {
		t.Fatalf("sem permissão: %d", code)
	}
	if resp, _ := post(t, c, e.srv.URL+"/admin/substitutos", url.Values{"csrf": {tok}, "approver_id": {"1"},
		"action": {"set"}, "substitute_id": {"2"}}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST sem permissão: %d", resp.StatusCode)
	}
	c2 := e.client(t)
	tok2 := e.login(t, c2, "fabio.lins@example.com")
	resp, err := c2.Get(e.srv.URL + "/admin/substitutos")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/reauth?next=/admin/substitutos" {
		t.Fatalf("sem reautenticação: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, _ = post(t, c2, e.srv.URL+"/admin/substitutos", url.Values{"csrf": {tok2}, "approver_id": {"1"},
		"action": {"remove"}})
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/reauth") {
		t.Fatalf("POST sem reautenticação: %d", resp.StatusCode)
	}
	if _, n := e.proj.last(); n != 0 {
		t.Fatal("nada deveria ser gravado")
	}
}

func TestSubstitutesSetAndRemove(t *testing.T) {
	e := newEnv(t)
	c, tok := e.adminWithReauth(t)
	code, body := get(t, c, e.srv.URL+"/admin/substitutos")
	if code != http.StatusOK || !strings.Contains(body, "Bruno Teles") || !strings.Contains(body, "não decide") {
		t.Fatalf("tela de substitutos: %d", code)
	}
	resp, _ := post(t, c, e.srv.URL+"/admin/substitutos", url.Values{"csrf": {tok}, "approver_id": {"1"},
		"action": {"set"}, "substitute_id": {"3"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/admin/substitutos?m=saved" {
		t.Fatalf("definir: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if call, _ := e.proj.last(); call.Op != "set_substitute" || call.ID != 1 || call.Arg != "3" || call.Actor.ID != 6 {
		t.Fatalf("chamada inesperada %+v", call)
	}
	e.proj.nextErr = project.ErrSubstitute
	resp, body = post(t, c, e.srv.URL+"/admin/substitutos", url.Values{"csrf": {tok}, "approver_id": {"1"},
		"action": {"set"}, "substitute_id": {"1"}})
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "Substituto inválido") {
		t.Fatalf("substituto inválido: %d", resp.StatusCode)
	}
	e.proj.nextErr = project.ErrSelfAssign
	resp, body = post(t, c, e.srv.URL+"/admin/substitutos", url.Values{"csrf": {tok}, "approver_id": {"1"},
		"action": {"set"}, "substitute_id": {"6"}})
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "alterar o próprio acesso está desligado") {
		t.Fatalf("P5 no substituto: %d", resp.StatusCode)
	}
	e.proj.nextErr = project.ErrNoChange
	resp, _ = post(t, c, e.srv.URL+"/admin/substitutos", url.Values{"csrf": {tok}, "approver_id": {"2"}, "action": {"remove"}})
	if resp.Header.Get("Location") != "/admin/substitutos?m=nochange" {
		t.Fatalf("remover sem substituto: %s", resp.Header.Get("Location"))
	}
	resp, _ = post(t, c, e.srv.URL+"/admin/substitutos", url.Values{"csrf": {tok}, "approver_id": {"x"}, "action": {"set"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("id inválido: %d", resp.StatusCode)
	}
}

func TestAdminSeesSubstitutesLink(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "fabio.lins@example.com")
	if _, body := get(t, c, e.srv.URL+"/admin"); !strings.Contains(body, `href="/admin/substitutos"`) {
		t.Fatal("administrador deveria ver o link de substitutos")
	}
}

func TestFormatDates(t *testing.T) {
	d := time.Date(2027, 3, 31, 0, 0, 0, 0, time.UTC)
	if formatDate(LangPT, d) != "31/03/2027" || formatDate(LangEN, d) != "03/31/2027" {
		t.Fatal("data no formato do idioma")
	}
	at := time.Date(2026, 12, 20, 15, 4, 0, 0, time.UTC) // 12:04 em São Paulo
	if formatDateTime(LangPT, at) != "20/12/2026 12:04" || formatDateTime(LangEN, at) != "12/20/2026 12:04 PM" {
		t.Fatalf("data e hora: %s / %s", formatDateTime(LangPT, at), formatDateTime(LangEN, at))
	}
}

// --- funcionalidade 1.3 (falso) --------------------------------------------------

func (m *memProjects) List(_ context.Context, f project.ListFilter) ([]project.Project, error) {
	m.mu.Lock()
	m.lastFilter = f
	m.mu.Unlock()
	if f.Archived {
		p := sampleProject(project.StatusDone)
		p.Archived = true
		return []project.Project{p}, nil
	}
	late := sampleProject(project.StatusInProgress)
	late.Due = late.Due.AddDate(0, 0, 12)
	waiting := sampleProject(project.StatusPending)
	waiting.ID = 7
	return []project.Project{late, waiting}, nil
}
func (m *memProjects) ListOwners(context.Context, project.Actor, bool) ([]project.Person, error) {
	return samplePeople(), nil
}

// Allowed imita a regra: Carla (3) conduz, Ana (1) cancela, root tudo, conforme o status do projeto 5.
func (m *memProjects) Allowed(_ context.Context, a project.Actor, p project.Project) (map[string]bool, error) {
	out := map[string]bool{}
	out["change_approver"] = p.Status != project.StatusDraft && (a.ID == 1 || a.BreakGlass)
	if p.Status != project.StatusInProgress {
		out[project.AllowDecide] = p.Status == project.StatusPending && a.ID == p.ApproverID
		out["reopen"] = p.Status == project.StatusDone && a.ID == p.OwnerID
		out["withdraw"] = p.Status == project.StatusPending && a.ID == p.RequesterID
		return out, nil
	}
	if a.ID == 3 || a.ID == 1 || a.BreakGlass {
		out[project.AllowAccess] = true
	}
	if a.ID == 3 || a.BreakGlass {
		out["pause"], out["block"], out["complete"], out["change_due"] = true, true, true, true
		out["edit"] = true
	}
	if a.ID == 1 || a.BreakGlass {
		out["cancel"] = true
	}
	return out, nil
}
func (m *memProjects) Act(_ context.Context, a project.Actor, id int64, op project.Op, seen, reason string) error {
	return m.record(projCall{Op: "act:" + string(op), Actor: a, ID: id, Arg: seen + "|" + reason})
}
func (m *memProjects) ChangeDue(_ context.Context, a project.Actor, id int64, seen, seenDue, due, reason string) error {
	return m.record(projCall{Op: "due", Actor: a, ID: id, Arg: seen + "|" + seenDue + "|" + due + "|" + reason})
}

func TestSubstitutesApproverWithoutAccess(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "fabio.lins@example.com")
	reauth(t, e, c, tok)
	_, body := get(t, c, e.srv.URL+"/admin/substitutos")
	section := func(name string) string {
		t.Helper()
		_, after, ok := strings.Cut(body, "<h2>"+name+"</h2>")
		if !ok {
			t.Fatalf("faltou %q", name)
		}
		out, _, _ := strings.Cut(after, "</section>")
		return out
	}
	const set, remove, off, stuck = `value="set"`, `value="remove"`, "Aprovador sem acesso", "ninguém pode decidir agora: 1"
	if s := section("Ana Prado"); strings.Contains(s, off) || strings.Contains(s, stuck) || !strings.Contains(s, set) {
		t.Error("aprovador válido: sem aviso e com escolha")
	}
	if s := section("Sem acesso, com pedido"); !strings.Contains(s, off) || !strings.Contains(s, stuck) || !strings.Contains(s, set) {
		t.Error("com pedido aguardando: aviso e escolha")
	}
	if s := section("Sem acesso, sem pedido"); !strings.Contains(s, off) || strings.Contains(s, set) || !strings.Contains(s, remove) {
		t.Error("sem pedido: só remover")
	}
}
