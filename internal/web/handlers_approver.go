package web

import (
	"errors"
	"net/http"

	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

// Troca do aprovador (10.3, plano F10). Muda quem decide: pede a senha de novo, como os substitutos.

type approverData struct {
	Notice    *notice
	Project   project.Project
	Approvers []project.Person // sem o atual, quem cadastrou e o responsável
	Reason    string
}

func (s *Server) approverRoutes(h func(string, rbac.Permission, http.HandlerFunc)) {
	// Quem pode trocar é conferido no store, na transação.
	h("GET /projetos/{id}/aprovador", rbac.ProjectView, s.approverForm)
	h("POST /projetos/{id}/aprovador", rbac.ProjectView, s.approverSave)
}

// approverForm: projeto que a pessoa não pode abrir responde 404 antes de qualquer pedido de senha, e
// quem não pode trocar volta à ficha sem precisar confirmá-la.
func (s *Server) approverForm(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return
	}
	ops, err := s.d.Projects.Allowed(r.Context(), projectActor(r), p)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if !ops[string(project.OpChangeApprover)] {
		http.Redirect(w, r, projectPath(p.ID), http.StatusSeeOther)
		return
	}
	s.RequireReauth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.renderApprover(w, r, http.StatusOK, approverData{Project: p})
	})).ServeHTTP(w, r)
}

func (s *Server) renderApprover(w http.ResponseWriter, r *http.Request, status int, d approverData) {
	all, err := s.d.Projects.Approvers(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	p := d.Project
	d.Approvers = missing(all, map[int64]bool{p.RequesterID: true, p.OwnerID: true, p.ApproverID: true})
	s.render(w, r, status, "project_approver", "approver.change", d)
}

func (s *Server) approverSave(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return
	}
	s.reauthPost(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.changeApprover(w, r, p) })).ServeHTTP(w, r)
}

func (s *Server) changeApprover(w http.ResponseWriter, r *http.Request, p project.Project) {
	seenApprover, _ := parseID(r.PostFormValue("seen_approver"))
	newApprover, _ := parseID(r.PostFormValue("approver_id"))
	reason := project.CleanReason(r.PostFormValue("reason"))
	err := errReasonMissing
	if project.ValidReason(reason) {
		err = s.d.Projects.ChangeApprover(r.Context(), projectActor(r), p.ID, r.PostFormValue("seen"), seenApprover, newApprover, reason)
	}
	if err == nil {
		s.alertApprovers(r)
		s.approverChanged(w, r, p.ID)
		return
	}
	if errors.Is(err, project.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	n, status, known := approverError(err)
	if !known {
		s.internal(w, r, err)
		return
	}
	s.renderApprover(w, r, status, approverData{Notice: &n, Project: p, Reason: reason})
}

// approverChanged volta à ficha. Em projeto restrito, quem deixou de ser aprovador não a abre mais.
func (s *Server) approverChanged(w http.ResponseWriter, r *http.Request, id int64) {
	see, err := s.d.Projects.CanSee(r.Context(), projectActor(r), id)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	to := projectPath(id)
	if !see {
		to = "/aprovacoes"
	}
	http.Redirect(w, r, to+"?m=approver", http.StatusSeeOther)
}

// approverError traduz a recusa para esta tela.
func approverError(err error) (notice, int, bool) {
	switch {
	case errors.Is(err, errReasonMissing):
		return notice{"error", "project.err.reason"}, http.StatusBadRequest, true
	case errors.Is(err, project.ErrInvalid):
		return notice{"error", "approver.err.choose"}, http.StatusBadRequest, true
	case errors.Is(err, project.ErrNoChange):
		return notice{"error", "approver.err.same"}, http.StatusBadRequest, true
	case errors.Is(err, project.ErrApproverChanged):
		return notice{"error", "approver.err.changed"}, http.StatusConflict, true
	case errors.Is(err, project.ErrNotApprover):
		return notice{"error", "approver.err.not_allowed"}, http.StatusForbidden, true
	}
	_, n, status, known := ruleError(err)
	return n, status, known
}
