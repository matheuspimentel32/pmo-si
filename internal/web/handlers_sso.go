package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/oidc"
	"pmo-si/internal/rbac"
	"pmo-si/internal/settings"
	"pmo-si/internal/sso"
)

const (
	ssoCookie   = "__Host-pmo_sso" // tentativa de login em andamento, assinada
	ssoFinish   = "/sso/microsoft/finish"
	ssoReauth   = "/sso/microsoft/reauth"
	maxSSOParam = 8 << 10
)

// SSO é o login pelo Entra ID (5.1). Deps.SSO nil = login simulado; com ele, o login ainda pode
// estar desligado na tela de configuração.
type SSO interface {
	AuthURL(ctx context.Context, a oidc.Attempt) (string, error)
	Finish(ctx context.Context, code string, a oidc.Attempt) (string, error)
	Status(ctx context.Context) (sso.Status, error)
	Save(ctx context.Context, a settings.Actor, in sso.Input) (map[string]string, error)
	MarkTested(ctx context.Context, a settings.Actor, version int64) error
	SetEnabled(ctx context.Context, a settings.Actor, on bool) error
}

func (s *Server) ssoRoutes() {
	s.mux.HandleFunc("GET /sso/microsoft", s.ssoMicrosoft)
	s.mux.HandleFunc("GET /sso/microsoft/callback", s.ssoCallback)
	s.mux.HandleFunc("GET "+ssoFinish, s.ssoFinish)
	s.mux.Handle("GET "+ssoReauth, s.authed(http.HandlerFunc(s.ssoReauthStart)))
	s.ssoConfigRoutes()
}

// ssoMicrosoft inicia o login. Sem SSO configurado, registra a tentativa e volta com aviso.
func (s *Server) ssoMicrosoft(w http.ResponseWriter, r *http.Request) {
	if s.d.SSO == nil {
		s.ssoFailed(w, r, audit.SSOAttempt, nil, "not_configured", "", "/login?m=sso")
		return
	}
	a, err := oidc.NewAttempt(false, "", s.d.Now())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.ssoStart(w, r, a, audit.SSOAttempt, nil, loginTarget)
}

// ssoReauthStart pede novo login na Microsoft para a ação crítica (D4). O root e os usuários locais usam a senha do sistema.
func (s *Server) ssoReauthStart(w http.ResponseWriter, r *http.Request) {
	next := safeNext(r.URL.Query().Get("next"))
	p := principal(r)
	if s.d.SSO == nil || p.BreakGlass || p.Local {
		markRoot(w, audit.Denied, "reauth")
		http.Redirect(w, r, reauthURL(next, ""), http.StatusSeeOther)
		return
	}
	a, err := oidc.NewAttempt(true, next, s.d.Now())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.ssoStart(w, r, a, audit.ReauthEvent, audit.ID(p.UserID), reauthTarget(next))
}

func reauthURL(next, notice string) string {
	u := "/reauth?next=" + url.QueryEscape(next)
	if notice != "" {
		u += "&m=" + notice
	}
	return u
}

// loginTarget e reauthTarget dizem para onde voltar depois de uma falha, conforme o motivo.
func loginTarget(reason string) string { return "/login?m=" + ssoNotice(reason) }

func reauthTarget(next string) func(string) string {
	return func(reason string) string { return reauthURL(next, ssoNotice(reason)) }
}

// ssoStart guarda a tentativa no cookie e leva a pessoa à Microsoft.
func (s *Server) ssoStart(w http.ResponseWriter, r *http.Request, a oidc.Attempt, event string, actor *int64, back func(string) string) {
	target, err := s.d.SSO.AuthURL(r.Context(), a)
	if err != nil {
		s.ssoError(w, r, err, event, actor, back)
		return
	}
	value, err := s.sealer.Seal(a)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: ssoCookie, Value: value, Path: "/", MaxAge: int(oidc.AttemptTTL.Seconds()),
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// ssoCallback recebe a volta da Microsoft. O navegador não manda cookies Strict numa navegação que
// começou em outro site; por isso esta página só segue para o finish, já dentro do PMO SI.
func (s *Server) ssoCallback(w http.ResponseWriter, r *http.Request) {
	q, fwd := r.URL.Query(), url.Values{}
	for _, k := range []string{"code", "state", "error"} {
		if v := q.Get(k); v != "" && len(v) <= maxSSOParam {
			fwd.Set(k, v)
		}
	}
	next := ssoFinish + "?" + fwd.Encode()
	w.Header().Set("Refresh", "0; url="+next)
	s.render(w, r, http.StatusOK, "sso_callback", "sso.callback.title", next)
}

// ssoFinish confere a tentativa e decide entre login e ação crítica.
func (s *Server) ssoFinish(w http.ResponseWriter, r *http.Request) {
	if s.d.SSO == nil {
		s.notFound(w, r)
		return
	}
	var a oidc.Attempt
	ok := false
	if c, err := r.Cookie(ssoCookie); err == nil {
		a, ok = s.sealer.Open(c.Value, s.d.Now())
	}
	if !ok {
		s.ssoFailed(w, r, audit.SSOAttempt, nil, "attempt_missing_or_expired", "", "/login?m=sso_failed")
		return
	}
	if !a.StateMatches(r.URL.Query().Get("state")) {
		s.ssoFailed(w, r, audit.SSOAttempt, nil, "state_mismatch", "", "/login?m=sso_failed")
		return
	}
	clearCookie(w, ssoCookie) // cada tentativa vale uma vez
	with := func(f func(http.ResponseWriter, *http.Request, oidc.Attempt)) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { f(w, r, a) })
	}
	switch {
	case a.Test:
		s.authed(s.require(rbac.AdminIdentityManage, with(s.finishTest))).ServeHTTP(w, r)
	case a.Reauth:
		s.authed(with(s.finishReauth)).ServeHTTP(w, r)
	default:
		s.finishLogin(w, r, a)
	}
}

