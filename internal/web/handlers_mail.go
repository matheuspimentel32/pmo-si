package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"pmo-si/internal/audit"
	"pmo-si/internal/identity"
	"pmo-si/internal/mail"
	"pmo-si/internal/rbac"
	"pmo-si/internal/settings"
)

// Tela "Envio de e-mail" (F15), com a senha de novo. O client secret só entra: nenhuma tela o mostra.

const mailPath = "/admin/email"

// Mail é o que a tela precisa do envio de e-mail.
type Mail interface {
	Status(ctx context.Context) (mail.Status, error)
	Save(ctx context.Context, a settings.Actor, in mail.Input) (map[string]string, error)
	Test(ctx context.Context, a settings.Actor, msg mail.Message) error
	SetEnabled(ctx context.Context, a settings.Actor, on bool) error
}

type mailConfigData struct {
	Notice *notice
	Status mail.Status
	Form   mail.Input
	Errors map[string]string
	TestTo string
}

var mailNotices = map[string]notice{
	"saved":    {"warn", "mailcfg.saved"},
	"nochange": {"ok", "identity.ok.nochange"},
	"tested":   {"ok", "mailcfg.tested"},
	"on":       {"ok", "mailcfg.on"},
	"off":      {"warn", "mailcfg.off"},
	"untested": {"error", "mailcfg.err.untested"},
	"to":       {"error", "mailcfg.err.to"},
	"changed":  {"error", "ssocfg.test.changed"},
	// Motivos de internal/mail.
	mail.ReasonUnavailable: {"error", "notify.reason.unavailable"},
	mail.ReasonCredentials: {"error", "notify.reason.credentials"},
	mail.ReasonPermission:  {"error", "notify.reason.permission"},
	mail.ReasonSender:      {"error", "notify.reason.sender"},
	mail.ReasonThrottled:   {"error", "notify.reason.throttled"},
	mail.ReasonRejected:    {"error", "notify.reason.rejected"},
}

func (s *Server) mailRoutes() {
	if s.d.Mail == nil {
		return
	}
	s.mux.Handle("GET "+mailPath, s.authed(s.require(rbac.AdminParamsManage, s.RequireReauth(http.HandlerFunc(s.mailForm)))))
	for path, h := range map[string]http.HandlerFunc{mailPath: s.mailSave, mailPath + "/testar": s.mailTest, mailPath + "/ligar": s.mailSwitch} {
		s.mux.Handle("POST "+path, s.authed(s.require(rbac.AdminParamsManage, s.reauthPost(h))))
	}
}

// mailStatus lê a situação; sem o envio montado, é como desligado.
func (s *Server) mailStatus(r *http.Request) (mail.Status, error) {
	if s.d.Mail == nil {
		return mail.Status{}, nil
	}
	return s.d.Mail.Status(r.Context())
}

func (s *Server) mailForm(w http.ResponseWriter, r *http.Request) {
	st, err := s.d.Mail.Status(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	d := mailConfigData{Status: st, Form: mail.Input{PublicURL: st.PublicURL, TenantID: st.TenantID, ClientID: st.ClientID, Sender: st.Sender}}
	if st.ExpiresOn != nil {
		d.Form.ExpiresOn = st.ExpiresOn.Format("2006-01-02")
	}
	if n, ok := mailNotices[r.URL.Query().Get("m")]; ok {
		d.Notice = &n
	}
	s.renderMailConfig(w, r, http.StatusOK, d)
}

func (s *Server) renderMailConfig(w http.ResponseWriter, r *http.Request, status int, d mailConfigData) {
	d.Form.Secret = "" // nunca volta para a tela
	if p := principal(r); !p.BreakGlass {
		u, _, err := s.d.Users.ByID(r.Context(), p.UserID)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		d.TestTo = u.Email
	}
	s.render(w, r, status, "admin_mail", "mailcfg.title", d)
}

func (s *Server) mailSave(w http.ResponseWriter, r *http.Request) {
	in := mail.Input{PublicURL: r.PostFormValue("public_url"), TenantID: r.PostFormValue("tenant_id"), ClientID: r.PostFormValue("client_id"),
		Sender: r.PostFormValue("sender"), Secret: r.PostFormValue("client_secret"), ExpiresOn: r.PostFormValue("expires_on")}
	errs, err := s.d.Mail.Save(r.Context(), settingsActor(r), in)
	switch {
	case errors.Is(err, settings.ErrNoChange):
		mailRedirect(w, r, "nochange")
	case err != nil:
		s.internal(w, r, err)
	case len(errs) > 0:
		st, err := s.d.Mail.Status(r.Context())
		if err != nil {
			s.internal(w, r, err)
			return
		}
		s.renderMailConfig(w, r, http.StatusBadRequest, mailConfigData{Status: st, Form: in, Errors: errs, Notice: &notice{"error", "ssocfg.err.form"}})
	default:
		mailRedirect(w, r, "saved")
	}
}

func (s *Server) mailTest(w http.ResponseWriter, r *http.Request) {
	to := strings.TrimSpace(r.PostFormValue("to"))
	if !identity.ValidEmail(to) {
		markRoot(w, audit.Denied, "to")
		mailRedirect(w, r, "to")
		return
	}
	msg, err := testMail(s.r.dicts, PickLang(r), to)
	if err == nil {
		err = s.d.Mail.Test(r.Context(), settingsActor(r), msg)
	}
	var refused *mail.Error
	switch {
	case err == nil:
		mailRedirect(w, r, "tested")
	case errors.As(err, &refused):
		s.mailTestFailed(w, r, refused.Reason)
	case errors.Is(err, mail.ErrNotReady) || errors.Is(err, settings.ErrInvalid):
		s.mailTestFailed(w, r, "changed")
	default:
		s.internal(w, r, err)
	}
}

// mailTestFailed registra o teste recusado, sem o endereço.
func (s *Server) mailTestFailed(w http.ResponseWriter, r *http.Request, reason string) {
	p := principal(r)
	if err := s.d.Audit.Record(r.Context(), audit.Event{ActorID: audit.ID(p.UserID), BreakGlass: p.BreakGlass,
		Type: settings.EvMailTest, Result: audit.Failure, Detail: map[string]string{"reason": reason}}); err != nil {
		s.internal(w, r, err)
		return
	}
	markRoot(w, audit.Failure, reason)
	mailRedirect(w, r, reason)
}

func (s *Server) mailSwitch(w http.ResponseWriter, r *http.Request) {
	on, m := r.PostFormValue("enabled") == "1", "off"
	if on {
		m = "on"
	}
	err := s.d.Mail.SetEnabled(r.Context(), settingsActor(r), on)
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
	mailRedirect(w, r, m)
}

func mailRedirect(w http.ResponseWriter, r *http.Request, m string) {
	http.Redirect(w, r, mailPath+"?m="+m, http.StatusSeeOther)
}
