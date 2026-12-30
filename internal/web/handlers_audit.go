package web

import (
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
	"pmo-si/internal/settings"
)

// Trilha de auditoria (8.2, OWASP Logging Cheat Sheet) e SIEM simulado (4.1).

const (
	auditPath    = "/admin/eventos"
	eventRows    = 100
	auditCSVRows = 10000
	siemRows     = 50
)

// labelled é um campo do evento com o nome já traduzido.
type labelled struct{ Label, Value string }

type eventView struct {
	settings.Event
	What   string // descrição do tipo no idioma da pessoa
	Fields []labelled
}

type eventsData struct {
	Items      []eventView
	Filter     settings.EventFilter
	From, To   string // como digitados, para devolver ao formulário
	IP         string
	Actors     []settings.EventActor
	Categories []string
	Results    []string
	Severities []string
	Invalid    bool // algum filtro foi recusado: a lista vem vazia
	Next, CSV  string
}

// eventFilter lê os filtros da tela. ok = false quando algum não vale.
func eventFilter(q url.Values) (settings.EventFilter, bool) {
	f := settings.EventFilter{Category: q.Get("category"), Result: q.Get("result"), Severity: q.Get("severity"), RequestID: q.Get("request"),
		RootOnly: q.Get("root") == "1"}
	ok := q.Get("root") == "" || f.RootOnly
	id := func(name string) int64 {
		v := q.Get(name)
		n, valid := parseID(v)
		ok = ok && (v == "" || valid)
		return n
	}
	day := func(name string) time.Time {
		v := q.Get(name)
		if v == "" {
			return time.Time{}
		}
		d, err := time.ParseInLocation("2006-01-02", v, project.Zone)
		ok = ok && err == nil
		return d
	}
	f.ActorID, f.Before, f.From = id("actor"), id("before"), day("from")
	if to := day("to"); !to.IsZero() {
		f.Until = to.AddDate(0, 0, 1) // o último dia entra inteiro
	}
	if v := strings.TrimSpace(q.Get("ip")); v != "" {
		ip, err := netip.ParseAddr(v)
		f.IP, ok = ip.Unmap().WithZone(""), ok && err == nil
	}
	return f, ok && f.Valid()
}

// filterQuery devolve só os filtros conhecidos e preenchidos, para os links da tela.
func filterQuery(q url.Values, before int64) string {
	out := url.Values{}
	for _, k := range []string{"category", "result", "severity", "actor", "from", "to", "ip", "request", "root"} {
		if v := q.Get(k); v != "" {
			out.Set(k, v)
		}
	}
	if before > 0 {
		out.Set("before", strconv.FormatInt(before, 10))
	}
	if len(out) == 0 {
		return ""
	}
	return "?" + out.Encode()
}

// recordAudit registra quem consultou ou exportou os registros. Sem o evento, a pessoa não recebe os dados.
func (s *Server) recordAudit(w http.ResponseWriter, r *http.Request, typ string, detail map[string]string) bool {
	p := principal(r)
	err := s.d.Audit.Record(r.Context(), audit.Event{ActorID: audit.ID(p.UserID), BreakGlass: p.BreakGlass,
		Type: typ, Result: audit.Success, Detail: detail})
	if err != nil {
		s.internal(w, r, err)
	}
	return err == nil
}

// auditDetail anota quais filtros foram usados.
func auditDetail(r *http.Request, rows int) map[string]string {
	filters := strings.TrimPrefix(filterQuery(r.URL.Query(), 0), "?")
	return map[string]string{"filters": filters[:min(len(filters), 300)], "rows": strconv.Itoa(rows)}
}

