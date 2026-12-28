package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"pmo-si/internal/notify"
	"pmo-si/internal/project"
)

type memNotify struct {
	prefs map[int64]notify.Prefs
	asked []int64
}

func (m *memNotify) Messages(_ context.Context, _ project.Actor, userID int64, _ int) ([]notify.Message, error) {
	m.asked = append(m.asked, userID)
	return sampleMessages(), nil
}
func (m *memNotify) GetPrefs(_ context.Context, id int64) (notify.Prefs, error) {
	return m.prefs[id], nil
}
func (m *memNotify) SetPrefs(_ context.Context, id int64, p notify.Prefs) error {
	m.prefs[id] = p
	return nil
}

// sampleMessages usa todos os tipos e eventos: o teste de tradução confere cada um nos dois idiomas.
func sampleMessages() []notify.Message {
	var out []notify.Message
	for _, lang := range []string{LangPT, LangEN} {
		for kind, events := range map[string][]string{
			notify.KindApproval: {"approval"}, notify.KindUnblocked: {"unblocked"},
			notify.KindDaily:  {"no_approver", "overdue", "due_soon", "assigned", "decision_approve", "decision_reject", "decision_cancel", "decision_return", "approver_assigned", "reopened", "stalled", "comment"},
			notify.KindWeekly: {"health_red", "health_stalled", "health_yellow", "health_green", "status_paused", "status_blocked", "status_pending_approval"},
			notify.KindTeam:   {"team_approve", "team_block", "team_complete", "team_reopen", "team_cancel"}} {
			m := notify.Message{Channel: "email", Recipient: "Ana <b>", Kind: kind, Lang: lang}
			for _, ev := range events {
				m.Items = append(m.Items, notify.Item{Event: ev, ProjectID: 5, ActivityID: 21, Project: "Proj <i>", Activity: "Ativ"}, notify.Item{Event: ev, Count: 2})
			}
			out = append(out, m)
		}
	}
	return out
}

func TestMyAlertsAndPrefs(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	_, body := get(t, c, e.srv.URL+"/alertas?user=1")
	wantAll(t, body, "Modo de simulação", "Proj &lt;i&gt;", "Daily summary", "Resumo diário")
	if strings.Contains(body, "Resumo semanal de todos") {
		t.Error("resumo semanal só para quem aprova")
	}
	if len(e.alerts.asked) != 1 || e.alerts.asked[0] != 3 {
		t.Errorf("só os alertas do usuário da sessão: %v", e.alerts.asked)
	}
	post(t, c, e.srv.URL+"/alertas", url.Values{"csrf": {tok}, "daily": {"1"}, "lang": {"en-US"}, "user_id": {"1"}})
	if p := e.alerts.prefs[3]; p != (notify.Prefs{Daily: true, Lang: "en-US"}) || len(e.alerts.prefs) != 1 {
		t.Errorf("preferência: %+v", e.alerts.prefs)
	}
	if resp, _ := post(t, c, e.srv.URL+"/alertas", url.Values{"csrf": {tok}, "lang": {"xx"}}); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("idioma inválido: %d", resp.StatusCode)
	}
	if code, _ := get(t, c, e.srv.URL+"/admin/alertas"); code != http.StatusForbidden {
		t.Errorf("caixa de saída é da Administração: %d", code)
	}
	e.users.perms[6] = append(e.users.perms[6], "admin.params.manage")
	tok = e.login(t, c, "fabio.lins@example.com")
	if code, body := get(t, c, e.srv.URL+"/admin/alertas"); code != http.StatusOK || !strings.Contains(body, "Ana &lt;b&gt;") {
		t.Errorf("caixa de saída: %d", code)
	}
	reauth(t, e, c, tok)
	post(t, c, e.srv.URL+"/admin/parametros/teams", url.Values{"csrf": {tok}, "enabled": {"1"}})
	if !e.settings.teams {
		t.Error("ligar o canal da equipe")
	}
}
