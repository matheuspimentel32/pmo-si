package web

import (
	"encoding/base64"
	"net/http"

	"pmo-si/internal/rbac"
)

var b64url = base64.RawURLEncoding

func principal(r *http.Request) *rbac.Principal { return rbac.FromContext(r.Context()) }

type meData struct {
	Groups []rbac.GroupRoles
	Perms  []string
}

func (s *Server) myAccess(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	groups, err := s.d.Perms.UserGroupRoles(r.Context(), p.UserID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "me", "me.title", meData{Groups: groups, Perms: sortedPerms(p.Perms)})
}

type adminData struct {
	Groups      []rbac.GroupRoles
	SSO         bool // modo Entra ID: mostra o atalho da configuração
	SSOExpiring bool // client secret perto do vencimento
}

func (s *Server) admin(w http.ResponseWriter, r *http.Request) {
	groups, err := s.d.Perms.AllGroupRoles(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	d := adminData{Groups: groups, SSO: s.d.SSO != nil}
	if d.SSO {
		st, err := s.d.SSO.Status(r.Context())
		if err != nil {
			s.internal(w, r, err)
			return
		}
		d.SSOExpiring = st.Expiring
	}
	s.render(w, r, http.StatusOK, "admin", "admin.title", d)
}
