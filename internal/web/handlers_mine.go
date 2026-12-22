package web

import (
	"context"
	"net/http"
	"time"

	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

// Meus itens e Início (funcionalidade 1.5, plano F1.5). Só leitura, sempre do usuário da sessão.

// Mine é o que as duas telas precisam ler.
type Mine interface {
	MyActivities(ctx context.Context, userID int64) ([]project.MyActivity, error)
	NeedsAttention(ctx context.Context, userID int64) ([]project.Attention, error)
}

// homeRows é quantas linhas cada bloco do Início mostra.
const homeRows = 5

// block é um bloco do Início: as primeiras linhas e o total.
type block[T any] struct {
	Items []T
	Total int
}

func newBlock[T any](items []T) block[T] {
	return block[T]{Items: items[:min(len(items), homeRows)], Total: len(items)}
}

type homeData struct {
	Today     time.Time
	Pending   block[project.MyActivity]
	Attention block[project.Attention]
	Approvals block[project.Pending]
}

// mineGroup é um grupo da tela Meus itens. Key é o final da chave do dicionário (mine.*).
type mineGroup struct {
	Key   string
	Items []project.MyActivity
}

type mineData struct {
	Today  time.Time
	Groups []mineGroup
}

// agenda lê as atividades do usuário da sessão. Sem project.view, nada é lido.
func (s *Server) agenda(r *http.Request) (project.Agenda, error) {
	p := principal(r)
	if s.d.Projects == nil || !p.Perms.Has(rbac.ProjectView) {
		return project.Agenda{}, nil
	}
	items, err := s.d.Projects.MyActivities(r.Context(), p.UserID)
	return project.GroupByDue(items, project.Today(s.d.Now())), err
}

func (s *Server) myItems(w http.ResponseWriter, r *http.Request) {
	a, err := s.agenda(r)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "my_items", "menu.my_items", mineData{Today: project.Today(s.d.Now()),
		Groups: []mineGroup{{"late", a.Late}, {"week", a.Week}, {"later", a.Later}}})
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	d, err := s.homeData(r)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "home", "home.title", d)
}

func (s *Server) homeData(r *http.Request) (homeData, error) {
	p := principal(r)
	d := homeData{Today: project.Today(s.d.Now())}
	a, err := s.agenda(r)
	if err != nil {
		return d, err
	}
	d.Pending = newBlock(a.Pending())
	if s.d.Projects == nil {
		return d, nil
	}
	if p.Perms.Has(rbac.ProjectView) {
		items, err := s.d.Projects.NeedsAttention(r.Context(), p.UserID)
		if err != nil {
			return d, err
		}
		d.Attention = newBlock(items)
	}
	if p.Perms.Has(rbac.ProjectApprove) {
		items, err := s.d.Projects.Pending(r.Context(), projectActor(r))
		if err != nil {
			return d, err
		}
		d.Approvals = newBlock(items)
	}
	return d, nil
}
