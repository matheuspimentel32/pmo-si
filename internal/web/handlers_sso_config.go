package web

import (
	"errors"
	"net/http"

	"pmo-si/internal/audit"
	"pmo-si/internal/oidc"
	"pmo-si/internal/rbac"
	"pmo-si/internal/settings"
	"pmo-si/internal/sso"
)

// Tela "Login da Microsoft" (5.1, seção 12 do plano). Qualquer administrador altera (D8), com a
// identidade confirmada de novo. O client secret só entra: nenhuma tela o mostra.

const ssoConfigPath = "/admin/login-microsoft"

type ssoConfigData struct {
	Notice *notice
	Status sso.Status
	Form   sso.Input
	Errors map[string]string
	Root   bool
}

var ssoConfigNotices = map[string]notice{
	"saved":     {"warn", "ssocfg.saved"},
	"nochange":  {"ok", "identity.ok.nochange"},
	"tested":    {"ok", "ssocfg.tested"},
	"on":        {"ok", "ssocfg.on"},
	"off":       {"warn", "ssocfg.off"},
	"untested":  {"error", "ssocfg.err.untested"},
	"t_down":    {"error", "sso.unavailable"},
	"t_refused": {"error", "ssocfg.test.refused"},
	"t_code":    {"error", "ssocfg.test.code"},
	"t_mfa":     {"error", "ssocfg.test.mfa"},
	"t_person":  {"error", "ssocfg.test.person"},
	"t_changed": {"error", "ssocfg.test.changed"},
	"t_other":   {"error", "ssocfg.test.other"},
}

// testNotice leva o motivo da falha a quem configura. Os demais motivos ficam no evento.
var testNotice = map[string]string{
	oidc.ReasonUnavailable: "t_down",
	"provider_refused":     "t_refused",
	oidc.ReasonExchange:    "t_code",
	oidc.ReasonMFA:         "t_mfa",
	"not_registered":       "t_person",
	"inactive":             "t_person",
	"break_glass":          "t_person",
	sso.ReasonOff:          "t_changed",
}

func ssoTestTarget(reason string) string {
	if n, ok := testNotice[reason]; ok {
		return ssoConfigPath + "?m=" + n
	}
	return ssoConfigPath + "?m=t_other"
}

func (s *Server) ssoConfigRoutes() {
	if s.d.SSO == nil {
		return
	}
	get := func(path string, h http.HandlerFunc) {
		s.mux.Handle("GET "+path, s.authed(s.require(rbac.AdminIdentityManage, s.RequireReauth(h))))
	}
	post := func(path string, h http.HandlerFunc) {
		s.mux.Handle("POST "+path, s.authed(s.require(rbac.AdminIdentityManage, s.reauthPost(h))))
	}
	get(ssoConfigPath, s.ssoConfigForm)
	post(ssoConfigPath, s.ssoConfigSave)
	post(ssoConfigPath+"/ligar", s.ssoConfigSwitch)
	// GET porque leva a outro site: a CSP (form-action) barra o redirecionamento de um formulário.
	get(ssoConfigPath+"/testar", s.ssoConfigTest)
}

func (s *Server) ssoConfigForm(w http.ResponseWriter, r *http.Request) {
	st, err := s.d.SSO.Status(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	d := ssoConfigData{Status: st, Form: sso.Input{PublicURL: st.PublicURL, TenantID: st.TenantID, ClientID: st.ClientID}}
	if st.ExpiresOn != nil {
		d.Form.ExpiresOn = st.ExpiresOn.Format("2006-01-02")
	}
	if n, ok := ssoConfigNotices[r.URL.Query().Get("m")]; ok {
		d.Notice = &n
	}
	s.renderSSOConfig(w, r, http.StatusOK, d)
}

func (s *Server) renderSSOConfig(w http.ResponseWriter, r *http.Request, status int, d ssoConfigData) {
	d.Form.Secret = "" // nunca volta para a tela
	d.Root = principal(r).BreakGlass
	s.render(w, r, status, "admin_sso", "ssocfg.title", d)
}

func (s *Server) ssoConfigSave(w http.ResponseWriter, r *http.Request) {
	in := sso.Input{PublicURL: r.PostFormValue("public_url"), TenantID: r.PostFormValue("tenant_id"),
		ClientID: r.PostFormValue("client_id"), Secret: r.PostFormValue("client_secret"), ExpiresOn: r.PostFormValue("expires_on")}
	errs, err := s.d.SSO.Save(r.Context(), settingsActor(r), in)
	switch {
	case errors.Is(err, settings.ErrNoChange):
		http.Redirect(w, r, ssoConfigPath+"?m=nochange", http.StatusSeeOther)
	case err != nil:
		s.internal(w, r, err)
	case len(errs) > 0:
		st, err := s.d.SSO.Status(r.Context())
		if err != nil {
			s.internal(w, r, err)
			return
		}
		s.renderSSOConfig(w, r, http.StatusBadRequest, ssoConfigData{Status: st, Form: in, Errors: errs,
			Notice: &notice{"error", "ssocfg.err.form"}})
	default:
		http.Redirect(w, r, ssoConfigPath+"?m=saved", http.StatusSeeOther)
	}
}

func (s *Server) ssoConfigSwitch(w http.ResponseWriter, r *http.Request) {
	on, m := r.PostFormValue("enabled") == "1", "off"
	if on {
		m = "on"
	}
	err := s.d.SSO.SetEnabled(r.Context(), settingsActor(r), on)
	switch {
	case errors.Is(err, settings.ErrNoChange):
		m = "nochange"
	case errors.Is(err, settings.ErrInvalid):
		m = "untested"
		markRoot(w, audit.Denied, m)
	case err != nil:
		s.internal(w, r, err)
		return
	}
	http.Redirect(w, r, ssoConfigPath+"?m="+m, http.StatusSeeOther)
}

// ssoConfigTest leva a pessoa à Microsoft com os dados salvos, mesmo com o login desligado.
func (s *Server) ssoConfigTest(w http.ResponseWriter, r *http.Request) {
	st, err := s.d.SSO.Status(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	a, err := oidc.NewAttempt(false, "", s.d.Now())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	a.Test, a.Version = true, st.Version
	s.ssoStart(w, r, a, settings.EvSSOTest, audit.ID(principal(r).UserID), ssoTestTarget)
}

// finishTest roda dentro de authed e require. Confere a pessoa (S10), sem abrir sessão para ela.
func (s *Server) finishTest(w http.ResponseWriter, r *http.Request, a oidc.Attempt) {
	id := audit.ID(principal(r).UserID)
	sub, err := s.ssoSubject(r, a)
	if err != nil {
		s.ssoError(w, r, err, settings.EvSSOTest, id, ssoTestTarget)
		return
	}
	user, found, err := s.d.Users.BySubject(r.Context(), sub)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if reason := ssoRefusal(user, found); reason != "" {
		s.ssoFailed(w, r, settings.EvSSOTest, id, reason, "", ssoTestTarget(reason))
		return
	}
	err = s.d.SSO.MarkTested(r.Context(), settingsActor(r), a.Version)
	if errors.Is(err, settings.ErrInvalid) {
		s.ssoFailed(w, r, settings.EvSSOTest, id, "settings_changed", "", ssoConfigPath+"?m=t_changed")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	http.Redirect(w, r, ssoConfigPath+"?m=tested", http.StatusSeeOther)
}
