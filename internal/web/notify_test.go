package web

import (
	"context"
	"errors"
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
	sent  int   // quantas vezes o aviso de aprovação foi pedido
	err   error // falha do aviso
}

func (m *memNotify) Approvals(context.Context) error {
	m.sent++
	return m.err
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

// deliverySamples são as situações do envio por e-mail (F15), com um motivo de cada.
var deliverySamples = [][2]string{{"failed", "rejected"}, {"retry", "unavailable"}, {"retry", "credentials"}, {"retry", "permission"}, {"retry", "sender"},
	{"retry", "throttled"}, {"skipped", "inactive"}, {"sent", ""}, {"waiting", ""}, {"screen_only", ""}}

// sampleMessages usa todos os tipos e eventos: o teste de tradução confere cada um nos dois idiomas.
func sampleMessages() []notify.Message {
	var out []notify.Message
	for _, lang := range []string{LangPT, LangEN} {
		for kind, events := range map[string][]string{
			notify.KindApproval: {"approval"}, notify.KindUnblocked: {"unblocked"},
			notify.KindDaily:  {"no_approver", "overdue", "due_soon", "assigned", "decision_approve", "decision_reject", "decision_cancel", "decision_return", "approver_assigned", "reopened", "stalled", "comment"},
			notify.KindWeekly: {"health_red", "health_stalled", "health_yellow", "health_green", "status_paused", "status_blocked", "status_pending_approval"},
			notify.KindTeam:   {"team_approve", "team_block", "team_complete", "team_acceptance_approve", "team_reopen", "team_cancel"}} {
			m := notify.Message{Channel: "email", Recipient: "Ana <b>", Kind: kind, Lang: lang}
			for _, ev := range events {
				m.Items = append(m.Items, notify.Item{Event: ev, ProjectID: 5, ActivityID: 21, Project: "Proj <i>", Activity: "Ativ"}, notify.Item{Event: ev, Count: 2})
			}
			m.Delivery, m.Reason = deliverySamples[len(out)%len(deliverySamples)][0], deliverySamples[len(out)%len(deliverySamples)][1]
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
	wantAll(t, body, "Modo de simulação", "Proj &lt;i&gt;", "<strong>Resumo diário</strong>", "Idioma do envio: English (US)", "Idioma do envio: Português (Brasil)")
	if strings.Contains(body, "Daily summary") {
		t.Error("a tela segue o idioma de quem lê, não o do envio")
	}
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

// O aviso de aprovação sai no envio e na troca de aprovador (relatório de 2026-12-29, nº 3).
func TestApproversAreAlertedAtOnce(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	send := func() string {
		t.Helper()
		resp, _ := post(t, c, e.srv.URL+"/projetos/5/enviar", url.Values{"csrf": {tok}})
		return resp.Header.Get("Location")
	}
	if send() != "/projetos/5?m=submitted" || e.alerts.sent != 1 {
		t.Errorf("enviar pela ficha: %d avisos", e.alerts.sent)
	}
	post(t, c, e.srv.URL+"/projetos/5/editar", projectForm(tok, "submit"))
	if e.alerts.sent != 2 {
		t.Errorf("salvar e enviar: %d avisos", e.alerts.sent)
	}
	post(t, c, e.srv.URL+"/projetos/5/editar", projectForm(tok, "draft"))
	e.proj.nextErr = project.ErrStatus
	send()
	if e.alerts.sent != 2 {
		t.Errorf("rascunho salvo ou envio recusado não avisa: %d", e.alerts.sent)
	}
	e.alerts.err = errors.New("banco fora do ar")
	if send() != "/projetos/5?m=submitted" {
		t.Error("a falha do aviso não desfaz o envio")
	}
}
