package web

import (
	"net/http"
	"time"

	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

// Painel da equipe e modo TV (funcionalidade 3.1, plano F3.1). Só leitura.

const (
	tvRefresh = 60 // segundos entre atualizações da TV
	tvRows    = 8  // linhas de cada lista na TV
	dueDays   = 30 // horizonte de "próximos prazos"
)

// tile é um total do painel. Kind é health (saúde) ou status; Key é o valor, usado no texto e no filtro.
type tile struct {
	Kind  string
	Key   string
	Count int
}

type dashboardData struct {
	TV        bool
	Tiles     []tile
	Attention []projectRow
	Soon      []projectRow
	MoreAtt   int // linhas que não couberam na TV
	MoreSoon  int
	Limit     bool
	UpdatedAt time.Time
}

// tileStatuses são os status com total próprio no painel.
var tileStatuses = []string{project.StatusPaused, project.StatusBlocked, project.StatusPending, project.StatusAcceptance}

// buildDashboard monta o painel com os projetos não arquivados.
func buildDashboard(items []project.Project, healths map[int64]project.Health, today time.Time) dashboardData {
	count := map[string]int{}
	byLevel := map[string][]projectRow{}
	var stopped []projectRow
	var d dashboardData
	limit := today.AddDate(0, 0, dueDays)
	for _, p := range items {
		row := projectRow{p, healths[p.ID]}
		count[p.Status]++
		switch p.Status {
		case project.StatusInProgress:
			byLevel[row.Health.Level] = append(byLevel[row.Health.Level], row)
			if !p.Due.Before(today) && !p.Due.After(limit) {
				d.Soon = append(d.Soon, row)
			}
		case project.StatusPaused, project.StatusBlocked:
			stopped = append(stopped, row)
		}
	}
	for _, level := range project.HealthLevels {
		d.Tiles = append(d.Tiles, tile{"health", level, len(byLevel[level])})
		if level != project.HealthGreen {
			d.Attention = append(d.Attention, byLevel[level]...)
		}
	}
	d.Attention = append(d.Attention, stopped...)
	for _, st := range tileStatuses {
		d.Tiles = append(d.Tiles, tile{"status", st, count[st]})
	}
	d.Limit = len(items) >= project.MaxList
	return d
}

// cut limita a lista e diz quantas linhas ficaram de fora.
func cut(rows []projectRow, n int) ([]projectRow, int) {
	if len(rows) <= n {
		return rows, 0
	}
	return rows[:n], len(rows) - n
}

// dashboardData monta o painel do que viewer pode abrir.
func (s *Server) dashboardData(r *http.Request, viewer project.Actor) (dashboardData, error) {
	items, err := s.d.Projects.List(r.Context(), project.ListFilter{Viewer: viewer})
	if err != nil {
		return dashboardData{}, err
	}
	healths, err := s.d.Projects.Healths(r.Context(), items)
	if err != nil {
		return dashboardData{}, err
	}
	now := s.d.Now()
	d := buildDashboard(items, healths, project.Today(now))
	d.UpdatedAt = now
	return d, nil
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	d, err := s.dashboardData(r, projectActor(r))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "dashboard", "menu.dashboard", d)
}

func (s *Server) dashboardTV(w http.ResponseWriter, r *http.Request) {
	d, err := s.dashboardData(r, project.Actor{}) // tela exposta na sala: só projetos abertos (S3 do plano F8)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	d.TV = true
	d.Attention, d.MoreAtt = cut(d.Attention, tvRows)
	d.Soon, d.MoreSoon = cut(d.Soon, tvRows)
	p := s.page(r, "menu.dashboard", d)
	p.TV = true
	if !principal(r).BreakGlass { // S2: cada acesso do root gera evento
		p.Refresh = tvRefresh
	}
	s.r.Render(w, http.StatusOK, "dashboard", p)
}

func (s *Server) dashboardRoutes(h func(string, rbac.Permission, http.HandlerFunc)) {
	h("GET /painel", rbac.TeamDashboardView, s.dashboard)
	h("GET "+tvPath, rbac.TeamDashboardView, s.dashboardTV)
	h("POST "+tvPath, rbac.TeamDashboardView, s.tvEnter)
	h("GET /relatorios/projetos.csv", rbac.ProjectView, s.projectsCSV)
	h("GET /relatorios/atividades.csv", rbac.ProjectView, s.activitiesCSV)
}
