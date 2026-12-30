package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"pmo-si/internal/audit"
	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

// Projects é o que a web precisa para cadastro e aprovação (funcionalidade 1.2).
type Projects interface {
	Owners(ctx context.Context) ([]project.Person, error)
	Approvers(ctx context.Context) ([]project.Person, error)
	Get(ctx context.Context, id int64) (project.Project, bool, error)
	Drafts(ctx context.Context, requesterID int64) ([]project.Project, error)
	Pending(ctx context.Context, a project.Actor) ([]project.Pending, error)
	History(ctx context.Context, viewer project.Actor, projectID int64) ([]project.HistoryEntry, error)
	Create(ctx context.Context, a project.Actor, in project.Input) (int64, error)
	UpdateDraft(ctx context.Context, a project.Actor, id int64, in project.Input, submit bool) error
	Submit(ctx context.Context, a project.Actor, id int64) error
	CancelDraft(ctx context.Context, a project.Actor, id int64, reason string) error
	Decide(ctx context.Context, a project.Actor, id int64, dec project.Decision, reason string) error
	Substitutes(ctx context.Context) ([]project.SubstituteRow, error)
	SetSubstitute(ctx context.Context, a project.Actor, approverID, substituteID int64) error
	RemoveSubstitute(ctx context.Context, a project.Actor, approverID int64) error
	// Funcionalidade 1.3: listas, ficha e condução do projeto.
	List(ctx context.Context, f project.ListFilter) ([]project.Project, error)
	ListOwners(ctx context.Context, viewer project.Actor, archived bool) ([]project.Person, error)
	Allowed(ctx context.Context, a project.Actor, p project.Project) (map[string]bool, error)
	Act(ctx context.Context, a project.Actor, id int64, op project.Op, seen, reason string) error
	Requests // pedidos de prazo (F14)
	Plans    // etapas e atividades (1.4)
	Mine     // Meus itens e Início (1.5)
	// Healths calcula a saúde dos projetos em andamento (1.6).
	Healths(ctx context.Context, projects []project.Project) (map[int64]project.Health, error)
	Dependencies // dependências entre atividades (2.2)
	// Modelos (2.4), referência (8.5) e troca do responsável.
	ApplyTemplate(ctx context.Context, a project.Actor, projectID, templateID int64) error
	SetReference(ctx context.Context, a project.Actor, projectID int64, key string) error
	Duplicate(ctx context.Context, a project.Actor, sourceID int64, c project.CopyInput) (project.Copied, error)
	ChangeApprover(ctx context.Context, a project.Actor, id int64, seen string, seenApprover, newApprover int64, reason string) error
	ChangeOwner(ctx context.Context, a project.Actor, id int64, seen string, seenOwner, newOwner int64, reason string) error
	// Snapshots lista os retratos diários do projeto (2.1).
	Snapshots(ctx context.Context, projectID int64) ([]project.Snapshot, error)
	// ActivityReport lista as atividades dos projetos ativos para o CSV (3.3).
	ActivityReport(ctx context.Context, viewer project.Actor) ([]project.MyActivity, error)
	// Fase 6: detalhes, edição, evidência e importação.
	Details(ctx context.Context, projectID int64) (project.Details, error)
	Edit(ctx context.Context, a project.Actor, id int64, seen string, in project.EditInput, reason string) error
	Evidences(ctx context.Context, projectID int64) (map[int64][]project.Evidence, error)
	EvidenceFile(ctx context.Context, a project.Actor, projectID, id int64) (project.Evidence, []byte, error)
	ScanCounts(ctx context.Context) (project.ScanCounts, error) // antivírus (14.5)
	PreviewImport(ctx context.Context, a project.Actor, data []byte) (project.Import, []project.ImportError, error)
	Comments      // comentários (7.2)
	ProjectAccess // acesso por projeto (8.3)
	ImportProject(ctx context.Context, a project.Actor, data []byte) (int64, []project.ImportError, error)
}

