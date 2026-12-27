package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/identity"
	"pmo-si/internal/overview"
	"pmo-si/internal/rbac"
)

type memOverview struct{}

func sampleOverview() overview.Overview {
	return overview.Overview{Active: 5, Unused: 2, NoGroup: 1, AdminApprove: 1, LoginFailuresDay: 41, DeniedWeek: 7, StuckApprovals: 3}
}
func (memOverview) Load(context.Context) (overview.Overview, error) { return sampleOverview(), nil }
func (memOverview) Retention(context.Context) (overview.Retention, error) {
	return overview.Retention{Total: 1234}, nil
}

func sampleRoles() []roleView {
	return []roleView{{RolePerms: rbac.RolePerms{Role: "admin", Perms: []string{"admin.access"}}, Groups: []string{"Administração"}}, {RolePerms: rbac.RolePerms{Role: "reader"}}}
}

func (m *memUsers) RolePermissions(context.Context) ([]rbac.RolePerms, error) {
	return []rbac.RolePerms{{Role: "admin", Perms: []string{"admin.access"}}, {Role: "reader", Perms: []string{"project.view"}}}, nil
}

func TestAdminOverviewFollowsPermissions(t *testing.T) {
	e, c, _ := adminEnv(t)
	_, body := get(t, c, e.srv.URL+"/admin")
	wantAll(t, body, "<strong>41</strong>", "Pedidos de aprovação que ninguém pode decidir: <strong>3</strong>", "Identidade e acesso", `href="/admin/retencao"`)
	only := newAdminData(sampleOverview(), rbac.Set{rbac.AdminAccess: true}, true)
	if only.Identity != nil || only.Security != nil || only.Pending != nil {
		t.Errorf("sem permissão, nenhum número: %+v", only)
	}
}

func TestAdminMenuFiltersAndMarksCurrent(t *testing.T) {
	p := &rbac.Principal{Perms: rbac.Set{rbac.AdminAccess: true, rbac.AdminAuditView: true}}
	pg := Page{Menu: visibleMenu(p, "/admin/eventos")}
	if got := pg.Section(); got != "admin.group.security" {
		t.Errorf("assunto: %q", got)
	}
	for _, m := range pg.Menu {
		for _, g := range m.Groups {
			for _, i := range g.Items {
				if !p.Perms.Has(i.Perm) {
					t.Errorf("item sem permissão no menu: %s", i.Href)
				}
				if i.Current != (i.Href == "/admin/eventos") {
					t.Errorf("marcação errada: %+v", i)
				}
			}
		}
	}
}

// Todo item do submenu abre: nenhum leva a uma tela que não existe.
func TestAdminMenuHasNoDeadLinks(t *testing.T) {
	e, c, _ := adminEnv(t)
	for _, g := range adminMenu {
		for _, i := range g.Items {
			if code, body := get(t, c, e.srv.URL+i.Href); code != http.StatusOK || !strings.Contains(body, `href="`+i.Href+`" aria-current="page"`) {
				t.Errorf("%s: %d", i.Href, code)
			}
		}
	}
	e.login(t, c, "carla.nunes@example.com")
	for _, g := range adminMenu {
		for _, i := range g.Items {
			if code, _ := get(t, c, e.srv.URL+i.Href); code != http.StatusForbidden {
				t.Errorf("%s sem permissão: %d", i.Href, code)
			}
		}
	}
}

func TestUsersFilter(t *testing.T) {
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	old, recent := now.AddDate(0, 0, -91), now.AddDate(0, 0, -1)
	for name, c := range map[string]struct {
		u      identity.User
		status string
		want   bool
	}{
		"entrou há 91 dias":     {identity.User{Active: true, CreatedAt: old, LastLogin: &old}, "unused", true},
		"entrou ontem":          {identity.User{Active: true, CreatedAt: old, LastLogin: &recent}, "unused", false},
		"nova, nunca entrou":    {identity.User{Active: true, CreatedAt: recent}, "unused", false},
		"antiga, nunca entrou":  {identity.User{Active: true, CreatedAt: old}, "unused", true},
		"desativada":            {identity.User{CreatedAt: old}, "unused", false},
		"root":                  {identity.User{Active: true, BreakGlass: true, CreatedAt: old}, "unused", false},
		"sem grupo":             {identity.User{Active: true}, "no_group", true},
		"filtro desconhecido":   {identity.User{}, "x", true},
		"desativada em inativo": {identity.User{}, "inactive", true},
	} {
		if got := matchStatus(c.u, c.status, now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	e, c, _ := adminEnv(t)
	_, body := get(t, c, e.srv.URL+"/admin/usuarios?q=CARLA&status=active")
	if !strings.Contains(body, `href="/admin/usuarios/3"`) || strings.Contains(body, `href="/admin/usuarios/6"`) {
		t.Error("a busca não filtrou por nome")
	}
}

// Depois da senha, a pessoa volta para a lista já filtrada.
func TestReauthKeepsFilter(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "fabio.lins@example.com")
	resp, err := c.Get(e.srv.URL + "/admin/usuarios?status=unused")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	u, _ := url.Parse(resp.Header.Get("Location"))
	if u.Path != "/reauth" || u.Query().Get("next") != "/admin/usuarios?status=unused" {
		t.Errorf("destino: %s", u)
	}
}
