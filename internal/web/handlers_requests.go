package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"pmo-si/internal/audit"
	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

// Pedidos sobre projeto aprovado (plano F14): quem conduz pede, outra pessoa decide.

// Requests é o que a web precisa dos pedidos.
type Requests interface {
	Requests(ctx context.Context, viewer project.Actor, projectID int64) ([]project.Request, error)
	PendingRequests(ctx context.Context, a project.Actor) ([]project.PendingRequest, error)
	NamedChoices(ctx context.Context, a project.Actor, projectID int64) ([]project.Person, error)
	RequestDue(ctx context.Context, a project.Actor, id int64, in project.DueInput) error
	RequestAcceptance(ctx context.Context, a project.Actor, id int64, seen, reason string, named int64) error
	DecideRequest(ctx context.Context, a project.Actor, projectID, requestID int64, kind string, approve bool, reason string) error
	WithdrawRequest(ctx context.Context, a project.Actor, projectID, requestID int64, kind string) error
}

func (s *Server) requestRoutes(h func(string, rbac.Permission, http.HandlerFunc)) {
	// Quem pode pedir, retirar e decidir é conferido no store, na transação.
	h("POST /projetos/{id}/pedidos/prazo", rbac.ProjectView, s.dueRequest)
	h("POST /projetos/{id}/pedidos/aceite", rbac.ProjectView, s.acceptanceRequest)
	h("POST /projetos/{id}/pedidos/{item}/retirar", rbac.ProjectView, s.requestWithdraw)
	h("POST /projetos/{id}/pedidos/{item}/decidir", rbac.ProjectApprove, s.requestDecide)
	h("POST /projetos/{id}/prazo", rbac.ProjectView, s.dueWithoutRequest)
}

// loadRequests põe na ficha os pedidos pendentes e quem pode ser indicado para decidir.
func (s *Server) loadRequests(r *http.Request, d *projectViewData) error {
	list, err := s.d.Projects.Requests(r.Context(), projectActor(r), d.Project.ID)
	if err != nil {
		return err
	}
	d.DueAsk = project.PendingOf(list, project.KindDue)
	d.CanDue = d.CanDue && d.DueAsk == nil
	d.AcceptAsk = project.PendingOf(list, project.KindAcceptance)
	if d.Editing && d.CanDue || !d.Editing && d.Ops[string(project.OpAcceptance)] {
		d.Named, err = s.d.Projects.NamedChoices(r.Context(), projectActor(r), d.Project.ID)
	}
	return err
}

// dueWithoutRequest recusa e registra a troca direta do prazo, que deixou de existir na F14.
func (s *Server) dueWithoutRequest(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return
	}
	s.recordProjectDenied(r, project.EvChangeDue, p.ID, "request_required")
	s.renderProjectView(w, r, http.StatusForbidden, p, projectViewData{Notice: &notice{"error", "request.err.required"}})
}

// recordProjectDenied grava a recusa de uma ação de projeto que nem chega ao store.
func (s *Server) recordProjectDenied(r *http.Request, ev string, id int64, reason string) {
	p := principal(r)
	if err := s.d.Audit.Record(r.Context(), audit.Event{ActorID: audit.ID(p.UserID), BreakGlass: p.BreakGlass, Type: ev,
		Result: audit.Denied, Detail: map[string]string{"reason": reason, "project_id": strconv.FormatInt(id, 10)}}); err != nil {
		s.d.Logger.Error("denied_event_failed", "error", err.Error())
	}
}

func (s *Server) dueRequest(w http.ResponseWriter, r *http.Request) {
	in := project.DueInput{SeenStatus: r.PostFormValue("seen"), SeenDue: r.PostFormValue("seen_due"),
		Due: strings.TrimSpace(r.PostFormValue("due")), Reason: project.CleanReason(r.PostFormValue("reason"))}
	named := r.PostFormValue("named_id")
	in.Named, _ = parseID(named)
	s.projectAction(w, r, "due_request", func(a project.Actor, id int64) error {
		switch {
		case !project.ValidDueChange(in.Due, s.d.Now()):
			return errDueInvalid
		case !project.ValidReason(in.Reason):
			return errReasonMissing
		case named != "" && in.Named == 0:
			return project.ErrInvalid
		}
		err := s.d.Projects.RequestDue(r.Context(), a, id, in)
		if err == nil {
			s.alertApprovers(r)
		}
		return err
	})
}