// projectRoutes registra as telas. Sem armazenamento, as abas continuam "em construção".
func (s *Server) projectRoutes() {
	if s.d.Projects == nil {
		s.construction("/projetos/novo", "menu.new_project", rbac.ProjectCreate)
		s.construction("/aprovacoes", "menu.approvals", rbac.ProjectApprove)
		s.construction("/projetos", "menu.projects", rbac.ProjectView)
		s.construction("/arquivados", "menu.archived", rbac.ProjectView)
		s.construction("/painel", "menu.dashboard", rbac.TeamDashboardView)
		return
	}
	h := func(pattern string, perm rbac.Permission, fn http.HandlerFunc) {
		s.mux.Handle(pattern, s.authed(s.require(perm, fn)))
	}
	h("GET /projetos/novo", rbac.ProjectCreate, s.projectNewForm)
	h("POST /projetos/novo", rbac.ProjectCreate, s.projectCreate)
	h("GET "+importPath, rbac.ProjectCreate, s.importForm)
	h("POST "+importPath, rbac.ProjectCreate, s.projectImport)
	h("GET "+importPath+"/modelo.csv", rbac.ProjectCreate, s.importSample)
	h("GET /projetos", rbac.ProjectView, s.projectList)
	h("GET /projetos/{id}/exportar", rbac.ProjectView, s.projectExport)
	h("GET /projetos/{id}/exportar.csv", rbac.ProjectView, s.projectExportCSV)
	h("GET /projetos/{id}/exportar.pdf", rbac.ProjectView, s.projectDossier)
	h("GET /projetos/{id}/evidencias/{item}", rbac.ProjectView, s.evidenceDownload)
	h("POST /projetos/{id}/dados", rbac.ProjectManage, s.projectSaveText)
	h("GET /arquivados", rbac.ProjectView, s.archivedList)
	h("GET /projetos/{id}", rbac.ProjectView, s.projectView)
	// Quem pode cada ação é conferido no store, na transação (D1–D3).
	h("POST /projetos/{id}/acao", rbac.ProjectView, s.projectAct)
	h("GET /projetos/{id}/editar", rbac.ProjectCreate, s.projectEditForm)
	h("POST /projetos/{id}/editar", rbac.ProjectCreate, s.projectUpdate)
	h("POST /projetos/{id}/enviar", rbac.ProjectCreate, s.projectSubmit)
	h("POST /projetos/{id}/cancelar-rascunho", rbac.ProjectCreate, s.projectCancelDraft)
	h("GET /aprovacoes", rbac.ProjectApprove, s.approvalsList)
	h("POST /aprovacoes/{id}", rbac.ProjectApprove, s.approvalDecide)
	s.planRoutes(h)
	s.dashboardRoutes(h)
	s.depsRoutes(h)
	s.extrasRoutes(h)
	s.commentRoutes(h)
	s.accessRoutes(h)
	s.approverRoutes(h)
	s.requestRoutes(h)
	s.duplicateRoutes(h)
	// Substitutos mudam quem pode aprovar: alteração crítica, pede a senha de novo (D2, S12).
	s.mux.Handle("GET /admin/substitutos", s.authed(s.require(rbac.AdminIdentityManage,
		s.RequireReauth(http.HandlerFunc(s.substitutesForm)))))
	s.mux.Handle("POST /admin/substitutos", s.authed(s.require(rbac.AdminIdentityManage,
		s.reauthPost(http.HandlerFunc(s.substitutesUpdate)))))
}

func projectActor(r *http.Request) project.Actor {
	p := principal(r)
	return project.Actor{ID: p.UserID, BreakGlass: p.BreakGlass}
}

// --- avisos --------------------------------------------------------------------

