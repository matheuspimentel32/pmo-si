package web

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
	"sort"
	"strings"
	"time"

	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

//go:embed templates/*.html
var templateFS embed.FS

var pages = []string{"login", "sso_callback", "admin_sso", "reauth", "password", "mfa_code", "mfa_enroll", "admin_user_password", "home", "construction", "me", "admin", "error",
	"admin_users", "admin_user_form", "admin_groups", "admin_group_form", "admin_identity_config",
	"project_form", "project_view", "project_access", "project_approver", "project_duplicate", "project_edit", "project_export", "project_import", "approvals", "admin_substitutes", "project_list",
	"stage_form", "activity_form", "my_items", "dashboard", "admin_params", "dependencies", "blocked", "alerts", "outbox", "admin_templates", "events", "siem_queue", "admin_roles", "admin_retention", "admin_antivirus", "admin_sso_off", "admin_mail"}

// MenuItem é uma aba do menu lateral. Perm vazio = qualquer pessoa logada.
type MenuItem struct {
	Href    string
	Key     string
	Perm    rbac.Permission
	Current bool
	Groups  []MenuGroup // submenu da Administração
}

// MenuGroup é um assunto do submenu. Key vazio = item solto, sem título.
type MenuGroup struct {
	Key   string
	Items []MenuItem
}

// menu segue a spec §3. A aba só aparece com a permissão, e a rota também exige (S13).
var menu = []MenuItem{
	{Href: "/", Key: "menu.home"},
	{Href: "/meus-itens", Key: "menu.my_items"},
	{Href: "/projetos/novo", Key: "menu.new_project", Perm: rbac.ProjectCreate},
	{Href: "/projetos", Key: "menu.projects", Perm: rbac.ProjectView},
	{Href: "/aprovacoes", Key: "menu.approvals", Perm: rbac.ProjectApprove},
	{Href: "/arquivados", Key: "menu.archived", Perm: rbac.ProjectView},
	{Href: "/painel", Key: "menu.dashboard", Perm: rbac.TeamDashboardView},
	{Href: adminPath, Key: "menu.admin", Perm: rbac.AdminAccess, Groups: adminMenu},
	{Href: "/meu-acesso", Key: "menu.my_access"},
}

// adminMenu separa a Administração por assunto. Cada item exige a mesma permissão da rota.
var adminMenu = []MenuGroup{
	{Items: []MenuItem{{Href: adminPath, Key: "admin.overview", Perm: rbac.AdminAccess}}},
	{Key: "admin.group.identity", Items: []MenuItem{
		{Href: "/admin/usuarios", Key: "identity.users.title", Perm: rbac.AdminIdentityManage},
		{Href: "/admin/grupos", Key: "identity.groups.title", Perm: rbac.AdminIdentityManage},
		{Href: rolesPath, Key: "admin.roles.title", Perm: rbac.AdminIdentityManage},
		{Href: "/admin/substitutos", Key: "subst.title", Perm: rbac.AdminIdentityManage},
		{Href: ssoConfigPath, Key: "ssocfg.title", Perm: rbac.AdminIdentityManage},
		{Href: "/admin/identidade/config", Key: "identity.config.title", Perm: rbac.AdminIdentityManage}}},
	{Key: "admin.group.security", Items: []MenuItem{
		{Href: auditPath, Key: "events.title", Perm: rbac.AdminAuditView},
		{Href: retentionPath, Key: "admin.retention.title", Perm: rbac.AdminAuditView},
		{Href: antivirusPath, Key: "antivirus.title", Perm: rbac.AdminAccess},
		{Href: siemPath, Key: "siem.title", Perm: rbac.AdminSIEM}}},
	{Key: "admin.group.projects", Items: []MenuItem{
		{Href: templatesPath, Key: "template.title", Perm: rbac.AdminParamsManage},
		{Href: healthParamsPath, Key: "params.health", Perm: rbac.AdminParamsManage}}},
	{Key: "admin.group.notifications", Items: []MenuItem{
		{Href: "/admin/alertas", Key: "notify.outbox", Perm: rbac.AdminParamsManage},
		{Href: mailPath, Key: "mailcfg.title", Perm: rbac.AdminParamsManage},
		{Href: teamsParamsPath, Key: "teams.title", Perm: rbac.AdminParamsManage}}},
}

// visibleMenu filtra as abas pela permissão do principal.
func visibleMenu(p *rbac.Principal, path string) []MenuItem {
	if p == nil {
		return nil
	}
	var out []MenuItem
	for _, m := range menu {
		if m.Perm != "" && !p.Perms.Has(m.Perm) {
			continue
		}
		m.Current = m.Href == path
		if m.Groups != nil {
			m.Current = m.Current || strings.HasPrefix(path, m.Href+"/")
			m.Groups = visibleGroups(m.Groups, p, path)
		}
		out = append(out, m)
	}
	return out
}

