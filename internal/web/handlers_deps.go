package web

import (
	"context"
	"errors"
	"net/http"

	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

// Dependências e "O que está travando" (funcionalidade 2.2, plano F2.2).

// Dependencies são as dependências entre atividades.
type Dependencies interface {
	Dependencies(ctx context.Context, viewer project.Actor, projectID int64) (map[int64][]project.Dependency, error)
	FullDependencies(ctx context.Context, viewer project.Actor, projectID int64) (map[int64][]project.Dependency, error)
	Blocked(ctx context.Context, viewer project.Actor) ([]project.BlockedItem, error)
	AddDependency(ctx context.Context, a project.Actor, projectID, activityID int64, in project.DepInput) error
	RemoveDependency(ctx context.Context, a project.Actor, projectID, activityID, id int64, version int) error
	ResolveDependency(ctx context.Context, a project.Actor, projectID, activityID, id int64, version int) error
}

type depsData struct {
	Notice     *notice
	Project    project.Project
	Activity   project.Activity
	Deps       []project.Dependency
	CanEdit    bool
	CanResolve bool
	In         project.DepInput
	Activities []project.MyActivity // candidatas: abertas, menos a própria
	Projects   []project.Project
}

func (s *Server) depsRoutes(h func(string, rbac.Permission, http.HandlerFunc)) {
	// Quem pode é conferido no store, na transação (checkPlan e checkResolve).
	const base = "/projetos/{id}/atividades/{item}/dependencias"
	h("GET "+base, rbac.ProjectView, s.depsView)
	h("POST "+base, rbac.ProjectView, s.depAdd)
	h("POST "+base+"/{dep}/remover", rbac.ProjectView, s.depRemove)
	h("POST "+base+"/{dep}/resolver", rbac.ProjectView, s.depResolve)
	h("GET /travando", rbac.ProjectView, s.blockedList)
}

// loadDeps carrega a atividade da URL, as dependências dela e o que o usuário pode fazer.
func (s *Server) loadDeps(w http.ResponseWriter, r *http.Request) (depsData, bool) {
	var d depsData
	p, ok := s.loadProject(w, r)
	if !ok {
		return d, false
	}
	plan, err := s.d.Projects.Plan(r.Context(), p.ID)
	if err != nil {
		s.internal(w, r, err)
		return d, false
	}
	item, _ := itemID(r)
	a, found := plan.Activity(item)
	if !found {
		s.notFound(w, r)
		return d, false
	}
	rights, err := s.d.Projects.PlanRights(r.Context(), projectActor(r), p)
	if err != nil {
		s.internal(w, r, err)
		return d, false
	}
	return depsData{Project: p, Activity: a, CanEdit: rights.Deps, CanResolve: rights.CanResolve(a)}, true
}

func (s *Server) renderDeps(w http.ResponseWriter, r *http.Request, status int, d depsData) {
	all, err := s.d.Projects.Dependencies(r.Context(), projectActor(r), d.Project.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	d.Deps = all[d.Activity.ID]
	if d.CanEdit {
		if err := s.depChoices(r, &d); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	s.render(w, r, status, "dependencies", "deps.title", d)
}

// depChoices preenche as listas do formulário. Os ciclos são recusados só na gravação.
func (s *Server) depChoices(r *http.Request, d *depsData) error {
	acts, err := s.d.Projects.ActivityReport(r.Context(), projectActor(r))
	if err != nil {
		return err
	}
	for _, a := range acts {
		if a.ID != d.Activity.ID && a.Status != project.ActivityDone {
			d.Activities = append(d.Activities, a)
		}
	}
	projects, err := s.d.Projects.List(r.Context(), project.ListFilter{Viewer: projectActor(r)})
	if err != nil {
		return err
	}
	for _, p := range projects {
		if project.IsActive(p.Status) && p.ID != d.Project.ID {
			d.Projects = append(d.Projects, p)
		}
	}
	return nil
}

func (s *Server) depsView(w http.ResponseWriter, r *http.Request) {
	if d, ok := s.loadDeps(w, r); ok {
		d.Notice = projectNotice(r)
		s.renderDeps(w, r, http.StatusOK, d)
	}
}

// depAction roda a gravação e volta à tela da atividade, com aviso.
func (s *Server) depAction(w http.ResponseWriter, r *http.Request, okKey string, in project.DepInput, run func(project.Actor, depsData) error) {
	d, ok := s.loadDeps(w, r)
	if !ok {
		return
	}
	d.In = in
	err := run(projectActor(r), d)
	path := projectPath(d.Project.ID) + "/atividades/" + r.PathValue("item") + "/dependencias"
	switch {
	case err == nil:
		http.Redirect(w, r, path+"?m="+okKey, http.StatusSeeOther)
		return
	case errors.Is(err, project.ErrNoChange):
		http.Redirect(w, r, path+"?m=nochange", http.StatusSeeOther)
		return
	case errors.Is(err, project.ErrNotFound):
		s.notFound(w, r)
		return
	}
	n, status, known := depNotice(err)
	if !known {
		s.internal(w, r, err)
		return
	}
	d.Notice = &n
	s.renderDeps(w, r, status, d)
}

func depNotice(err error) (notice, int, bool) {
	for target, key := range map[error]string{project.ErrCycle: "deps.err.cycle", project.ErrDepExists: "deps.err.exists",
		project.ErrDepLimit: "deps.err.limit", project.ErrInvalid: "deps.err.invalid"} {
		if errors.Is(err, target) {
			return notice{"error", key}, http.StatusBadRequest, true
		}
	}
	return planNotice(err)
}

func (s *Server) depAdd(w http.ResponseWriter, r *http.Request) {
	in := project.DepInput{Kind: r.PostFormValue("kind"), Party: r.PostFormValue("party"), Note: r.PostFormValue("note")}
	in.TargetID, _ = parseID(r.PostFormValue("target_" + in.Kind))
	s.depAction(w, r, "dep_added", in, func(a project.Actor, d depsData) error {
		return s.d.Projects.AddDependency(r.Context(), a, d.Project.ID, d.Activity.ID, in)
	})
}

func (s *Server) depRemove(w http.ResponseWriter, r *http.Request) {
	id, _ := parseID(r.PathValue("dep"))
	s.depAction(w, r, "dep_removed", project.DepInput{}, func(a project.Actor, d depsData) error {
		return s.d.Projects.RemoveDependency(r.Context(), a, d.Project.ID, d.Activity.ID, id, formVersion(r))
	})
}

func (s *Server) depResolve(w http.ResponseWriter, r *http.Request) {
	id, _ := parseID(r.PathValue("dep"))
	s.depAction(w, r, "dep_resolved", project.DepInput{}, func(a project.Actor, d depsData) error {
		return s.d.Projects.ResolveDependency(r.Context(), a, d.Project.ID, d.Activity.ID, id, formVersion(r))
	})
}

func (s *Server) blockedList(w http.ResponseWriter, r *http.Request) {
	items, err := s.d.Projects.Blocked(r.Context(), projectActor(r))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "blocked", "deps.blocked_title", items)
}
