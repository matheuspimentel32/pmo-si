package web

import (
	"context"
	"errors"
	"net/http"

	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

// Comentários na ficha do projeto (7.2, plano F7.2).

// maxComments é quantos comentários a ficha mostra (S7). A exportação leva todos.
const maxComments = 200

// Comments é o que as telas precisam dos comentários.
type Comments interface {
	Comments(ctx context.Context, projectID int64, limit int) ([]project.Comment, error)
	CanComment(ctx context.Context, a project.Actor, p project.Project) (bool, error)
	AddComment(ctx context.Context, a project.Actor, projectID int64, body string) error
	RemoveComment(ctx context.Context, a project.Actor, projectID, id int64) error
}

type commentRow struct {
	project.Comment
	CanRemove bool
}

type commentsView struct {
	Comments     []commentRow
	CommentsFull bool // há mais antigos que não aparecem
	CanComment   bool
	CommentText  string // o que foi digitado, devolvido no erro
}

func (s *Server) commentRoutes(h func(string, rbac.Permission, http.HandlerFunc)) {
	// Quem pode é conferido no store, na transação.
	h("POST /projetos/{id}/comentarios", rbac.ProjectView, s.commentAdd)
	h("POST /projetos/{id}/comentarios/{item}/remover", rbac.ProjectView, s.commentRemove)
}

func (s *Server) loadComments(r *http.Request, p project.Project, v *commentsView) error {
	a := projectActor(r)
	list, err := s.d.Projects.Comments(r.Context(), p.ID, maxComments)
	if err != nil {
		return err
	}
	for _, c := range list {
		v.Comments = append(v.Comments, commentRow{c, c.CanRemove(a)})
	}
	v.CommentsFull = len(list) == maxComments
	v.CanComment, err = s.d.Projects.CanComment(r.Context(), a, p)
	return err
}

func (s *Server) commentAdd(w http.ResponseWriter, r *http.Request) {
	s.commentAction(w, r, "comment_added", func(a project.Actor, id int64) error {
		return s.d.Projects.AddComment(r.Context(), a, id, r.PostFormValue("body"))
	})
}

func (s *Server) commentRemove(w http.ResponseWriter, r *http.Request) {
	item, ok := itemID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	s.commentAction(w, r, "comment_removed", func(a project.Actor, id int64) error {
		return s.d.Projects.RemoveComment(r.Context(), a, id, item)
	})
}

func (s *Server) commentAction(w http.ResponseWriter, r *http.Request, okKey string, run func(project.Actor, int64) error) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return
	}
	err := run(projectActor(r), p.ID)
	var n notice
	status := http.StatusBadRequest
	switch {
	case err == nil, errors.Is(err, project.ErrNoChange): // já removido: o resultado é o mesmo
		http.Redirect(w, r, projectPath(p.ID)+"?m="+okKey+"#comentarios", http.StatusSeeOther)
		return
	case errors.Is(err, project.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.Is(err, project.ErrComment):
		n = notice{"error", "comments.err.text"}
	case errors.Is(err, project.ErrNotCommenter):
		n, status = notice{"error", "comments.err.role"}, http.StatusForbidden
	case errors.Is(err, project.ErrNotAuthor):
		n, status = notice{"error", "comments.err.author"}, http.StatusForbidden
	case errors.Is(err, project.ErrStatus):
		n, status = notice{"error", "comments.err.archived"}, http.StatusConflict
	default:
		s.internal(w, r, err)
		return
	}
	s.renderProjectView(w, r, status, p, projectViewData{Notice: &n, commentsView: commentsView{CommentText: r.PostFormValue("body")}})
}