// visibleGroups filtra o submenu. O item fica marcado também nas telas abaixo dele (ex.: /admin/usuarios/3).
func visibleGroups(groups []MenuGroup, p *rbac.Principal, path string) []MenuGroup {
	var out []MenuGroup
	for _, g := range groups {
		vis := MenuGroup{Key: g.Key}
		for _, m := range g.Items {
			if p.Perms.Has(m.Perm) {
				m.Current = m.Href == path || (m.Href != adminPath && strings.HasPrefix(path, m.Href+"/"))
				vis.Items = append(vis.Items, m)
			}
		}
		if len(vis.Items) > 0 {
			out = append(out, vis)
		}
	}
	return out
}

// Section é o assunto da tela atual na Administração, para o caminho no topo da página.
func (p Page) Section() string {
	for _, m := range p.Menu {
		for _, g := range m.Groups {
			for _, i := range g.Items {
				if i.Current {
					return g.Key
				}
			}
		}
	}
	return ""
}

// Page é o que todo template recebe.
type Page struct {
	Lang  string
	Title string
	Path  string
	CSRF  string
	P     *rbac.Principal
	Menu  []MenuItem
	Data  any
	// Modo TV (3.1): sem menu, fonte maior; Refresh > 0 recarrega a tela a cada tantos segundos.
	TV      bool
	Refresh int
}

// Renderer guarda um conjunto de templates por tela.
type Renderer struct {
	dicts Dicts
	sets  map[string]*template.Template
}

// NewRenderer interpreta os templates uma vez, na subida.
func NewRenderer(d Dicts) (*Renderer, error) {
	r := &Renderer{dicts: d, sets: map[string]*template.Template{}}
	stub := template.FuncMap{"t": func(string) string { return "" },
		"date": func(time.Time) string { return "" }, "isodate": func(string) string { return "" }, "datetime": func(time.Time) string { return "" }, "rows": newRowsView, "reflink": project.ReferenceLink, "join": strings.Join, "tform": newTemplateForm, "dfields": newDetailFields, "formerrors": newFormErrors, "dopen": detailsOpen, "rfields": newRiskFields, "textfield": textField, "evidence": newEvidenceView, "evprint": newEvidencePrint, "histview": newHistoryView, "scantext": func(project.Evidence) string { return "" }}
	for _, name := range pages {
		t, err := template.New(name).Funcs(stub).ParseFS(templateFS, "templates/layout.html", "templates/"+name+".html")
		if err != nil {
			return nil, err
		}
		r.sets[name] = t
	}
	return r, nil
}

// Render escreve a tela no idioma da página.
func (r *Renderer) Render(w http.ResponseWriter, status int, name string, p Page) {
	base, ok := r.sets[name]
	if !ok {
		http.Error(w, "template", http.StatusInternalServerError)
		return
	}
	t, err := base.Clone()
	if err != nil {
		http.Error(w, "template", http.StatusInternalServerError)
		return
	}
	text := func(k string) string { return r.dicts.T(p.Lang, k) }
	t.Funcs(template.FuncMap{"t": text, "scantext": func(e project.Evidence) string { return scanText(text, e) },
		"date":    func(d time.Time) string { return formatDate(p.Lang, d) },
		"isodate": func(v string) string { d, _ := project.ParseDue(v); return formatDate(p.Lang, d) }, "datetime": func(d time.Time) string { return formatDateTime(p.Lang, d) }})
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", p); err != nil {
		http.Error(w, "template", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// historyView é o histórico; Open mostra os textos antes e depois já abertos (exportação).
type historyView struct {
	Items []project.HistoryEntry
	Open  bool
}

func newHistoryView(items []project.HistoryEntry, open bool) historyView {
	return historyView{items, open}
}

// rowsView é o que o bloco de linhas do painel recebe.
type rowsView struct {
	Rows []projectRow
	TV   bool
}

func newRowsView(rows []projectRow, tv bool) rowsView { return rowsView{rows, tv} }

// sortedPerms ordena as permissões para a tela "Meu acesso".
func sortedPerms(s rbac.Set) []string {
	out := make([]string, 0, len(s))
	for p := range s {
		out = append(out, string(p))
	}
	sort.Strings(out)
	return out
}

// formatDate escreve uma data (sem hora) no formato do idioma.
func formatDate(lang string, d time.Time) string {
	if lang == LangEN {
		return d.Format("01/02/2006")
	}
	return d.Format("02/01/2006")
}

// formatDateTime escreve data e hora no fuso do sistema (America/Sao_Paulo), no formato do idioma.
func formatDateTime(lang string, d time.Time) string {
	d = d.In(project.Zone)
	if lang == LangEN {
		return d.Format("01/02/2006 3:04 PM")
	}
	return d.Format("02/01/2006 15:04")
}
