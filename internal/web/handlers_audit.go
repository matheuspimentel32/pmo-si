package web

import (
	"net/http"
	"sort"
	"strconv"

	"pmo-si/internal/audit"
	"pmo-si/internal/rbac"
	"pmo-si/internal/settings"
)

// Eventos de segurança, retenção e SIEM simulado (funcionalidade 4.1, decisões do dono no G0).

const (
	eventRows = 100
	siemRows  = 50
)

type eventView struct {
	settings.Event
	Pairs []string // detalhe em "chave: valor", em ordem fixa
}

type eventsData struct {
	Items      []eventView
	Filter     settings.EventFilter
	Categories []string
	Results    []string
	Next       int64 // id para continuar; 0 = acabou
}

func (s *Server) eventsList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := settings.EventFilter{Category: q.Get("category"), Result: q.Get("result")}
	f.Before, _ = parseID(q.Get("before"))
	if !f.Valid() {
		f = settings.EventFilter{}
	}
	events, err := s.d.Settings.Events(r.Context(), f, eventRows+1)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	// Quem consulta o registro também fica registrado (acesso a dados relevantes).
	p := principal(r)
	if err := s.d.Audit.Record(r.Context(), audit.Event{ActorID: audit.ID(p.UserID), BreakGlass: p.BreakGlass,
		Type: audit.AuditView, Result: audit.Success, Detail: map[string]string{"before": strconv.FormatInt(f.Before, 10)}}); err != nil {
		s.internal(w, r, err)
		return
	}
	d := eventsData{Filter: f, Categories: settings.SIEMCategories, Results: []string{audit.Success, audit.Failure, audit.Denied}}
	if len(events) > eventRows {
		events = events[:eventRows]
		d.Next = events[eventRows-1].ID
	}
	for _, e := range events {
		v := eventView{Event: e}
		for k, val := range e.Detail {
			v.Pairs = append(v.Pairs, k+": "+val)
		}
		sort.Strings(v.Pairs)
		d.Items = append(d.Items, v)
	}
	s.render(w, r, http.StatusOK, "events", "events.title", d)
}

const siemPath = "/admin/siem"

type siemData struct {
	Notice     *notice
	SIEM       settings.SIEM
	Categories []string
	Queue      []settings.SIEMMessage
}

func (s *Server) siemForm(w http.ResponseWriter, r *http.Request) {
	s.renderSIEM(w, r, http.StatusOK, noticeFromQuery(r))
}

func (s *Server) renderSIEM(w http.ResponseWriter, r *http.Request, status int, n *notice) {
	d := siemData{Notice: n, Categories: settings.SIEMCategories}
	var err error
	if d.SIEM, err = s.d.Settings.GetSIEM(r.Context()); err == nil {
		d.Queue, err = s.d.Settings.SIEMQueue(r.Context(), siemRows)
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.render(w, r, status, "siem_queue", "siem.title", d)
}

func (s *Server) auditRoutes() {
	s.mux.Handle("GET /admin/eventos", s.authed(s.require(rbac.AdminAuditView, http.HandlerFunc(s.eventsList))))
	s.mux.Handle("GET "+siemPath, s.authed(s.require(rbac.AdminSIEM, s.RequireReauth(http.HandlerFunc(s.siemForm)))))
	s.mux.Handle("POST "+siemPath, s.authed(s.require(rbac.AdminSIEM, s.reauthPost(http.HandlerFunc(s.siemUpdate)))))
}

func (s *Server) siemUpdate(w http.ResponseWriter, r *http.Request) {
	c := settings.SIEM{Enabled: r.PostFormValue("enabled") == "1", Format: r.PostFormValue("format"), Categories: r.PostForm["category"]}
	s.paramSaved(w, r, s.d.Settings.SetSIEM(r.Context(), settingsActor(r), c), s.renderSIEM)
}

// tvEnter trava a sessão no modo TV: só o painel abre, sem tempo de inatividade, e sair pede a senha.
// A sessão do root não é travada, para não ficar aberta por muito tempo.
func (s *Server) tvEnter(w http.ResponseWriter, r *http.Request) {
	if !principal(r).BreakGlass {
		if err := s.d.Sessions.EnterTV(r.Context(), sessionFrom(r.Context()).IDHash, s.d.Now()); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	http.Redirect(w, r, tvPath, http.StatusSeeOther)
}

const tvPath = "/painel/tv"

// tvAllowed são os únicos caminhos de uma sessão travada no modo TV.
func tvAllowed(path string) bool {
	return path == tvPath || path == "/reauth" || path == "/logout" ||
		path == ssoReauth || path == ssoFinish
}