var projectNotices = map[string]notice{
	"draft":     {"ok", "project.ok.draft"},
	"submitted": {"ok", "project.ok.submitted"},
	"cancelled": {"ok", "project.ok.cancelled"},
	"approve":   {"ok", "approvals.ok.approve"},
	"reject":    {"ok", "approvals.ok.reject"},
	"cancel":    {"ok", "approvals.ok.cancel"},
	"return":    {"ok", "approvals.ok.return"},
	"saved":     {"ok", "identity.ok.saved"},
	"nochange":  {"ok", "identity.ok.nochange"},
	"withdraw":  {"ok", "project.ok.withdraw"},
	"pause":     {"ok", "project.ok.pause"},
	"block":     {"ok", "project.ok.block"},
	"resume":    {"ok", "project.ok.resume"},
	"reopen":    {"ok", "project.ok.reopen"},
	"archive":   {"ok", "project.ok.archive"},
	"unarchive": {"ok", "project.ok.unarchive"},

	"acceptance_request":  {"ok", "request.ok.acceptance_request"},
	"acceptance_withdraw": {"ok", "request.ok.acceptance_withdraw"},
	"acceptance_approve":  {"ok", "request.ok.acceptance_approve"},
	"acceptance_refuse":   {"ok", "request.ok.acceptance_refuse"},

	"due_request":  {"ok", "request.ok.due_request"},
	"due_withdraw": {"ok", "request.ok.due_withdraw"},
	"due_approve":  {"ok", "request.ok.due_approve"},
	"due_refuse":   {"ok", "request.ok.due_refuse"},

	"stage_saved":      {"ok", "stage.ok.saved"},
	"stage_moved":      {"ok", "stage.ok.moved"},
	"stage_removed":    {"ok", "stage.ok.removed"},
	"activity_saved":   {"ok", "activity.ok.saved"},
	"activity_removed": {"ok", "activity.ok.removed"},
	"activity_status":  {"ok", "activity.ok.status"},
	"owner":            {"ok", "owner.ok"},
	"approver":         {"ok", "approver.ok"},
	"reference":        {"ok", "reference.ok"},
	"template":         {"ok", "template.ok.applied"},
	"duplicated":       {"ok", "duplicate.ok"},
	"duplicated_moved": {"warn", "duplicate.ok_moved"},
	"edited":           {"ok", "project.ok.edited"},
	"imported":         {"ok", "import.ok"},
	"dep_added":        {"ok", "deps.ok.added"},
	"dep_removed":      {"ok", "deps.ok.removed"},
	"dep_resolved":     {"ok", "deps.ok.resolved"},
	"comment_added":    {"ok", "comments.ok.added"},
	"comment_removed":  {"ok", "comments.ok.removed"},
	"access":           {"ok", "access.ok"},
}

func projectNotice(r *http.Request) *notice {
	if n, ok := projectNotices[r.URL.Query().Get("m")]; ok {
		return &n
	}
	return nil
}

// ruleError traduz o erro da gravação: campo do formulário (se houver), aviso e status.
// ok = false para erro inesperado (vira erro interno).
func ruleError(err error) (field string, n notice, status int, ok bool) {
	switch {
	case errors.Is(err, project.ErrSoD):
		return "approver_id", notice{"error", "project.err.sod"}, http.StatusForbidden, true
	case errors.Is(err, project.ErrApproverRole):
		return "approver_id", notice{"error", "project.err.approver_role"}, http.StatusForbidden, true
	case errors.Is(err, project.ErrOwnerRole):
		return "owner_id", notice{"error", "project.err.owner_role"}, http.StatusForbidden, true
	case errors.Is(err, project.ErrNotApprover):
		return "", notice{"error", "approvals.err.not_approver"}, http.StatusForbidden, true
	case errors.Is(err, project.ErrNotRequester):
		return "", notice{"error", "project.err.not_requester"}, http.StatusForbidden, true
	case errors.Is(err, project.ErrStatus):
		return "", notice{"error", "project.err.status"}, http.StatusConflict, true
	case errors.Is(err, project.ErrDueChanged):
		return "", notice{"error", "project.err.due_changed"}, http.StatusConflict, true
	case errors.Is(err, project.ErrTextChanged):
		return "", notice{"error", "project.err.text_changed"}, http.StatusConflict, true
	case errors.Is(err, project.ErrDetailsMissing):
		return "", notice{"error", "details.err.submit"}, http.StatusBadRequest, true
	case errors.Is(err, project.ErrDataDetail):
		return "", notice{"error", "details.err.data_required"}, http.StatusBadRequest, true
	case errors.Is(err, project.ErrRiskMissing):
		return "", notice{"error", "risk.err.submit"}, http.StatusBadRequest, true
	case errors.Is(err, project.ErrNoActivities):
		return "", notice{"error", "plan.err.no_activity"}, http.StatusBadRequest, true
	case errors.Is(err, project.ErrOwnerChanged):
		return "", notice{"error", "owner.err.changed"}, http.StatusConflict, true
	case errors.Is(err, project.ErrSubstitute):
		return "", notice{"error", "subst.err.invalid"}, http.StatusForbidden, true
	case errors.Is(err, project.ErrSelfAssign):
		return "", notice{"error", "identity.err.self_assign"}, http.StatusForbidden, true
	case errors.Is(err, project.ErrNotManager):
		return "", notice{"error", "project.err.not_manager"}, http.StatusForbidden, true
	case errors.Is(err, project.ErrNotAssignee):
		return "", notice{"error", "activity.err.not_assignee"}, http.StatusForbidden, true
	case errors.Is(err, project.ErrAssigneeRole):
		return "", notice{"error", "activity.err.assignee_role"}, http.StatusForbidden, true
	case errors.Is(err, project.ErrItemChanged):
		return "", notice{"error", "plan.err.changed"}, http.StatusConflict, true
	case errors.Is(err, project.ErrRequestPending):
		return "", notice{"error", "request.err.pending"}, http.StatusConflict, true
	case errors.Is(err, project.ErrDuePast):
		return "", notice{"error", "request.err.due_past"}, http.StatusConflict, true
	case errors.Is(err, project.ErrNamedPerson):
		return "", notice{"error", "request.err.named"}, http.StatusForbidden, true
	case errors.Is(err, project.ErrNotAuthorOfAsk):
		return "", notice{"error", "request.err.withdraw"}, http.StatusForbidden, true
	case errors.Is(err, project.ErrInvalid):
		return "", notice{"error", "identity.err.invalid"}, http.StatusBadRequest, true
	}
	return "", notice{}, 0, false
}

