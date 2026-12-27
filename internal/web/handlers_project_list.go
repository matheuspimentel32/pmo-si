package web

import (
	"net/http"

	"pmo-si/internal/project"
)

// Listas da funcionalidade 1.3: Projetos em andamento e Arquivados.

type projectListData struct {
	Archived bool
	Action   string // caminho do formulário de filtro
	CSV      string // relatório com os mesmos filtros (3.3)
	Items    []projectRow
	Owners   []project.Person
	Statuses []string
	Status   string
	OwnerID  int64
	Text     string   // busca (7.1)
	Healths  []string // opções do filtro de saúde (1.6)
	Health   string
	Limit    bool // a lista chegou ao limite (S2)
}

// projectRow é uma linha da lista, com a saúde (vazia fora de Em andamento).
type projectRow struct {
	project.Project
	Health project.Health
}

// healthRows junta a saúde aos projetos e aplica o filtro ("" = todas).
func healthRows(items []project.Project, healths map[int64]project.Health, level string) []projectRow {
	var out []projectRow
	for _, p := range items {
		if h := healths[p.ID]; level == "" || h.Level == level {
			out = append(out, projectRow{p, h})
		}
	}
	return out
}

func (s *Server) projectList(w http.ResponseWriter, r *http.Request) {
	s.renderProjectList(w, r, false, "/projetos", "menu.projects")
}

func (s *Server) archivedList(w http.ResponseWriter, r *http.Request) {
	s.renderProjectList(w, r, true, "/arquivados", "menu.archived")
}

// listFilter lê os filtros da URL. Valor fora da lista fixa ou id inválido vale como "todos".
func listFilter(r *http.Request, archived bool) project.ListFilter {
	f := project.ListFilter{Archived: archived}
	if st := r.URL.Query().Get("status"); project.ValidListStatus(st) {
		f.Status = st
	}
	if id, ok := parseID(r.URL.Query().Get("owner")); ok {
		f.OwnerID = id
	}
	f.Text = project.CleanSearch(r.URL.Query().Get("q"))
	return f
}

func (s *Server) renderProjectList(w http.ResponseWriter, r *http.Request, archived bool, path, title string) {
	d, err := s.projectListData(r, archived)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	d.Action, d.CSV = path, csvLink(d)
	s.render(w, r, http.StatusOK, "project_list", title, d)
}

// projectListData lê a lista com os filtros da URL. Serve à tela e ao CSV.
func (s *Server) projectListData(r *http.Request, archived bool) (projectListData, error) {
	f := listFilter(r, archived)
	f.Viewer = projectActor(r)
	items, err := s.d.Projects.List(r.Context(), f)
	if err != nil {
		return projectListData{}, err
	}
	owners, err := s.d.Projects.ListOwners(r.Context(), f.Viewer, archived)
	if err != nil {
		return projectListData{}, err
	}
	healths, err := s.d.Projects.Healths(r.Context(), items)
	if err != nil {
		return projectListData{}, err
	}
	level := r.URL.Query().Get("health")
	if archived || !project.ValidHealth(level) {
		level = ""
	}
	statuses := project.ListStatuses
	if archived {
		statuses = project.ClosedStatuses
	}
	return projectListData{Archived: archived, Items: healthRows(items, healths, level), Owners: owners,
		Statuses: statuses, Status: f.Status, OwnerID: f.OwnerID, Text: f.Text,
		Healths: project.HealthLevels, Health: level, Limit: len(items) >= project.MaxList}, nil
}
