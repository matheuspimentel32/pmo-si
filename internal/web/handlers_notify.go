package web

import (
	"context"
	"net/http"
	"time"

	"pmo-si/internal/notify"
	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

// Alertas (funcionalidades 2.3, 3.2 e F15): caixa de saída, meus alertas e preferências.

// Notify é o que as telas de alerta precisam.
type Notify interface {
	Messages(ctx context.Context, viewer project.Actor, userID int64, limit int) ([]notify.Message, error)
	GetPrefs(ctx context.Context, userID int64) (notify.Prefs, error)
	SetPrefs(ctx context.Context, userID int64, p notify.Prefs) error
	Approvals(ctx context.Context) error
}

// alertTime limita a gravação do alerta, que não depende de a pessoa continuar com a tela aberta.
const alertTime = 5 * time.Second

// alertApprovers avisa quem decide assim que o pedido é enviado ou troca de aprovador (F11). Se falhar,
// o envio continua valendo e a varredura tenta de novo.
func (s *Server) alertApprovers(r *http.Request) {
	if s.d.Notify == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), alertTime)
	defer cancel()
	if err := s.d.Notify.Approvals(ctx); err != nil {
		s.d.Logger.Error("approval_alert_failed", "error", err.Error())
	}
}

const (
	outboxRows  = 200
	myAlertRows = 20
)

type alertsData struct {
	Notice   *notice
	Prefs    notify.Prefs
	Messages []notify.Message
	Approver bool
	MailOn   bool // os e-mails saem de verdade
}

type outboxData struct {
	Messages []notify.Message
	MailOn   bool
}

func (s *Server) notifyRoutes() {
	if s.d.Notify == nil {
		return
	}
	s.mux.Handle("GET /alertas", s.authed(http.HandlerFunc(s.myAlerts)))
	s.mux.Handle("POST /alertas", s.authed(http.HandlerFunc(s.prefsUpdate)))
	s.mux.Handle("GET /admin/alertas", s.authed(s.require(rbac.AdminParamsManage, http.HandlerFunc(s.outboxList))))
}

func (s *Server) myAlerts(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	d := alertsData{Notice: noticeFromQuery(r), Approver: p.Perms.Has(rbac.ProjectApprove)}
	var err error
	if d.Prefs, err = s.d.Notify.GetPrefs(r.Context(), p.UserID); err == nil {
		d.Messages, err = s.d.Notify.Messages(r.Context(), projectActor(r), p.UserID, myAlertRows)
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	st, err := s.mailStatus(r)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	d.MailOn = st.Active()
	s.render(w, r, http.StatusOK, "alerts", "notify.mine", d)
}

func (s *Server) prefsUpdate(w http.ResponseWriter, r *http.Request) {
	lang := r.PostFormValue("lang")
	if !validLang(lang) {
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	on := func(name string) bool { return r.PostFormValue(name) == "1" }
	p := notify.Prefs{Immediate: on("immediate"), Daily: on("daily"), Weekly: on("weekly"), Lang: lang}
	if err := s.d.Notify.SetPrefs(r.Context(), principal(r).UserID, p); err != nil {
		s.internal(w, r, err)
		return
	}
	http.Redirect(w, r, "/alertas?m=saved", http.StatusSeeOther)
}

func (s *Server) outboxList(w http.ResponseWriter, r *http.Request) {
	ms, err := s.d.Notify.Messages(r.Context(), projectActor(r), 0, outboxRows)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	st, err := s.mailStatus(r)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "outbox", "notify.outbox", outboxData{ms, st.Active()})
}
