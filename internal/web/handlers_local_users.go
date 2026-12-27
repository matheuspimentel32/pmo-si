package web

import (
	"net/http"
	"strings"
	"time"

	"pmo-si/internal/identity"
	"pmo-si/internal/oidc"
)

// Usuários locais na Administração (F9): criar, redefinir o acesso e vincular à Microsoft.

// provisionalData leva a senha provisória à tela. Ela não é gravada nem registrada: só aparece nesta resposta.
type provisionalData struct {
	ID        int64
	Email     string
	Password  string
	ExpiresAt time.Time
	Reset     bool
	SSOOn     bool
}

func (s *Server) renderProvisional(w http.ResponseWriter, r *http.Request, d provisionalData) {
	if s.d.SSO != nil {
		// A senha já foi gravada: uma falha aqui só esconderia a única chance de vê-la.
		if st, err := s.d.SSO.Status(r.Context()); err == nil {
			d.SSOOn = st.Enabled
		}
	}
	s.render(w, r, http.StatusOK, "admin_user_password", "identity.provisional.title", d)
}

func (s *Server) userCreateLocal(w http.ResponseWriter, r *http.Request, in identity.UserInput) {
	form := userFormData{New: true, User: identity.User{Local: true, DisplayName: in.DisplayName, Email: in.Email}}
	if form.Errors = identity.ValidateUser(in, false); len(form.Errors) > 0 {
		s.renderUserForm(w, r, http.StatusBadRequest, form)
		return
	}
	id, pw, _, err := s.d.Identity.CreateLocalUser(r.Context(), actor(r), in)
	if err != nil {
		s.userFormError(w, r, form, err)
		return
	}
	s.renderProvisional(w, r, provisionalData{ID: id, Email: in.Email, Password: pw.Password, ExpiresAt: pw.ExpiresAt})
}

func (s *Server) userReset(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	pw, _, err := s.d.Identity.ResetAccess(r.Context(), actor(r), u.ID)
	if err != nil {
		s.userFormError(w, r, userFormData{User: u}, err)
		return
	}
	s.renderProvisional(w, r, provisionalData{ID: u.ID, Email: u.Email, Password: pw.Password, ExpiresAt: pw.ExpiresAt, Reset: true})
}

func (s *Server) userLink(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	oid := strings.ToLower(strings.TrimSpace(r.PostFormValue("object_id")))
	form := userFormData{User: u, Link: oid}
	if !oidc.ValidGUID(oid) {
		if len(form.Link) > 36 {
			form.Link = ""
		}
		form.Errors = identity.FieldErrors{"object_id": "identity.err.subject_guid"}
		s.renderUserForm(w, r, http.StatusBadRequest, form)
		return
	}
	if _, err := s.d.Identity.LinkMicrosoft(r.Context(), actor(r), u.ID, oid); err != nil {
		s.userFormError(w, r, form, err)
		return
	}
	http.Redirect(w, r, backPath(r.URL.Path)+"?m=linked", http.StatusSeeOther)
}
