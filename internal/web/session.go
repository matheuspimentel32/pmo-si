package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/rbac"
)

type sessKey struct{}

func sessionFrom(ctx context.Context) *auth.Session {
	s, _ := ctx.Value(sessKey{}).(*auth.Session)
	return s
}

// touchEvery evita gravar no banco a cada requisição.
const touchEvery = time.Minute

// authed exige sessão válida, carrega permissões e confere CSRF em todo POST.
func (s *Server) authed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, user, err := s.loadSession(w, r)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		if sess == nil {
			return // loadSession já redirecionou
		}
		perms, err := s.d.Perms.Permissions(r.Context(), user.ID, user.BreakGlass)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		p := &rbac.Principal{UserID: user.ID, DisplayName: user.DisplayName, BreakGlass: user.BreakGlass, MustChange: user.MustChange,
			Local: user.Local, Step: nextStep(user, sess), Perms: perms}
		ctx := context.WithValue(rbac.WithPrincipal(r.Context(), p), sessKey{}, sess)
		r = r.WithContext(ctx)
		h := s.guarded(p, sess, next)
		if user.BreakGlass {
			s.serveRoot(w, r, h) // D1.1: cada ação do root vira evento de segurança, inclusive a que nem começa (14.3)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// guarded confere o formulário, a trava do modo TV e as etapas do acesso antes de chegar à tela.
func (s *Server) guarded(p *rbac.Principal, sess *auth.Session, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && !readForm(w, r) {
			s.renderError(w, r, http.StatusRequestEntityTooLarge, "toolarge")
			return
		}
		if r.Method == http.MethodPost && !auth.CheckCSRF(sess.CSRF, r.PostFormValue("csrf")) {
			s.csrfFailed(w, r)
			return
		}
		if sess.TVOnly && !tvAllowed(r.URL.Path) {
			http.Redirect(w, r, "/reauth?next=/painel", http.StatusSeeOther)
			return
		}
		if p.Step != "" && r.URL.Path != p.Step && r.URL.Path != "/logout" {
			markRoot(w, audit.Denied, "access_step")
			http.Redirect(w, r, p.Step, http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// nextStep é a tela que falta para concluir o acesso: trocar a senha provisória, cadastrar o aplicativo
// ou informar o código. Vazio = acesso completo.
func nextStep(u auth.UserRecord, sess *auth.Session) string {
	switch {
	case u.MustChange:
		return passwordPath
	case u.Local && !u.MFA:
		return enrollPath
	case sess.MFAPending:
		return codePath
	}
	return ""
}

// loadSession devolve sessão nil (e já redireciona) quando não há login válido.
func (s *Server) loadSession(w http.ResponseWriter, r *http.Request) (*auth.Session, auth.UserRecord, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || !auth.ValidTokenFormat(c.Value) {
		s.toLogin(w, r, "")
		return nil, auth.UserRecord{}, nil
	}
	idHash := auth.HashToken(c.Value)
	sess, found, err := s.d.Sessions.Get(r.Context(), idHash)
	if err != nil || !found {
		if err == nil {
			s.toLogin(w, r, "")
		}
		return nil, auth.UserRecord{}, err
	}
	now := s.d.Now()
	if err := sess.Check(now); errors.Is(err, auth.ErrSessionExpired) {
		return nil, auth.UserRecord{}, s.expire(w, r, sess)
	}
	user, found, err := s.d.Users.ByID(r.Context(), sess.UserID)
	if err != nil || !found || !user.Active {
		if err == nil {
			err = s.d.Sessions.Delete(r.Context(), idHash)
			s.toLogin(w, r, "")
		}
		return nil, auth.UserRecord{}, err
	}
	if ok, err := s.localStillAllowed(r.Context(), user, now); err != nil || !ok {
		if err == nil {
			return nil, auth.UserRecord{}, s.expire(w, r, sess)
		}
		return nil, auth.UserRecord{}, err
	}
	if now.Sub(sess.LastSeenAt) >= touchEvery {
		if err := s.d.Sessions.Touch(r.Context(), idHash, now); err != nil {
			return nil, auth.UserRecord{}, err
		}
	}
	return &sess, user, nil
}

// localStillAllowed derruba a sessão do usuário local quando o SSO é ligado ou a senha provisória vence.
// Se a situação do SSO não puder ser lida, o erro recusa a requisição.
func (s *Server) localStillAllowed(ctx context.Context, u auth.UserRecord, now time.Time) (bool, error) {
	if !u.Local {
		return true, nil
	}
	if u.Expired(now) {
		return false, nil
	}
	return s.d.Auth.LocalAllowed(ctx)
}

func (s *Server) expire(w http.ResponseWriter, r *http.Request, sess auth.Session) error {
	if err := s.d.Sessions.Delete(r.Context(), sess.IDHash); err != nil {
		return err
	}
	user, found, _ := s.d.Users.ByID(r.Context(), sess.UserID)
	err := s.d.Audit.Record(r.Context(), audit.Event{ActorID: audit.ID(sess.UserID),
		BreakGlass: found && user.BreakGlass, Type: audit.SessionExpired, Result: audit.Success})
	if err != nil {
		return err
	}
	s.toLogin(w, r, "expired")
	return nil
}

func (s *Server) toLogin(w http.ResponseWriter, r *http.Request, reason string) {
	clearCookie(w, sessionCookie)
	target := "/login"
	if reason != "" {
		target += "?m=" + reason
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// startSession cria sessão nova (ID novo a cada login) e apaga a anterior. pending = falta o segundo fator.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID int64, pending bool) error {
	if c, err := r.Cookie(sessionCookie); err == nil && auth.ValidTokenFormat(c.Value) {
		if err := s.d.Sessions.Delete(r.Context(), auth.HashToken(c.Value)); err != nil {
			return err
		}
	}
	token, sess, err := auth.NewSession(userID, s.d.Now())
	if err != nil {
		return err
	}
	sess.MFAPending = pending
	if err := s.d.Sessions.Create(r.Context(), sess); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/",
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	clearCookie(w, preCookie)
	return nil
}

func clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
}

// nextParam é a tela para onde voltar, com os filtros dela.
func nextParam(r *http.Request) string {
	if r.URL.RawQuery == "" {
		return r.URL.Path
	}
	return url.QueryEscape(r.URL.RequestURI())
}

// RequireReauth protege ação crítica: sem reautenticação recente, pede a senha.
func (s *Server) RequireReauth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := sessionFrom(r.Context())
		if sess == nil || !sess.ReauthValid(s.d.Now()) {
			markRoot(w, audit.Denied, "reauth")
			http.Redirect(w, r, "/reauth?next="+nextParam(r), http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}