// --- formulário de projeto -------------------------------------------------------

type projectFormData struct {
	Notice    *notice
	New       bool
	ID        int64
	In        project.Input
	Owners    []project.Person
	Approvers []project.Person
	Errors    project.FieldErrors
	Drafts    []project.Project
	Returned  *project.HistoryEntry // devolução ainda não reenviada (F10)
	MinDue    string
	MaxDue    string
}

func projectInput(r *http.Request) project.Input {
	owner, _ := parseID(r.PostFormValue("owner_id"))
	approver, _ := parseID(r.PostFormValue("approver_id"))
	return project.Input{Title: r.PostFormValue("title"), Objective: r.PostFormValue("objective"),
		OwnerID: owner, ApproverID: approver, Due: r.PostFormValue("due"), Risk: riskInput(r), Details: detailsInput(r),
		Restricted: r.PostFormValue("visibility") == "restricted"}.Clean()
}

// formAction lê o botão escolhido (D4 = A): "draft", "plan" (rascunho e ir às atividades) ou "submit".
func formAction(r *http.Request) (submit, ok bool) {
	switch r.PostFormValue("action") {
	case "draft", "plan":
		return false, true
	case "submit":
		return true, true
	}
	return false, false
}

// checkForm valida o formulário; para enviar à aprovação, vale também a regra de risco (F7.4).
func (s *Server) checkForm(f *projectFormData, submit bool) bool {
	f.Errors = project.Validate(f.In, s.d.Now())
	if submit {
		missing, err := f.In.MissingToSubmit()
		for k, v := range missing {
			f.Errors[k] = v
		}
		if _, n, _, ok := ruleError(err); ok {
			f.Notice = &n
		}
	}
	return len(f.Errors) == 0
}

// savedURL é a ficha com o aviso; "plan" vai direto às etapas.
func savedURL(r *http.Request, id int64, submit bool) string {
	u := projectPath(id) + "?m=" + savedKey(submit)
	if r.PostFormValue("action") == "plan" {
		u += "#etapas"
	}
	return u
}

// fillForm carrega as listas de pessoas e os limites do prazo.
func (s *Server) fillForm(r *http.Request, f *projectFormData) error {
	var err error
	if f.Owners, err = s.d.Projects.Owners(r.Context()); err != nil {
		return err
	}
	if f.Approvers, err = s.d.Projects.Approvers(r.Context()); err != nil {
		return err
	}
	if f.New {
		if f.Drafts, err = s.d.Projects.Drafts(r.Context(), principal(r).UserID); err != nil {
			return err
		}
	}
	if !f.New {
		hist, err := s.d.Projects.History(r.Context(), projectActor(r), f.ID)
		if err != nil {
			return err
		}
		f.Returned = project.Returned(hist)
	}
	today := project.Today(s.d.Now())
	f.MinDue, f.MaxDue = today.Format("2006-01-02"), today.AddDate(5, 0, 0).Format("2006-01-02")
	return nil
}

func (s *Server) renderProjectForm(w http.ResponseWriter, r *http.Request, status int, f projectFormData) {
	if err := s.fillForm(r, &f); err != nil {
		s.internal(w, r, err)
		return
	}
	title := "project.edit"
	if f.New {
		title = "project.new"
	}
	s.render(w, r, status, "project_form", title, f)
}

func (s *Server) projectNewForm(w http.ResponseWriter, r *http.Request) {
	s.renderProjectForm(w, r, http.StatusOK, projectFormData{New: true, Notice: projectNotice(r)})
}

