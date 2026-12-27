package web

import (
	"encoding/base64"
	"net/http"

	"pmo-si/internal/rbac"
)

var b64url = base64.RawURLEncoding

func principal(r *http.Request) *rbac.Principal { return rbac.FromContext(r.Context()) }

const mePath = "/meu-acesso"

type meData struct {
	PasswordChanged bool
	SSO             bool // a senha das pessoas é a da Microsoft
	Groups          []rbac.GroupRoles
	Perms           []string
}

func (s *Server) myAccess(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	groups, err := s.d.Perms.UserGroupRoles(r.Context(), p.UserID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "me", "me.title", meData{PasswordChanged: ownsPassword(p) && r.URL.Query().Get("m") == "password", SSO: s.d.SSO != nil, Groups: groups, Perms: sortedPerms(p.Perms)})
}