func (s *Server) eventsList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, ok := eventFilter(q)
	d := eventsData{Filter: f, From: q.Get("from"), To: q.Get("to"), IP: q.Get("ip"), Invalid: !ok, Categories: settings.SIEMCategories,
		Severities: settings.Severities, Results: []string{audit.Success, audit.Failure, audit.Denied}}
	var events []settings.Event
	var err error
	if d.Actors, err = s.d.Settings.EventActors(r.Context()); err == nil && ok {
		events, err = s.d.Settings.Events(r.Context(), f, eventRows+1)
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if len(events) > eventRows {
		events = events[:eventRows]
		d.Next = auditPath + filterQuery(q, events[eventRows-1].ID)
	}
	if !s.recordAudit(w, r, audit.AuditView, auditDetail(r, len(events))) {
		return
	}
	d.CSV = auditPath + ".csv" + filterQuery(q, 0)
	lang := PickLang(r)
	for _, e := range events {
		d.Items = append(d.Items, s.eventView(lang, e))
	}
	s.render(w, r, http.StatusOK, "events", "events.title", d)
}

// label traduz um código. Sem tradução, mostra o próprio código: o registro nunca some da tela.
func (s *Server) label(lang, prefix, code string) string {
	if v := s.r.dicts.T(lang, prefix+code); v != prefix+code {
		return v
	}
	return code
}

func (s *Server) eventView(lang string, e settings.Event) eventView {
	v := eventView{Event: e, What: s.label(lang, "event.", e.Type)}
	keys := make([]string, 0, len(e.Detail))
	for k := range e.Detail {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v.Fields = append(v.Fields, labelled{s.label(lang, "events.d.", k), e.Detail[k]})
	}
	return v
}

// eventsCSV exporta os registros com os mesmos filtros da tela, dos mais novos aos mais antigos.
func (s *Server) eventsCSV(w http.ResponseWriter, r *http.Request) {
	f, ok := eventFilter(r.URL.Query())
	if !ok {
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	events, err := s.d.Settings.Events(r.Context(), f, auditCSVRows+1)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	limited := len(events) > auditCSVRows
	if limited {
		events = events[:auditCSVRows]
	}
	lang := PickLang(r)
	rows := make([][]string, 0, len(events))
	for _, e := range events {
		v := s.eventView(lang, e)
		var detail []string
		for _, p := range v.Fields {
			detail = append(detail, p.Label+": "+p.Value)
		}
		rows = append(rows, []string{strconv.FormatInt(e.ID, 10), e.At.In(project.Zone).Format(time.RFC3339),
			s.r.dicts.T(lang, "events.severity."+e.Severity), e.Type, v.What, safeCell(e.Actor), s.yes(lang, e.BreakGlass),
			s.r.dicts.T(lang, "events.result."+e.Result), e.SourceIP, e.Method, safeCell(e.Path), safeCell(e.UserAgent), e.RequestID,
			safeCell(strings.Join(detail, "; "))})
	}
	s.writeCSV(w, r, "auditoria", []string{"events.id", "events.when", "events.severity", "events.code", "events.what", "events.who", "events.root",
		"events.result", "events.ip", "events.method", "events.path", "events.agent", "events.request", "events.detail"}, rows, limited,
		audit.Event{Type: audit.AuditExport, Detail: auditDetail(r, len(rows))})
}

func (s *Server) yes(lang string, v bool) string {
	if v {
		return s.r.dicts.T(lang, "report.yes")
	}
	return ""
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
	// A fila repete os eventos: quem a abre também consultou os registros.
	if !s.recordAudit(w, r, audit.AuditView, map[string]string{"screen": "siem", "rows": strconv.Itoa(len(d.Queue))}) {
		return
	}
	s.render(w, r, status, "siem_queue", "siem.title", d)
}

func (s *Server) auditRoutes() {
	s.mux.Handle("GET "+auditPath, s.authed(s.require(rbac.AdminAuditView, http.HandlerFunc(s.eventsList))))
	s.mux.Handle("GET "+auditPath+".csv", s.authed(s.require(rbac.AdminAuditView, s.RequireReauth(http.HandlerFunc(s.eventsCSV)))))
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