func (s *Server) projectCreate(w http.ResponseWriter, r *http.Request) {
	submit, ok := formAction(r)
	if !ok {
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	f := projectFormData{New: true, In: projectInput(r)}
	if !s.checkForm(&f, submit) {
		s.renderProjectForm(w, r, http.StatusBadRequest, f)
		return
	}
	if submit { // a tela não oferece; o projeto novo ainda não tem atividade (F11, 11.4)
		s.projectFormError(w, r, f, project.ErrNoActivities)
		return
	}
	id, err := s.d.Projects.Create(r.Context(), projectActor(r), f.In)
	if err != nil {
		s.projectFormError(w, r, f, err)
		return
	}
	http.Redirect(w, r, savedURL(r, id, false), http.StatusSeeOther)
}

func (s *Server) projectFormError(w http.ResponseWriter, r *http.Request, f projectFormData, err error) {
	field, n, status, ok := ruleError(err)
	if !ok {
		s.internal(w, r, err)
		return
	}
	f.Notice = &n
	if field != "" {
		f.Errors = project.FieldErrors{field: n.Key}
	}
	s.renderProjectForm(w, r, status, f)
}

func savedKey(submit bool) string {
	if submit {
		return "submitted"
	}
	return "draft"
}

func projectPath(id int64) string { return "/projetos/" + strconv.FormatInt(id, 10) }

// loadProject busca o projeto do {id}; responde 404 quando não existe. Rascunho ou projeto
// restrito fora do alcance recebe o mesmo 404 (planos F7.5 e F8), e a recusa fica no log. Toda rota de projeto passa por aqui.
func (s *Server) loadProject(w http.ResponseWriter, r *http.Request) (project.Project, bool) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return project.Project{}, false
	}
	p, found, err := s.d.Projects.Get(r.Context(), id)
	if err != nil {
		s.internal(w, r, err)
		return project.Project{}, false
	}
	if found {
		if found, err = s.d.Projects.CanSee(r.Context(), projectActor(r), id); err != nil {
			s.internal(w, r, err)
			return project.Project{}, false
		}
		if !found {
			s.recordHidden(r, p)
		}
	}
	if !found {
		s.notFound(w, r)
		return project.Project{}, false
	}
	return p, true
}

// recordHidden grava a tentativa de abrir projeto fora do alcance.
func (s *Server) recordHidden(r *http.Request, p project.Project) {
	reason := "restricted"
	if p.Status == project.StatusDraft || !p.Restricted { // aberto e fora do alcance: rascunho cancelado (12.1)
		reason = "draft"
	}
	s.recordDenied(r, reason)
}

// recordDenied grava a recusa de uma tela. A falha de gravação só vai para o log: a resposta já é de recusa,
// e um 500 revelaria que o projeto existe.
func (s *Server) recordDenied(r *http.Request, reason string) {
	p := principal(r)
	if err := s.d.Audit.Record(r.Context(), audit.Event{ActorID: audit.ID(p.UserID), BreakGlass: p.BreakGlass, Type: audit.AccessDenied,
		Result: audit.Denied, Detail: map[string]string{"reason": reason, "path": r.URL.Path}}); err != nil {
		s.d.Logger.Error("denied_event_failed", "error", err.Error())
	}
}

// canEditDraft decide só o que a tela mostra; o servidor confere de novo na gravação.
func canEditDraft(r *http.Request, p project.Project) bool {
	pr := principal(r)
	return p.Status == project.StatusDraft && (pr.BreakGlass || pr.UserID == p.RequesterID) && pr.Perms.Has(rbac.ProjectCreate)
}

func (s *Server) projectEditForm(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return
	}
	if !canEditDraft(r, p) {
		s.renderProjectView(w, r, http.StatusOK, p, projectViewData{Editing: true})
		return
	}
	details, err := s.d.Projects.Details(r.Context(), p.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	in := project.Input{Risk: p.Risk, Details: details, Title: p.Title, Objective: p.Objective, OwnerID: p.OwnerID, ApproverID: p.ApproverID,
		Due: p.Due.Format("2006-01-02"), Restricted: p.Restricted}
	s.renderProjectForm(w, r, http.StatusOK, projectFormData{ID: p.ID, In: in})
}