func (s *Server) acceptanceRequest(w http.ResponseWriter, r *http.Request) {
	reason, named := project.CleanReason(r.PostFormValue("reason")), r.PostFormValue("named_id")
	namedID, _ := parseID(named)
	s.projectAction(w, r, "acceptance_request", func(a project.Actor, id int64) error {
		if reason != "" && !project.ValidReason(reason) {
			return errReasonMissing
		}
		if named != "" && namedID == 0 {
			return project.ErrInvalid
		}
		err := s.d.Projects.RequestAcceptance(r.Context(), a, id, r.PostFormValue("seen"), reason, namedID)
		if err == nil {
			s.alertApprovers(r)
		}
		return err
	})
}

// completeWithoutAcceptance recusa e registra a conclusão direta, que deixou de existir na F14.
func (s *Server) completeWithoutAcceptance(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return
	}
	s.recordProjectDenied(r, project.EvComplete, p.ID, "acceptance_required")
	s.renderProjectView(w, r, http.StatusForbidden, p, projectViewData{Notice: &notice{"error", "request.err.acceptance_required"}})
}

func (s *Server) requestWithdraw(w http.ResponseWriter, r *http.Request) {
	item, ok := itemID(r)
	kind := r.PostFormValue("kind")
	s.projectAction(w, r, kind+"_withdraw", func(a project.Actor, id int64) error {
		if !ok || !project.ValidRequestKind(kind) {
			return project.ErrInvalid
		}
		return s.d.Projects.WithdrawRequest(r.Context(), a, id, item, kind)
	})
}

// requestDecide aprova ou recusa um pedido, na tela Aprovações ou na ficha.
func (s *Server) requestDecide(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadProject(w, r) // antes de tudo: fora do alcance, a resposta é sempre 404
	if !ok {
		return
	}
	item, ok := itemID(r)
	kind, dec := r.PostFormValue("kind"), r.PostFormValue("decision")
	if !ok || !project.ValidRequestKind(kind) || dec != "approve" && dec != "refuse" {
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	reason, onView := project.CleanReason(r.PostFormValue("reason")), r.PostFormValue("from") == "ficha"
	err := errReasonMissing
	if project.ValidReason(reason) {
		err = s.d.Projects.DecideRequest(r.Context(), projectActor(r), p.ID, item, kind, dec == "approve", reason)
	}
	if err == nil {
		to := "/aprovacoes"
		if onView {
			to = projectPath(p.ID)
		}
		http.Redirect(w, r, to+"?m="+kind+"_"+dec, http.StatusSeeOther)
		return
	}
	if errors.Is(err, project.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	n, status, known := requestError(err)
	if !known {
		s.internal(w, r, err)
		return
	}
	if onView {
		s.renderProjectView(w, r, status, p, projectViewData{Notice: &n, AskReason: reason})
		return
	}
	s.renderApprovals(w, r, status, approvalsData{Notice: &n, AskID: item, Reason: reason})
}

// requestError traduz a recusa de uma decisão de pedido.
func requestError(err error) (notice, int, bool) {
	switch {
	case errors.Is(err, errReasonMissing):
		return notice{"error", "project.err.reason"}, http.StatusBadRequest, true
	case errors.Is(err, project.ErrSoD):
		return notice{"error", "request.err.sod"}, http.StatusForbidden, true
	case errors.Is(err, project.ErrStatus):
		return notice{"error", "request.err.decided"}, http.StatusConflict, true
	}
	_, n, status, known := ruleError(err)
	return n, status, known
}
