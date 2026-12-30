package web

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

// Meus itens e Início (funcionalidade 1.5, plano F1.5). Só leitura, sempre do usuário da sessão.

// Mine é o que as duas telas precisam ler.
type Mine interface {
	MyActivities(ctx context.Context, userID int64) ([]project.MyActivity, error)
	MyProjects(ctx context.Context, a project.Actor) ([]project.MyProject, error)
	RecentSnapshots(ctx context.Context, ids []int64) (map[int64][]project.Snapshot, error)
}

// homeRows é quantas linhas cada bloco do Início mostra.
const homeRows = 5

// homeProjects é quantos projetos o Início mostra (8.4). Os demais ficam em Projetos em andamento.
const homeProjects = 20

// homeProject é uma linha de Meus projetos. O gráfico aparece ao expandir.
type homeProject struct {
	project.MyProject
	Chart chartData
	Open  bool
}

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
	Projects  block[homeProject]
	Approvals block[homeApproval]
}

// homeApproval é um pedido aguardando a decisão da pessoa. Kind é o final da chave approvals.*.
type homeApproval struct {
	project.Project
	Kind, Anchor          string
	AsSubstitute, AsNamed bool
}

// homeApprovals junta os pedidos de início e os demais, na ordem da tela Aprovações.
func (s *Server) homeApprovals(r *http.Request) ([]homeApproval, error) {
	items, err := s.d.Projects.Pending(r.Context(), projectActor(r))
	if err != nil {
		return nil, err
	}
	asks, err := s.d.Projects.PendingRequests(r.Context(), projectActor(r))
	if err != nil {
		return nil, err
	}
	out := make([]homeApproval, 0, len(items)+len(asks))
	for _, p := range items {
		out = append(out, homeApproval{p.Project, "start", "p" + strconv.FormatInt(p.ID, 10), p.AsSubstitute, false})
	}
	for _, a := range asks {
		kind := "dues"
		if a.Kind == project.KindAcceptance {
			kind = "accepts"
		}
		out = append(out, homeApproval{a.Project, kind, "r" + strconv.FormatInt(a.ID, 10), a.AsSub, a.AsNamed})
	}
	return out, nil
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
		if d.Projects, err = s.homeProjects(r); err != nil {
			return d, err
		}
	}
	if p.Perms.Has(rbac.ProjectApprove) {
		items, err := s.homeApprovals(r)
		if err != nil {
			return d, err
		}
		d.Approvals = newBlock(items)
	}
	return d, nil
}

// homeProjects monta Meus projetos. ?projeto=5&grafico=burndown abre o projeto 5 com o outro gráfico.
func (s *Server) homeProjects(r *http.Request) (block[homeProject], error) {
	items, err := s.d.Projects.MyProjects(r.Context(), projectActor(r))
	if err != nil {
		return block[homeProject]{}, err
	}
	out := block[homeProject]{Total: len(items)}
	items = items[:min(len(items), homeProjects)]
	ids := make([]int64, len(items))
	for i, p := range items {
		ids[i] = p.ID
	}
	snaps, err := s.d.Projects.RecentSnapshots(r.Context(), ids)
	if err != nil {
		return out, err
	}
	open, _ := parseID(r.URL.Query().Get("projeto"))
	for _, p := range items {
		kind := burnup
		if p.ID == open && r.URL.Query().Get("grafico") == burndown {
			kind = burndown
		}
		out.Items = append(out.Items, homeProject{p, buildChart(snaps[p.ID], kind), p.ID == open})
	}
	return out, nil
}
