package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"pmo-si/internal/rbac"
	"pmo-si/internal/settings"
)

// Parâmetros do sistema: uma tela por assunto, cada uma com a sua permissão.
// Toda mudança pede a senha de novo e vira evento de segurança.

// Settings é o que a tela precisa ler e gravar.
type Settings interface {
	GetHealth(ctx context.Context) (settings.Health, error)
	SetHealth(ctx context.Context, a settings.Actor, h settings.Health) error
	GetTeams(ctx context.Context) (bool, error)
	SetTeams(ctx context.Context, a settings.Actor, on bool) error
	GetJira(ctx context.Context) (string, error)
	SetJira(ctx context.Context, a settings.Actor, base string) error
	Templates(ctx context.Context, onlyActive bool) ([]settings.Template, error)
	SaveTemplate(ctx context.Context, a settings.Actor, t settings.Template) error
	GetSIEM(ctx context.Context) (settings.SIEM, error)
	SetSIEM(ctx context.Context, a settings.Actor, c settings.SIEM) error
	SIEMQueue(ctx context.Context, limit int) ([]settings.SIEMMessage, error)
	EventActors(ctx context.Context) ([]settings.EventActor, error)
	Events(ctx context.Context, f settings.EventFilter, limit int) ([]settings.Event, error)
}

type paramsData struct {
	Notice  *notice
	Section string
	Health  settings.Health
	Teams   bool
	Jira    string
}

const (
	paramsPath       = "/admin/parametros"
	healthParamsPath = paramsPath + "/saude"
	teamsParamsPath  = paramsPath + "/teams"
	jiraParamsPath   = paramsPath + "/jira"
)

// paramTitles são as telas de parâmetro e o título de cada uma.
var paramTitles = map[string]string{healthParamsPath: "params.health", teamsParamsPath: "teams.title", jiraParamsPath: "jira.title"}

func (s *Server) paramsRoutes() {
	if s.d.Settings == nil {
		return
	}
	for path, save := range map[string]http.HandlerFunc{healthParamsPath: s.healthUpdate, teamsParamsPath: s.teamsUpdate, jiraParamsPath: s.jiraUpdate} {
		s.mux.Handle("GET "+path, s.authed(s.require(rbac.AdminParamsManage, s.RequireReauth(http.HandlerFunc(s.paramsForm)))))
		s.mux.Handle("POST "+path, s.authed(s.require(rbac.AdminParamsManage, s.reauthPost(save))))
	}
	s.templateRoutes()
	s.auditRoutes()
}

func (s *Server) paramsForm(w http.ResponseWriter, r *http.Request) {
	s.renderParams(w, r, http.StatusOK, noticeFromQuery(r))
}

func (s *Server) renderParams(w http.ResponseWriter, r *http.Request, status int, n *notice) {
	d := paramsData{Notice: n, Section: r.URL.Path}
	var err error
	switch d.Section {
	case healthParamsPath:
		d.Health, err = s.d.Settings.GetHealth(r.Context())
	case teamsParamsPath:
		d.Teams, err = s.d.Settings.GetTeams(r.Context())
	case jiraParamsPath:
		d.Jira, err = s.d.Settings.GetJira(r.Context())
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.render(w, r, status, "admin_params", paramTitles[d.Section], d)
}

// paramSaved responde à gravação de qualquer parâmetro. again desenha a tela de novo no erro.
func (s *Server) paramSaved(w http.ResponseWriter, r *http.Request, err error, again func(http.ResponseWriter, *http.Request, int, *notice)) {
	switch {
	case err == nil:
		http.Redirect(w, r, r.URL.Path+"?m=saved", http.StatusSeeOther)
	case errors.Is(err, settings.ErrNoChange):
		http.Redirect(w, r, r.URL.Path+"?m=nochange", http.StatusSeeOther)
	case errors.Is(err, settings.ErrInvalid):
		again(w, r, http.StatusBadRequest, &notice{"error", "params.err.invalid"})
	default:
		s.internal(w, r, err)
	}
}

func settingsActor(r *http.Request) settings.Actor {
	p := principal(r)
	return settings.Actor{ID: p.UserID, BreakGlass: p.BreakGlass}
}

// formInt lê um inteiro do formulário. Texto inválido vira -1, que nenhum limite aceita.
func formInt(r *http.Request, name string) int {
	n, err := strconv.Atoi(r.PostFormValue(name))
	if err != nil {
		return -1
	}
	return n
}

func (s *Server) teamsUpdate(w http.ResponseWriter, r *http.Request) {
	s.paramSaved(w, r, s.d.Settings.SetTeams(r.Context(), settingsActor(r), r.PostFormValue("enabled") == "1"), s.renderParams)
}

func (s *Server) healthUpdate(w http.ResponseWriter, r *http.Request) {
	s.paramSaved(w, r, s.d.Settings.SetHealth(r.Context(), settingsActor(r), settings.Health{
		StalledDays: formInt(r, "stalled_days"), Tolerance: formInt(r, "tolerance"), SoonDays: formInt(r, "soon_days")}), s.renderParams)
}
