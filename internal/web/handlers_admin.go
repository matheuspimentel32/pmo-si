package web

import (
	"context"
	"net/http"

	"pmo-si/internal/overview"
	"pmo-si/internal/rbac"
)

// Administração: visão geral, papéis e retenção (8.1). As telas de cada assunto ficam nos próprios arquivos.

const (
	adminPath     = "/admin"
	rolesPath     = "/admin/papeis"
	retentionPath = "/admin/retencao"
)

// Overview lê os indicadores da Administração.
type Overview interface {
	Load(ctx context.Context) (overview.Overview, error)
	Retention(ctx context.Context) (overview.Retention, error)
}

func (s *Server) adminRoutes() {
	s.mux.Handle("GET "+adminPath, s.authed(s.require(rbac.AdminAccess, http.HandlerFunc(s.admin))))
	s.mux.Handle("GET "+antivirusPath, s.authed(s.require(rbac.AdminAccess, http.HandlerFunc(s.antivirus))))
	s.mux.Handle("GET "+rolesPath, s.authed(s.require(rbac.AdminIdentityManage, http.HandlerFunc(s.rolesList))))
	if s.d.Overview != nil {
		s.mux.Handle("GET "+retentionPath, s.authed(s.require(rbac.AdminAuditView, http.HandlerFunc(s.retention))))
	}
	if s.d.SSO == nil {
		s.mux.Handle("GET "+ssoConfigPath, s.authed(s.require(rbac.AdminIdentityManage, http.HandlerFunc(s.ssoOff))))
	}
}

// adminTile é um número da visão geral; Alert destaca o que pede ação.
type adminTile struct {
	Key   string
	Count int
	Href  string // vazio = sem tela para abrir
	Alert bool
}

type adminData struct {
	Identity, Security []adminTile
	Pending            []adminTile
}

func (s *Server) admin(w http.ResponseWriter, r *http.Request) {
	var o overview.Overview
	var err error
	if s.d.Overview != nil {
		if o, err = s.d.Overview.Load(r.Context()); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	expiring := false
	if s.d.SSO != nil {
		st, err := s.d.SSO.Status(r.Context())
		if err != nil {
			s.internal(w, r, err)
			return
		}
		expiring = st.Expiring
	}
	d := newAdminData(o, principal(r).Perms, expiring)
	mailSt, err := s.mailStatus(r)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if mailSt.Expiring && principal(r).Perms.Has(rbac.AdminParamsManage) {
		d.add("mail_secret", 1, mailPath)
	}
	s.render(w, r, http.StatusOK, "admin", "admin.overview", d)
}

// newAdminData mostra cada número só a quem pode abrir a tela dele.
func newAdminData(o overview.Overview, perms rbac.Set, secretExpiring bool) adminData {
	var d adminData
	if perms.Has(rbac.AdminIdentityManage) {
		d.Identity = []adminTile{
			{Key: "active", Count: o.Active, Href: "/admin/usuarios?status=active"},
			{Key: "unused", Count: o.Unused, Href: "/admin/usuarios?status=unused", Alert: o.Unused > 0},
			{Key: "deactivated", Count: o.Deactivated, Href: "/admin/usuarios?status=inactive"},
			{Key: "locked", Count: o.Locked, Href: "/admin/usuarios?status=locked", Alert: o.Locked > 0},
		}
		d.add("stuck", o.StuckApprovals, "/admin/substitutos")
		d.add("no_group", o.NoGroup, "/admin/usuarios?status=no_group")
		d.add("unused", o.Unused, "/admin/usuarios?status=unused")
		d.add("admin_approver", o.AdminApprove, "/admin/grupos")
		if secretExpiring {
			d.add("secret", 1, ssoConfigPath)
		}
	}
	if perms.Has(rbac.AdminAuditView) {
		d.Security = []adminTile{
			{Key: "failures_day", Count: o.LoginFailuresDay, Href: "/admin/eventos?category=auth&result=failure", Alert: o.LoginFailuresDay > 0},
			{Key: "failures_week", Count: o.LoginFailuresWeek, Href: "/admin/eventos?category=auth&result=failure"},
			{Key: "denied", Count: o.DeniedWeek, Href: "/admin/eventos?severity=critical&result=denied"},
			{Key: "root", Count: o.RootLoginsWeek, Href: "/admin/eventos?category=breakglass", Alert: o.RootLoginsWeek > 0},
		}
	}
	return d
}

func (d *adminData) add(key string, count int, href string) {
	if count > 0 {
		d.Pending = append(d.Pending, adminTile{Key: key, Count: count, Href: href})
	}
}

type roleView struct {
	rbac.RolePerms
	Groups []string
}

func (s *Server) rolesList(w http.ResponseWriter, r *http.Request) {
	roles, err := s.d.Perms.RolePermissions(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	groups, err := s.d.Perms.AllGroupRoles(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	var out []roleView
	for _, role := range roles {
		v := roleView{RolePerms: role}
		for _, g := range groups {
			for _, code := range g.Roles {
				if code == role.Role {
					v.Groups = append(v.Groups, g.Group)
				}
			}
		}
		out = append(out, v)
	}
	s.render(w, r, http.StatusOK, "admin_roles", "admin.roles.title", out)
}

func (s *Server) retention(w http.ResponseWriter, r *http.Request) {
	d, err := s.d.Overview.Retention(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "admin_retention", "admin.retention.title", d)
}

// ssoOff explica por que não há o que configurar no login simulado.
func (s *Server) ssoOff(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "admin_sso_off", "ssocfg.title", nil)
}