// ssoSubject valida a resposta da Microsoft e devolve o oid.
func (s *Server) ssoSubject(r *http.Request, a oidc.Attempt) (string, error) {
	q := r.URL.Query()
	if q.Has("error") || q.Get("code") == "" {
		return "", &oidc.Error{Reason: "provider_refused", Code: oidc.SafeCode(q.Get("error"))}
	}
	return s.d.SSO.Finish(r.Context(), q.Get("code"), a)
}

func (s *Server) finishLogin(w http.ResponseWriter, r *http.Request, a oidc.Attempt) {
	sub, err := s.ssoSubject(r, a)
	if err != nil {
		s.ssoError(w, r, err, audit.SSOAttempt, nil, loginTarget)
		return
	}
	user, found, err := s.d.Users.BySubject(r.Context(), sub)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if reason := ssoRefusal(user, found); reason != "" {
		var actor *int64
		if found {
			actor = audit.ID(user.ID)
		}
		s.ssoFailed(w, r, audit.LoginFailure, actor, reason, "", "/login?m=sso_failed")
		return
	}
	err = s.d.Audit.Record(r.Context(), audit.Event{ActorID: audit.ID(user.ID), Type: audit.LoginSuccess,
		Result: audit.Success, Detail: map[string]string{"provider": "microsoft"}})
	if err == nil {
		err = s.startSession(w, r, user.ID, false)
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// ssoRefusal diz por que a pessoa autenticada não entra (D1 = A). Vazio = pode entrar.
func ssoRefusal(u auth.UserRecord, found bool) string {
	switch {
	case !found:
		return "not_registered"
	case u.BreakGlass:
		return "break_glass"
	case !u.Active:
		return "inactive"
	case u.Local:
		return "local_account"
	}
	return ""
}

// finishReauth roda dentro de authed. Só vale para a mesma pessoa da sessão.
func (s *Server) finishReauth(w http.ResponseWriter, r *http.Request, a oidc.Attempt) {
	p := principal(r)
	id, next := audit.ID(p.UserID), safeNext(a.Next)
	sub, err := s.ssoSubject(r, a)
	if err != nil {
		s.ssoError(w, r, err, audit.ReauthEvent, id, reauthTarget(next))
		return
	}
	user, found, err := s.d.Users.ByID(r.Context(), p.UserID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	reason := ssoRefusal(user, found)
	if reason == "" && user.Subject != sub {
		reason = "other_person"
	}
	if reason != "" {
		s.ssoFailed(w, r, audit.ReauthEvent, id, reason, "", reauthURL(next, "sso_failed"))
		return
	}
	err = s.d.Audit.Record(r.Context(), audit.Event{ActorID: id, Type: audit.ReauthEvent,
		Result: audit.Success, Detail: map[string]string{"provider": "microsoft"}})
	if err == nil {
		err = s.d.Sessions.MarkReauth(r.Context(), sessionFrom(r.Context()).IDHash, s.d.Now())
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// ssoFailed registra a falha e volta com um aviso genérico. O motivo fica só no evento.
func (s *Server) ssoFailed(w http.ResponseWriter, r *http.Request, event string, actor *int64, reason, code, target string) {
	detail := map[string]string{"provider": "microsoft", "reason": reason}
	p := principal(r)
	root := p != nil && p.BreakGlass // o root testa a configuração
	if code != "" {
		detail["code"] = code
	}
	if err := s.d.Audit.Record(r.Context(), audit.Event{ActorID: actor, BreakGlass: root, Type: event, Result: audit.Failure, Detail: detail}); err != nil {
		s.internal(w, r, err)
		return
	}
	markRoot(w, audit.Failure, reason)
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// ssoError trata a falha vinda do pacote sso. Erro inesperado vira erro interno.
func (s *Server) ssoError(w http.ResponseWriter, r *http.Request, err error, event string, actor *int64, back func(string) string) {
	var e *oidc.Error
	if !errors.As(err, &e) {
		s.internal(w, r, err)
		return
	}
	s.ssoFailed(w, r, event, actor, e.Reason, e.Code, back(e.Reason))
}

// ssoNotice separa "fora do ar" e "desligado" das outras falhas.
func ssoNotice(reason string) string {
	switch reason {
	case oidc.ReasonUnavailable:
		return "sso_down"
	case sso.ReasonOff:
		return "sso_off"
	}
	return "sso_failed"
}
