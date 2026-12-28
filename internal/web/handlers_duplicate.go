package web

import (
	"errors"
	"net/http"
	"time"

	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

// Duplicar projeto (10.5, plano F10).

type duplicateData struct {
	Notice    *notice
	Project   project.Project // a origem
	In        project.CopyInput
	Owners    []project.Person
	Approvers []project.Person
	Errors    project.FieldErrors
	MinDue    string
	MaxDue    string
}

func (s *Server) duplicateRoutes(h func(string, rbac.Permission, http.HandlerFunc)) {
	h("GET /projetos/{id}/duplicar", rbac.ProjectCreate, s.duplicateForm)
	h("POST /projetos/{id}/duplicar", rbac.ProjectCreate, s.duplicateSave)
}

// duplicateForm sugere os dados da origem. Prazo vencido fica em branco, e também o aprovador quando é
// a própria pessoa: na cópia ela é a solicitante e não pode aprovar (SD1).
func (s *Server) duplicateForm(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return
	}
	in := project.CopyInput{Title: project.CopyTitle(s.r.dicts.T(PickLang(r), "duplicate.prefix"), p.Title), OwnerID: p.OwnerID}
	if p.ApproverID != principal(r).UserID {
		in.ApproverID = p.ApproverID
	}
	if !p.Due.Before(project.Today(s.d.Now())) {
		in.Due = p.Due.Format(time.DateOnly)
	}
	s.renderDuplicate(w, r, http.StatusOK, duplicateData{Project: p, In: in})
}

func (s *Server) renderDuplicate(w http.ResponseWriter, r *http.Request, status int, d duplicateData) {
	var err error
	if d.Owners, err = s.d.Projects.Owners(r.Context()); err != nil {
		s.internal(w, r, err)
		return
	}
	approvers, err := s.d.Projects.Approvers(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	d.Approvers = missing(approvers, map[int64]bool{principal(r).UserID: true})
	today := project.Today(s.d.Now())
	d.MinDue, d.MaxDue = today.Format(time.DateOnly), today.AddDate(5, 0, 0).Format(time.DateOnly)
	s.render(w, r, status, "project_duplicate", "duplicate.title", d)
}

func (s *Server) duplicateSave(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return
	}
	in := projectInput(r)
	d := duplicateData{Project: p, In: project.CopyInput{Title: in.Title, OwnerID: in.OwnerID, ApproverID: in.ApproverID, Due: in.Due}}
	if d.Errors = d.In.Validate(s.d.Now()); len(d.Errors) > 0 {
		s.renderDuplicate(w, r, http.StatusBadRequest, d)
		return
	}
	copied, err := s.d.Projects.Duplicate(r.Context(), projectActor(r), p.ID, d.In)
	switch {
	case err == nil && copied.Moved > 0:
		http.Redirect(w, r, projectPath(copied.ID)+"?m=duplicated_moved", http.StatusSeeOther)
	case err == nil:
		http.Redirect(w, r, projectPath(copied.ID)+"?m=duplicated", http.StatusSeeOther)
	case errors.Is(err, project.ErrNotFound):
		s.notFound(w, r)
	default:
		s.duplicateError(w, r, d, err)
	}
}

func (s *Server) duplicateError(w http.ResponseWriter, r *http.Request, d duplicateData, err error) {
	field, n, status, known := ruleError(err)
	if !known {
		s.internal(w, r, err)
		return
	}
	if errors.Is(err, project.ErrAssigneeRole) { // o responsável escolhido receberia atividades e não pode
		field, n = "owner_id", notice{"error", "duplicate.err.owner"}
	}
	d.Notice = &n
	if field != "" {
		d.Errors = project.FieldErrors{field: n.Key}
	}
	s.renderDuplicate(w, r, status, d)
}
