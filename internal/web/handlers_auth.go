package web

import (
	"errors"
	"net/http"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
)

type notice struct{ Class, Key string }

type loginData struct {
	Notice    *notice
	Email     string
	SSO       bool // modo Entra ID: e-mail e senha só para a conta de emergência
	SSOActive bool // login da Microsoft configurado e ligado
	Emergency bool // abre o bloco da conta de emergência
}

type reauthData struct {
	Notice *notice
	Next   string
	SSO    bool // confirma pela Microsoft em vez da senha
}

var loginNotices = map[string]notice{
	"expired":    {"warn", "login.expired"},
	"out":        {"ok", "login.logged_out"},
	"sso":        {"warn", "sso.not_configured"},
	"sso_failed": {"error", "sso.failed"},
	"sso_down":   {"error", "sso.unavailable"},
	"sso_off":    {"warn", "sso.off"},
}

// preToken garante o token CSRF de antes do login (cookie + campo do formulário).
func preToken(w http.ResponseWriter, r *http.Request) (string, error) {
	if c, err := r.Cookie(preCookie); err == nil && auth.ValidTokenFormat(c.Value) {
		return c.Value, nil
	}
	tok, err := auth.NewCSRFToken()
	if err != nil {
		return "", err
	}
	v := auth.EncodeCSRF(tok)
	http.SetCookie(w, &http.Cookie{Name: preCookie, Value: v, Path: "/",
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	return v, nil
}

// checkPre confere o CSRF de formulário sem sessão.
func checkPre(r *http.Request) bool {
	c, err := r.Cookie(preCookie)
	if err != nil {
		return false
	}
	expected, ok := decodeToken(c.Value)
	return ok && auth.CheckCSRF(expected, r.PostFormValue("csrf"))
}

func decodeToken(v string) ([]byte, bool) {
	if !auth.ValidTokenFormat(v) {
		return nil, false
	}
	b, err := b64url.DecodeString(v)
	return b, err == nil
}

func (s *Server) renderAnon(w http.ResponseWriter, r *http.Request, status int, name, titleKey string, data any) {
	tok, err := preToken(w, r)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	pg := s.page(r, titleKey, data)
	pg.CSRF = tok
	s.r.Render(w, status, name, pg)
}

func (s *Server) loginForm(w http.ResponseWriter, r *http.Request) {
	d := loginData{}
	if n, ok := loginNotices[r.URL.Query().Get("m")]; ok {
		d.Notice = &n
	}
	s.renderLogin(w, r, http.StatusOK, d)
}

// renderLogin completa a tela com a situação do SSO. Desligado (primeiro acesso), só o root entra.
func (s *Server) renderLogin(w http.ResponseWriter, r *http.Request, status int, d loginData) {
	if s.d.SSO != nil {
		st, err := s.d.SSO.Status(r.Context())
		if err != nil {
			s.internal(w, r, err)
			return
		}
		d.SSO, d.SSOActive = true, st.Active()
		d.Emergency = d.Emergency || !d.SSOActive
	}
	s.renderAnon(w, r, status, "login", "login.title", d)
}

func (s *Server) loginSubmit(w http.ResponseWriter, r *http.Request) {
	if !checkPre(r) {
		s.renderError(w, r, http.StatusForbidden, "forbidden")
		return
	}
	email := r.PostFormValue("email")
	userID, err := s.authenticate(r, email, r.PostFormValue("password"))
	if errors.Is(err, auth.ErrInvalidCredentials) {
		d := loginData{Notice: &notice{"error", "login.error"}, Emergency: true}
		if len(email) <= 254 {
			d.Email = email
		}
		s.renderLogin(w, r, http.StatusUnauthorized, d)
		return
	}
	if err == nil {
		err = s.startSession(w, r, userID)
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// authenticate desvia o e-mail reservado do root para o break glass, fora do
// provedor: o SSO nunca autentica a conta de emergência (adendo de 2026-12-20).
func (s *Server) authenticate(r *http.Request, email, password string) (int64, error) {
	if norm, ok := auth.NormalizeEmail(email); ok && norm == auth.BreakGlassEmail {
		u, err := s.d.Auth.BreakGlassLogin(r.Context(), password)
		return u.ID, err
	}
	id, err := s.d.Provider.Authenticate(r.Context(), auth.Credentials{Email: email, Password: password})
	if err != nil {
		return 0, err
	}
	user, found, err := s.d.Users.BySubject(r.Context(), id.Subject)
	if err == nil && !found {
		err = errors.New("usuário autenticado sem registro local")
	}
	return user.ID, err
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r.Context())
	p := principal(r)
	if err := s.d.Sessions.Delete(r.Context(), sess.IDHash); err != nil {
		s.internal(w, r, err)
		return
	}
	_ = s.d.Audit.Record(r.Context(), audit.Event{ActorID: audit.ID(p.UserID), BreakGlass: p.BreakGlass,
		Type: audit.Logout, Result: audit.Success})
	s.toLogin(w, r, "out")
}

func (s *Server) reauthForm(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d := reauthData{Next: safeNext(q.Get("next")), SSO: s.d.SSO != nil && !principal(r).BreakGlass}
	title := "reauth.title"
	if d.SSO {
		title = "reauth.sso.title"
		if m := q.Get("m"); m == "sso_failed" || m == "sso_down" || m == "sso_off" {
			n := loginNotices[m]
			d.Notice = &n
		}
	}
	s.render(w, r, http.StatusOK, "reauth", title, d)
}

func (s *Server) reauthSubmit(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	next := safeNext(r.PostFormValue("next"))
	err := s.d.Auth.Reauthenticate(r.Context(), p.UserID, r.PostFormValue("password"))
	if errors.Is(err, auth.ErrInvalidCredentials) {
		s.render(w, r, http.StatusUnauthorized, "reauth", "reauth.title", reauthData{Notice: &notice{"error", "reauth.error"}, Next: next,
			SSO: s.d.SSO != nil && !p.BreakGlass})
		return
	}
	if err == nil {
		err = s.d.Sessions.MarkReauth(r.Context(), sessionFrom(r.Context()).IDHash, s.d.Now())
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}