func (s *Server) projectUpdate(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return
	}
	id := p.ID
	submit, ok := formAction(r)
	if !ok {
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	f := projectFormData{ID: id, In: projectInput(r)}
	if !s.checkForm(&f, submit) {
		s.renderProjectForm(w, r, http.StatusBadRequest, f)
		return
	}
	err := s.d.Projects.UpdateDraft(r.Context(), projectActor(r), id, f.In, submit)
	if errors.Is(err, project.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.projectFormError(w, r, f, err)
		return
	}
	if submit {
		s.alertApprovers(r)
	}
	http.Redirect(w, r, savedURL(r, id, submit), http.StatusSeeOther)
}

// --- resumo do projeto -------------------------------------------------------------

type projectViewData struct {
	Notice  *notice
	Project project.Project
	Health  project.Health // vazia fora de Em andamento (1.6)
	Chart   chartData      // andamento (2.1)
	extrasView
	commentsView
	History      []project.HistoryEntry
	Returned     *project.HistoryEntry // rascunho devolvido para correção (F10)
	CanEdit      bool
	Editing      bool               // tela Editar projeto, em vez da ficha (6.1)
	In           *project.EditInput // texto na tela de edição: o digitado ou o gravado
	Errors       project.FieldErrors
	Tag          string // conteúdo gravado agora, para recusar edição por cima de outra
	Details      project.Details
	Access       []project.AccessEntry // quem foi adicionado (8.3)
	DraftOnly    bool                  // rascunho, ou cancelado como rascunho: visibilidade de rascunho (12.1)
	CanAccess    bool
	Decide       bool   // aprovar, devolver, reprovar ou cancelar na ficha (6.1)
	CanCopy      bool   // duplicar (F10): quem pode cadastrar projeto
	AcceptReason string // justificativa do envio para aceite, devolvida no erro
	AskReason    string // motivo digitado na decisão de um pedido, devolvido no erro
	Pencil       bool   // há algo que a pessoa pode editar
	Reason       string
	Due          string           // novo prazo digitado, devolvido no erro
	Ops          map[string]bool  // ações da 1.3 que o usuário pode fazer agora
	Buttons      []project.Op     // botões de status visíveis, na ordem
	CanDue       bool             // pode pedir outro prazo: não há pedido pendente (F14)
	DueAsk       *project.Request // pedido de prazo pendente
	AcceptAsk    *project.Request // entrega aguardando o aceite
	Named        []project.Person // quem pode ser indicado para decidir
	NamedID      int64            // indicado no formulário, devolvido no erro
	MinDue       string
	MaxDue       string
	Plan         planView  // etapas e atividades (1.4)
	planErr      planError // o que foi digitado numa ação da seção que falhou
}

func (s *Server) projectView(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return
	}
	s.renderProjectView(w, r, http.StatusOK, p, projectViewData{Notice: projectNotice(r)})
}

