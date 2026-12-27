package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

// Acesso ao projeto (8.3, plano F8): aberto ou restrito, com pessoas e grupos que acompanham.

// ProjectAccess é o que as telas precisam do acesso por projeto.
type ProjectAccess interface {
	CanSee(ctx context.Context, a project.Actor, projectID int64) (bool, error)
	Access(ctx context.Context, projectID int64) ([]project.AccessEntry, error)
	AccessChoices(ctx context.Context) (users, groups []project.Person, err error)
	SetRestricted(ctx context.Context, a project.Actor, projectID int64, restricted bool) error
	SetAccess(ctx context.Context, a project.Actor, projectID, userID, groupID int64, level string) error
	RemoveAccess(ctx context.Context, a project.Actor, projectID, id int64) error
}

type accessData struct {
	Notice  *notice
	Project project.Project
	Entries []project.AccessEntry
	Users   []project.Person // ainda fora da lista
	Groups  []project.Person
	Levels  []string
}

var accessLevels = []string{project.LevelView, project.LevelComment}

func (s *Server) accessRoutes(h func(string, rbac.Permission, http.HandlerFunc)) {
	// Quem pode mudar é conferido no store, na transação (checkAccess).
	h("GET /projetos/{id}/acesso", rbac.ProjectView, s.accessForm)
	h("POST /projetos/{id}/acesso", rbac.ProjectView, s.accessSave)
}

// missing tira da escolha quem já está na lista ou já participa do projeto.
func missing(all []project.Person, skip map[int64]bool) []project.Person {
	var out []project.Person
	for _, p := range all {
		if !skip[p.ID] {
			out = append(out, p)
		}
	}
	return out
}

// renderAccess mostra a tela a quem pode mudar o acesso; os demais voltam à ficha, que mostra a lista.
func (s *Server) renderAccess(w http.ResponseWriter, r *http.Request, status int, p project.Project, n *notice) {
	ops, err := s.d.Projects.Allowed(r.Context(), projectActor(r), p)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if !ops[project.AllowAccess] && n == nil {
		http.Redirect(w, r, projectPath(p.ID)+"#acesso", http.StatusSeeOther)
		return
	}
	d := accessData{Notice: n, Project: p, Levels: accessLevels}
	if d.Entries, err = s.d.Projects.Access(r.Context(), p.ID); err != nil {
		s.internal(w, r, err)
		return
	}
	users, groups, err := s.d.Projects.AccessChoices(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	inUsers := map[int64]bool{p.RequesterID: true, p.OwnerID: true, p.ApproverID: true}
	inGroups := map[int64]bool{}
	for _, e := range d.Entries {
		if e.IsGroup() {
			inGroups[e.GroupID] = true
		} else {
			inUsers[e.UserID] = true
		}
	}
	d.Users, d.Groups = missing(users, inUsers), missing(groups, inGroups)
	s.render(w, r, status, "project_access", "access.title", d)
}

func (s *Server) accessForm(w http.ResponseWriter, r *http.Request) {
	if p, ok := s.loadProject(w, r); ok {
		s.renderAccess(w, r, http.StatusOK, p, projectNotice(r))
	}
}

// accessTarget lê "u12" (pessoa) ou "g3" (grupo).
func accessTarget(v string) (userID, groupID int64) {
	if id, ok := strings.CutPrefix(v, "g"); ok {
		groupID, _ = parseID(id)
	} else if id, ok := strings.CutPrefix(v, "u"); ok {
		userID, _ = parseID(id)
	}
	return userID, groupID
}

// changeAccess roda a ação escolhida. Ação ou valor desconhecido é entrada inválida.
func (s *Server) changeAccess(r *http.Request, a project.Actor, id int64) error {
	switch r.PostFormValue("op") {
	case "visibility":
		v := r.PostFormValue("visibility")
		if v != "open" && v != "restricted" {
			return project.ErrInvalid
		}
		return s.d.Projects.SetRestricted(r.Context(), a, id, v == "restricted")
	case "set":
		userID, groupID := accessTarget(r.PostFormValue("target"))
		return s.d.Projects.SetAccess(r.Context(), a, id, userID, groupID, r.PostFormValue("level"))
	case "remove":
		item, _ := parseID(r.PostFormValue("entry"))
		return s.d.Projects.RemoveAccess(r.Context(), a, id, item)
	}
	return project.ErrInvalid
}

func (s *Server) accessSave(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return
	}
	err := s.changeAccess(r, projectActor(r), p.ID)
	n, status := notice{"error", "access.err.invalid"}, http.StatusBadRequest
	switch {
	case err == nil:
		http.Redirect(w, r, projectPath(p.ID)+"/acesso?m=access", http.StatusSeeOther)
		return
	case errors.Is(err, project.ErrNoChange):
		http.Redirect(w, r, projectPath(p.ID)+"/acesso?m=nochange", http.StatusSeeOther)
		return
	case errors.Is(err, project.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.Is(err, project.ErrNotAccessManager):
		s.renderProjectView(w, r, http.StatusForbidden, p, projectViewData{Notice: &notice{"error", "access.err.not_manager"}})
		return
	case errors.Is(err, project.ErrAccessLimit):
		n = notice{"error", "access.err.limit"}
	case !errors.Is(err, project.ErrInvalid):
		s.internal(w, r, err)
		return
	}
	s.renderAccess(w, r, status, p, &n)
}
