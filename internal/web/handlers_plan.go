package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

// Etapas e atividades (funcionalidade 1.4, plano F1.4).

// Plans é o que a web precisa para etapas e atividades.
type Plans interface {
	Plan(ctx context.Context, projectID int64) (project.Plan, error)
	FullPlan(ctx context.Context, projectID int64) (project.Plan, error)
	PlanRights(ctx context.Context, a project.Actor, p project.Project) (project.PlanRights, error)
	Assignees(ctx context.Context) ([]project.Person, error)
	CreateStage(ctx context.Context, a project.Actor, projectID int64, name string) error
	RenameStage(ctx context.Context, a project.Actor, projectID, id int64, version int, name string) error
	MoveStage(ctx context.Context, a project.Actor, projectID, id int64, version int, up bool) error
	RemoveStage(ctx context.Context, a project.Actor, projectID, id int64, version int, reason string) error
	CreateActivity(ctx context.Context, a project.Actor, projectID int64, in project.ActivityInput) error
	UpdateActivity(ctx context.Context, a project.Actor, projectID, id int64, version int, in project.ActivityInput) error
	RemoveActivity(ctx context.Context, a project.Actor, projectID, id int64, version int, reason string) error
	SetActivityStatus(ctx context.Context, a project.Actor, projectID, id int64, version int, c project.StatusChange) error
}

func (s *Server) planRoutes(h func(pattern string, perm rbac.Permission, fn http.HandlerFunc)) {
	// Quem monta e quem atualiza é conferido no store, na transação (checkPlan, checkActivityStatus).
	// No rascunho monta quem cadastrou, que pode não ter project.manage (F6, D1 = A).
	h("POST /projetos/{id}/etapas", rbac.ProjectCreate, s.stageCreate)
	h("GET /projetos/{id}/etapas/{item}/editar", rbac.ProjectCreate, s.stageEditForm)
	h("POST /projetos/{id}/etapas/{item}/editar", rbac.ProjectCreate, s.stageRename)
	h("POST /projetos/{id}/etapas/{item}/mover", rbac.ProjectCreate, s.stageMove)
	h("POST /projetos/{id}/etapas/{item}/remover", rbac.ProjectCreate, s.stageRemove)
	h("GET /projetos/{id}/atividades/nova", rbac.ProjectCreate, s.activityNewForm)
	h("POST /projetos/{id}/atividades/nova", rbac.ProjectCreate, s.activityCreate)
	h("GET /projetos/{id}/atividades/{item}/editar", rbac.ProjectCreate, s.activityEditForm)
	h("POST /projetos/{id}/atividades/{item}/editar", rbac.ProjectCreate, s.activityUpdate)
	h("POST /projetos/{id}/atividades/{item}/remover", rbac.ProjectCreate, s.activityRemove)
	h("POST /projetos/{id}/atividades/{item}/status", rbac.ProjectView, s.activityStatus)
}

// --- seção da ficha --------------------------------------------------------------

type activityView struct {
	project.Activity
	Late      bool // vencida e não concluída, com o projeto ainda ativo
	AfterDue  bool // prazo depois do prazo final do projeto (S7)
	CanStatus bool
	Waiting   []project.Dependency // o que ainda trava a atividade (2.2)
	HasDeps   bool
	Next      []string           // status para onde pode ir
	Evidence  []project.Evidence // evidências das conclusões (6.3)
	// Devolvidos depois de um erro.
	Failed    bool
	Status    string // status escolhido
	Note      string
	DepReason string
}

type stageView struct {
	project.Stage
	Items       []activityView
	First, Last bool
}

type planView struct {
	Show    bool // já aprovado, com etapas ou com quem pode montar
	CanEdit bool
	CanDeps bool
	Stages  []stageView
	Total   int
	Done    int
	Open    int
	Name    string // nome digitado na nova etapa, devolvido no erro
}

// planError guarda o que foi digitado numa ação da seção, para devolver no erro.
type planError struct {
	Activity     int64
	Status, Note string
	DepReason    string
	StageName    string
}