func (s *Server) renderProjectView(w http.ResponseWriter, r *http.Request, status int, p project.Project, d projectViewData) {
	hist, err := s.d.Projects.History(r.Context(), projectActor(r), p.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	ops, err := s.d.Projects.Allowed(r.Context(), projectActor(r), p)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	d.Project, d.History, d.CanEdit, d.Ops, d.CanDue = p, hist, canEditDraft(r, p), ops, ops[string(project.OpChangeDue)]
	if p.Status == project.StatusDraft {
		d.Returned = project.Returned(hist)
	}
	if err := s.loadRequests(r, &d); err != nil {
		s.internal(w, r, err)
		return
	}
	d.DraftOnly = p.Status == project.StatusDraft || slices.ContainsFunc(hist, func(h project.HistoryEntry) bool { return h.Action == project.ActCancelDraft })
	d.CanCopy = principal(r).Perms.Has(rbac.ProjectCreate)
	d.Decide, d.CanAccess = ops[project.AllowDecide], ops[project.AllowAccess]
	if d.Access, err = s.d.Projects.Access(r.Context(), p.ID); err != nil {
		s.internal(w, r, err)
		return
	}
	d.Pencil = d.CanEdit || ops[string(project.OpEdit)] || d.CanDue || ops[string(project.OpChangeOwner)]
	if d.Details, err = s.d.Projects.Details(r.Context(), p.ID); err != nil {
		s.internal(w, r, err)
		return
	}
	saved := project.EditInput{Title: p.Title, Objective: p.Objective, Details: d.Details}
	if d.Tag = saved.Tag(); d.In == nil {
		d.In = &saved
	}
	if d.Plan, err = s.buildPlan(r, p, d.planErr); err != nil {
		s.internal(w, r, err)
		return
	}
	healths, err := s.d.Projects.Healths(r.Context(), []project.Project{p})
	if err != nil {
		s.internal(w, r, err)
		return
	}
	d.Health = healths[p.ID]
	snaps, err := s.d.Projects.Snapshots(r.Context(), p.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	kind := burnup
	if r.URL.Query().Get("grafico") == burndown {
		kind = burndown
	}
	d.Chart = buildChart(snaps, kind)
	if err := s.loadExtras(r, &d); err != nil {
		s.internal(w, r, err)
		return
	}
	if err := s.loadComments(r, p, &d.commentsView); err != nil {
		s.internal(w, r, err)
		return
	}
	for _, op := range project.StatusOps {
		if ops[string(op)] {
			d.Buttons = append(d.Buttons, op)
		}
	}
	today := project.Today(s.d.Now())
	d.MinDue, d.MaxDue = today.Format("2006-01-02"), today.AddDate(5, 0, 0).Format("2006-01-02")
	if d.Editing && (d.Pencil || d.Notice != nil) {
		s.render(w, r, status, "project_edit", "project.edit_active", d)
		return
	}
	s.render(w, r, status, "project_view", "project.view", d)
}

func (s *Server) projectSubmit(w http.ResponseWriter, r *http.Request) {
	s.projectAction(w, r, "submitted", func(a project.Actor, id int64) error {
		err := s.d.Projects.Submit(r.Context(), a, id)
		if err == nil {
			s.alertApprovers(r)
		}
		return err
	})
}

func (s *Server) projectCancelDraft(w http.ResponseWriter, r *http.Request) {
	reason := project.CleanReason(r.PostFormValue("reason"))
	s.projectAction(w, r, "cancelled", func(a project.Actor, id int64) error {
		if !project.ValidReason(reason) {
			return errReasonMissing
		}
		return s.d.Projects.CancelDraft(r.Context(), a, id, reason)
	})
}

// Erros de entrada conferidos no handler, antes de ir ao store.
var (
	errReasonMissing = errors.New("motivo obrigatório")
	errDueInvalid    = errors.New("prazo inválido")
)

// inputNotices traduz os erros de entrada das ações da ficha.
var inputNotices = map[error]string{
	errReasonMissing:    "project.err.reason",
	errDueInvalid:       "project.err.due",
	project.ErrNoChange: "project.err.same_due",

	project.ErrOpenActivities: "plan.err.open",
	errSameText:               "project.err.same_text",
}

func (s *Server) projectAct(w http.ResponseWriter, r *http.Request) {
	op := r.PostFormValue("op")
	if op == "complete" {
		s.completeWithoutAcceptance(w, r)
		return
	}
	if !project.ValidStatusOp(op) {
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	reason := project.CleanReason(r.PostFormValue("reason"))
	s.projectAction(w, r, op, func(a project.Actor, id int64) error {
		if !project.ReasonOK(project.Op(op), reason) {
			return errReasonMissing
		}
		return s.d.Projects.Act(r.Context(), a, id, project.Op(op), r.PostFormValue("seen"), reason)
	})
}

// projectAction roda uma ação da ficha (rascunho ou condução) e volta à ficha com aviso ou erro.
func (s *Server) projectAction(w http.ResponseWriter, r *http.Request, okKey string, run func(project.Actor, int64) error) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return
	}
	err := run(projectActor(r), p.ID)
	if err == nil {
		http.Redirect(w, r, projectPath(p.ID)+"?m="+okKey, http.StatusSeeOther)
		return
	}
	if errors.Is(err, project.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	d := projectViewData{Reason: r.PostFormValue("reason"), Due: r.PostFormValue("due"), Editing: editActions[okKey]}
	if d.NamedID, _ = parseID(r.PostFormValue("named_id")); okKey == "acceptance_request" {
		d.AcceptReason, d.Reason = d.Reason, ""
	}
	if okKey == "edited" {
		d.In = &project.EditInput{Title: r.PostFormValue("title"), Objective: r.PostFormValue("objective"), Details: detailsInput(r)}
	}
	var status int
	if key, isInput := inputNotices[err]; isInput {
		d.Notice, status = &notice{"error", key}, http.StatusBadRequest
	} else {
		field, n, st, known := ruleError(err)
		if !known {
			s.internal(w, r, err)
			return
		}
		if field != "" {
			n = notice{"error", "project.err.people_changed"} // pessoas mudaram desde o cadastro (SD3)
		}
		d.Notice, status = &n, st
	}
	s.renderProjectView(w, r, status, p, d)
}

// --- aprovações ---------------------------------------------------------------------

type approvalsData struct {
	Notice  *notice
	Items   []project.Pending
	Dues    []project.PendingRequest // pedidos de prazo (F14)
	Accepts []project.PendingRequest // entregas aguardando o aceite (F14)
	ErrorID int64                    // projeto em que o erro aconteceu
	AskID   int64                    // pedido em que o erro aconteceu
	Reason  string                   // motivo digitado, devolvido no erro
}

func (s *Server) approvalsList(w http.ResponseWriter, r *http.Request) {
	s.renderApprovals(w, r, http.StatusOK, approvalsData{Notice: projectNotice(r)})
}

func (s *Server) renderApprovals(w http.ResponseWriter, r *http.Request, status int, d approvalsData) {
	items, err := s.d.Projects.Pending(r.Context(), projectActor(r))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	d.Items = items
	asks, err := s.d.Projects.PendingRequests(r.Context(), projectActor(r))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	for _, a := range asks {
		if a.Kind == project.KindDue {
			d.Dues = append(d.Dues, a)
		} else {
			d.Accepts = append(d.Accepts, a)
		}
	}
	s.render(w, r, status, "approvals", "approvals.title", d)
}

func (s *Server) approvalDecide(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	dec := r.PostFormValue("decision")
	if !ok || !project.ValidDecision(dec) {
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	if _, ok := s.loadProject(w, r); !ok {
		return
	}
	reason := project.CleanReason(r.PostFormValue("reason"))
	d := approvalsData{ErrorID: id, Reason: reason}
	onView := r.PostFormValue("from") == "ficha" // decisão feita na ficha do projeto (6.1)
	fail := func(status int, n notice) {
		if !onView {
			d.Notice = &n
			s.renderApprovals(w, r, status, d)
		} else if p, ok := s.loadProject(w, r); ok {
			s.renderProjectView(w, r, status, p, projectViewData{Notice: &n, Reason: reason})
		}
	}
	if !project.ValidReason(reason) {
		fail(http.StatusBadRequest, notice{"error", "project.err.reason"})
		return
	}
	err := s.d.Projects.Decide(r.Context(), projectActor(r), id, project.Decision(dec), reason)
	if errors.Is(err, project.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		_, n, status, known := ruleError(err)
		if !known {
			s.internal(w, r, err)
			return
		}
		fail(status, n)
		return
	}
	if onView && dec != string(project.Return) { // devolvido, o substituto não abre mais a ficha
		http.Redirect(w, r, projectPath(id)+"?m="+dec, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/aprovacoes?m="+dec, http.StatusSeeOther)
}

// --- substitutos (Administração) -----------------------------------------------------

type substitutesData struct {
	Notice    *notice
	Rows      []project.SubstituteRow
	Approvers []project.Person
}

func (s *Server) substitutesForm(w http.ResponseWriter, r *http.Request) {
	s.renderSubstitutes(w, r, http.StatusOK, projectNotice(r))
}

func (s *Server) renderSubstitutes(w http.ResponseWriter, r *http.Request, status int, n *notice) {
	rows, err := s.d.Projects.Substitutes(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	approvers, err := s.d.Projects.Approvers(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.render(w, r, status, "admin_substitutes", "subst.title", substitutesData{Notice: n, Rows: rows, Approvers: approvers})
}

func (s *Server) substitutesUpdate(w http.ResponseWriter, r *http.Request) {
	approverID, okA := parseID(r.PostFormValue("approver_id"))
	action := r.PostFormValue("action")
	if !okA || (action != "set" && action != "remove") {
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	var err error
	if action == "set" {
		subID, okS := parseID(r.PostFormValue("substitute_id"))
		if !okS {
			s.renderError(w, r, http.StatusBadRequest, "badrequest")
			return
		}
		err = s.d.Projects.SetSubstitute(r.Context(), projectActor(r), approverID, subID)
	} else {
		err = s.d.Projects.RemoveSubstitute(r.Context(), projectActor(r), approverID)
	}
	switch {
	case err == nil:
		http.Redirect(w, r, r.URL.Path+"?m=saved", http.StatusSeeOther)
	case errors.Is(err, project.ErrNoChange):
		http.Redirect(w, r, r.URL.Path+"?m=nochange", http.StatusSeeOther)
	default:
		_, n, status, known := ruleError(err)
		if !known {
			s.internal(w, r, err)
			return
		}
		s.renderSubstitutes(w, r, status, &n)
	}
}
