package web

import (
	"net/http"
	"net/url"
	"slices"

	"pmo-si/internal/project"
)

// Listas da funcionalidade 1.3: Projetos em andamento e Arquivados.

type projectListData struct {
	Archived bool
	Invalid  bool   // algum filtro da URL não existe: nada é listado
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

// listFilter lê os filtros da URL. ok é falso quando algum valor não existe na tela: responder com a
// lista inteira daria a impressão de que o filtro valeu (relatório de 2026-12-29, nº 7).
func listFilter(q url.Values, archived bool, owners []project.Person) (f project.ListFilter, health string, ok bool) {
	f = project.ListFilter{Archived: archived}
	statuses, levels := listOptions(archived)
	ok = true
	pick := func(name string, options []string) string {
		v := q.Get(name)
		if v == "" || slices.Contains(options, v) {
			return v
		}
		ok = false
		return ""
	}
	f.Status, health = pick("status", statuses), pick("health", levels)
	if v := q.Get("owner"); v != "" {
		id, _ := parseID(v)
		if slices.ContainsFunc(owners, func(p project.Person) bool { return p.ID == id }) {
			f.OwnerID = id
		} else {
			ok = false
		}
	}
	text, valid := project.CleanSearch(q.Get("q"))
	f.Text = text
	return f, health, ok && valid
}

// listOptions são os status e a saúde que cada lista oferece. Arquivados não têm saúde.
func listOptions(archived bool) (statuses, healths []string) {
	if archived {
		return project.ClosedStatuses, nil
	}
	return project.ListStatuses, project.HealthLevels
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

// projectListData lê a lista com os filtros da URL. Serve à tela e ao CSV. Com filtro inválido, vem sem itens.
func (s *Server) projectListData(r *http.Request, archived bool) (projectListData, error) {
	viewer := projectActor(r)
	owners, err := s.d.Projects.ListOwners(r.Context(), viewer, archived)
	if err != nil {
		return projectListData{}, err
	}
	f, level, ok := listFilter(r.URL.Query(), archived, owners)
	f.Viewer = viewer
	d := projectListData{Archived: archived, Invalid: !ok, Owners: owners, Status: f.Status, OwnerID: f.OwnerID, Text: f.Text, Health: level}
	d.Statuses, d.Healths = listOptions(archived)
	if !ok {
		return d, nil
	}
	items, err := s.d.Projects.List(r.Context(), f)
	if err != nil {
		return d, err
	}
	healths, err := s.d.Projects.Healths(r.Context(), items)
	if err != nil {
		return d, err
	}
	d.Items, d.Limit = healthRows(items, healths, level), len(items) >= project.MaxList
	return d, nil
}