func (s *Server) buildPlan(r *http.Request, p project.Project, e planError) (planView, error) {
	v := planView{Name: e.StageName}
	plan, err := s.d.Projects.Plan(r.Context(), p.ID)
	if err != nil {
		return v, err
	}
	rights, err := s.d.Projects.PlanRights(r.Context(), projectActor(r), p)
	if err != nil {
		return v, err
	}
	v.CanEdit, v.CanDeps = rights.Edit, rights.Deps
	if v.Show = p.Baseline != nil || rights.Edit || len(plan) > 0; !v.Show {
		return v, nil
	}
	evs, err := s.d.Projects.Evidences(r.Context(), p.ID)
	if err != nil {
		return v, err
	}
	deps, err := s.d.Projects.Dependencies(r.Context(), projectActor(r), p.ID)
	if err != nil {
		return v, err
	}
	v.Total, v.Done = plan.Count()
	v.Open = v.Total - v.Done
	today := project.Today(s.d.Now())
	running := project.IsActive(p.Status)
	for i, st := range plan {
		sv := stageView{Stage: st, First: i == 0, Last: i == len(plan)-1}
		for _, a := range st.Activities {
			av := activityView{Activity: a, Late: running && a.Late(today), AfterDue: a.Due.After(p.Due),
				CanStatus: rights.CanStatus(a), Next: otherStatuses(a.Status), Evidence: evs[a.ID]}
			av.HasDeps = len(deps[a.ID]) > 0
			for _, d := range deps[a.ID] {
				if d.State != project.DepReady && a.Status != project.ActivityDone {
					av.Waiting = append(av.Waiting, d)
				}
			}
			if a.ID == e.Activity {
				av.Failed, av.Status, av.Note, av.DepReason = true, e.Status, e.Note, e.DepReason
			}
			sv.Items = append(sv.Items, av)
		}
		v.Stages = append(v.Stages, sv)
	}
	return v, nil
}

func otherStatuses(current string) []string {
	var out []string
	for _, st := range project.ActivityStatuses {
		if st != current {
			out = append(out, st)
		}
	}
	return out
}

// --- apoio -------------------------------------------------------------------------

func itemID(r *http.Request) (int64, bool) { return parseID(r.PathValue("item")) }

// formVersion lê a versão vista na tela. Valor inválido vira 0, que nunca confere (a gravação recusa).
func formVersion(r *http.Request) int {
	n, err := strconv.Atoi(r.PostFormValue("version"))
	if err != nil || n < 1 {
		return 0
	}
	return n
}

// planNotice traduz o erro da gravação de etapa ou atividade.
func planNotice(err error) (notice, int, bool) {
	for target, key := range map[error]string{
		errReasonMissing:          "project.err.reason",
		errStageName:              "stage.err.name",
		project.ErrStageNotEmpty:  "stage.err.not_empty",
		project.ErrStageExists:    "stage.err.exists",
		project.ErrLimit:          "activity.err.limit",
		project.ErrHasStages:      "template.err.has_stages",
		errReference:              "reference.err.text",
		project.ErrEvidence:       "evidence.err.missing",
		project.ErrEvidenceFile:   "evidence.err.file",
		project.ErrInfected:       "evidence.err.infected",
		project.ErrFilePassword:   "evidence.err.password",
		project.ErrFileLimits:     "evidence.err.limits",
		project.ErrFileUnreadable: "evidence.err.unreadable",
		project.ErrDepsPending:    "deps.err.pending",
	} {
		if errors.Is(err, target) {
			return notice{"error", key}, http.StatusBadRequest, true
		}
	}
	if errors.Is(err, project.ErrScanUnavailable) {
		return notice{"error", "evidence.err.unavailable"}, http.StatusServiceUnavailable, true
	}
	_, n, status, ok := ruleError(err)
	return n, status, ok
}

var errStageName = errors.New("nome da etapa inválido")

// planAction roda uma ação da seção e volta à ficha com aviso, ou mostra a ficha com o erro.
func (s *Server) planAction(w http.ResponseWriter, r *http.Request, okKey string, e planError, run func(a project.Actor, projectID int64) error) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return
	}
	err := run(projectActor(r), p.ID)
	if s.planDone(w, r, p.ID, okKey, err) {
		return
	}
	n, status, known := planNotice(err)
	if !known {
		s.internal(w, r, err)
		return
	}
	s.renderProjectView(w, r, status, p, projectViewData{Notice: &n, planErr: e, Editing: editActions[okKey]})
}

// planDone trata o que não volta para o formulário: sucesso, nada a mudar e item que não existe.
func (s *Server) planDone(w http.ResponseWriter, r *http.Request, projectID int64, okKey string, err error) bool {
	switch {
	case err == nil:
		http.Redirect(w, r, projectPath(projectID)+"?m="+okKey+"#etapas", http.StatusSeeOther)
	case errors.Is(err, project.ErrNoChange):
		http.Redirect(w, r, projectPath(projectID)+"?m=nochange#etapas", http.StatusSeeOther)
	case errors.Is(err, project.ErrNotFound):
		s.notFound(w, r)
	default:
		return false
	}
	return true
}

// editablePlan carrega o projeto e o plano para as telas de edição; 403 para quem não monta o plano.
func (s *Server) editablePlan(w http.ResponseWriter, r *http.Request) (project.Project, project.Plan, bool) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return p, nil, false
	}
	rights, err := s.d.Projects.PlanRights(r.Context(), projectActor(r), p)
	if err != nil {
		s.internal(w, r, err)
		return p, nil, false
	}
	if !rights.Edit {
		s.recordDenied(r, "plan")
		s.renderError(w, r, http.StatusForbidden, "forbidden")
		return p, nil, false
	}
	plan, err := s.d.Projects.Plan(r.Context(), p.ID)
	if err != nil {
		s.internal(w, r, err)
		return p, nil, false
	}
	return p, plan, true
}

// --- etapas ------------------------------------------------------------------------

type stageFormData struct {
	Notice  *notice
	Project project.Project
	Stage   project.Stage
	Name    string
	Reason  string
}

func (s *Server) stageCreate(w http.ResponseWriter, r *http.Request) {
	name := r.PostFormValue("name")
	s.planAction(w, r, "stage_saved", planError{StageName: name}, func(a project.Actor, id int64) error {
		err := s.d.Projects.CreateStage(r.Context(), a, id, name)
		if errors.Is(err, project.ErrInvalid) {
			return errStageName
		}
		return err
	})
}

func (s *Server) stageMove(w http.ResponseWriter, r *http.Request) {
	item, ok := itemID(r)
	dir := r.PostFormValue("dir")
	if !ok || (dir != "up" && dir != "down") {
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	s.planAction(w, r, "stage_moved", planError{}, func(a project.Actor, id int64) error {
		return s.d.Projects.MoveStage(r.Context(), a, id, item, formVersion(r), dir == "up")
	})
}

// loadStage carrega a etapa da URL para edição.
func (s *Server) loadStage(w http.ResponseWriter, r *http.Request) (stageFormData, bool) {
	p, plan, ok := s.editablePlan(w, r)
	if !ok {
		return stageFormData{}, false
	}
	item, _ := itemID(r)
	st, found := plan.Stage(item)
	if !found {
		s.notFound(w, r)
		return stageFormData{}, false
	}
	return stageFormData{Project: p, Stage: st, Name: st.Name}, true
}

func (s *Server) stageEditForm(w http.ResponseWriter, r *http.Request) {
	if d, ok := s.loadStage(w, r); ok {
		s.render(w, r, http.StatusOK, "stage_form", "stage.edit", d)
	}
}

func (s *Server) stageRename(w http.ResponseWriter, r *http.Request) {
	name := r.PostFormValue("name")
	s.stageAction(w, r, "stage_saved", func(d *stageFormData, a project.Actor) error {
		d.Name = name
		err := s.d.Projects.RenameStage(r.Context(), a, d.Project.ID, d.Stage.ID, formVersion(r), name)
		if errors.Is(err, project.ErrInvalid) {
			return errStageName
		}
		return err
	})
}

func (s *Server) stageRemove(w http.ResponseWriter, r *http.Request) {
	reason := project.CleanReason(r.PostFormValue("reason"))
	s.stageAction(w, r, "stage_removed", func(d *stageFormData, a project.Actor) error {
		d.Reason = reason
		if !project.ValidReason(reason) {
			return errReasonMissing
		}
		return s.d.Projects.RemoveStage(r.Context(), a, d.Project.ID, d.Stage.ID, formVersion(r), reason)
	})
}

// stageAction roda a gravação da tela da etapa e, no erro, mostra a mesma tela com o que foi digitado.
func (s *Server) stageAction(w http.ResponseWriter, r *http.Request, okKey string, run func(*stageFormData, project.Actor) error) {
	d, ok := s.loadStage(w, r)
	if !ok {
		return
	}
	err := run(&d, projectActor(r))
	if s.planDone(w, r, d.Project.ID, okKey, err) {
		return
	}
	n, status, known := planNotice(err)
	if !known {
		s.internal(w, r, err)
		return
	}
	d.Notice = &n
	s.render(w, r, status, "stage_form", "stage.edit", d)
}

// --- atividades --------------------------------------------------------------------

type activityFormData struct {
	Notice   *notice
	New      bool
	Project  project.Project
	Activity project.Activity
	In       project.ActivityInput
	Stages   project.Plan
	People   []project.Person
	Errors   project.FieldErrors
	MinDue   string
	MaxDue   string
	Reason   string // motivo da remoção
}

func activityInput(r *http.Request) project.ActivityInput {
	in := project.ActivityInput{Title: r.PostFormValue("title"), Due: r.PostFormValue("due"), Weight: r.PostFormValue("weight"), Reference: r.PostFormValue("reference")}
	in.StageID, _ = parseID(r.PostFormValue("stage_id"))
	in.AssigneeID, _ = parseID(r.PostFormValue("assignee_id"))
	return in.Clean()
}

func (s *Server) renderActivityForm(w http.ResponseWriter, r *http.Request, status int, d activityFormData) {
	people, err := s.d.Projects.Assignees(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	d.People = withCurrent(people, d.Activity)
	today := project.Today(s.d.Now())
	d.MinDue, d.MaxDue = today.Format("2006-01-02"), today.AddDate(5, 0, 0).Format("2006-01-02")
	title := "activity.edit"
	if d.New {
		title = "activity.new"
	}
	s.render(w, r, status, "activity_form", title, d)
}

// withCurrent mantém na lista o responsável atual, mesmo que ele tenha perdido o papel.
func withCurrent(people []project.Person, a project.Activity) []project.Person {
	if a.AssigneeID == 0 {
		return people
	}
	for _, p := range people {
		if p.ID == a.AssigneeID {
			return people
		}
	}
	return append(people[:len(people):len(people)], project.Person{ID: a.AssigneeID, Name: a.AssigneeName})
}

func (s *Server) activityNewForm(w http.ResponseWriter, r *http.Request) {
	p, plan, ok := s.editablePlan(w, r)
	if !ok {
		return
	}
	d := activityFormData{New: true, Project: p, Stages: plan, In: project.ActivityInput{Weight: "1"}}
	d.In.StageID, _ = parseID(r.URL.Query().Get("etapa"))
	s.renderActivityForm(w, r, http.StatusOK, d)
}

func (s *Server) activityCreate(w http.ResponseWriter, r *http.Request) {
	p, plan, ok := s.editablePlan(w, r)
	if !ok {
		return
	}
	d := activityFormData{New: true, Project: p, Stages: plan, In: activityInput(r)}
	s.saveActivity(w, r, d, "", func(a project.Actor) error {
		return s.d.Projects.CreateActivity(r.Context(), a, p.ID, d.In)
	})
}

// loadActivity carrega a atividade da URL para edição.
func (s *Server) loadActivity(w http.ResponseWriter, r *http.Request) (activityFormData, bool) {
	p, plan, ok := s.editablePlan(w, r)
	if !ok {
		return activityFormData{}, false
	}
	item, _ := itemID(r)
	a, found := plan.Activity(item)
	if !found {
		s.notFound(w, r)
		return activityFormData{}, false
	}
	in := project.ActivityInput{StageID: a.StageID, Title: a.Title, AssigneeID: a.AssigneeID,
		Due: a.Due.Format("2006-01-02"), Weight: strconv.Itoa(a.Weight), Reference: a.Reference}
	return activityFormData{Project: p, Activity: a, Stages: plan, In: in}, true
}

func (s *Server) activityEditForm(w http.ResponseWriter, r *http.Request) {
	if d, ok := s.loadActivity(w, r); ok {
		s.renderActivityForm(w, r, http.StatusOK, d)
	}
}

func (s *Server) activityUpdate(w http.ResponseWriter, r *http.Request) {
	d, ok := s.loadActivity(w, r)
	if !ok {
		return
	}
	d.In = activityInput(r)
	s.saveActivity(w, r, d, d.Activity.Due.Format("2006-01-02"), func(a project.Actor) error {
		return s.d.Projects.UpdateActivity(r.Context(), a, d.Project.ID, d.Activity.ID, formVersion(r), d.In)
	})
}

// saveActivity valida e grava o formulário; no erro, devolve a tela com o que foi digitado.
func (s *Server) saveActivity(w http.ResponseWriter, r *http.Request, d activityFormData, keepDue string, run func(project.Actor) error) {
	if d.Errors = project.ValidateActivity(d.In, keepDue, s.d.Now()); len(d.Errors) > 0 {
		s.renderActivityForm(w, r, http.StatusBadRequest, d)
		return
	}
	s.finishActivity(w, r, d, "activity_saved", run(projectActor(r)))
}

func (s *Server) activityRemove(w http.ResponseWriter, r *http.Request) {
	d, ok := s.loadActivity(w, r)
	if !ok {
		return
	}
	d.Reason = project.CleanReason(r.PostFormValue("reason"))
	if !project.ValidReason(d.Reason) {
		s.finishActivity(w, r, d, "", errReasonMissing)
		return
	}
	s.finishActivity(w, r, d, "activity_removed",
		s.d.Projects.RemoveActivity(r.Context(), projectActor(r), d.Project.ID, d.Activity.ID, formVersion(r), d.Reason))
}

func (s *Server) finishActivity(w http.ResponseWriter, r *http.Request, d activityFormData, okKey string, err error) {
	if s.planDone(w, r, d.Project.ID, okKey, err) {
		return
	}
	n, status, known := planNotice(err)
	if !known {
		s.internal(w, r, err)
		return
	}
	d.Notice = &n
	if errors.Is(err, project.ErrAssigneeRole) {
		d.Errors = project.FieldErrors{"assignee_id": n.Key}
	}
	s.renderActivityForm(w, r, status, d)
}

func (s *Server) activityStatus(w http.ResponseWriter, r *http.Request) {
	item, ok := itemID(r)
	status, note := r.PostFormValue("status"), project.CleanReason(r.PostFormValue("note"))
	depReason := project.CleanReason(r.PostFormValue("dep_reason"))
	if !ok || !validActivityStatus(status) {
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	file, err := formFile(r, "file")
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.planAction(w, r, "activity_status", planError{Activity: item, Status: status, Note: note, DepReason: depReason}, func(a project.Actor, id int64) error {
		if !project.ActivityReasonOK(status, note) {
			return errReasonMissing
		}
		return s.d.Projects.SetActivityStatus(r.Context(), a, id, item, formVersion(r),
			project.StatusChange{Status: status, Reason: note, DepReason: depReason, File: file})
	})
}

func validActivityStatus(v string) bool {
	for _, st := range project.ActivityStatuses {
		if st == v {
			return true
		}
	}
	return false
}
