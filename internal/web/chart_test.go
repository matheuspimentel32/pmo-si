package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"pmo-si/internal/project"
	"pmo-si/internal/settings"
)

func sampleSnapshots() []project.Snapshot {
	return []project.Snapshot{{Day: mineDay(1), Total: 10, Planned: 2, Done: 1}, {Day: mineDay(3), Total: 10, Planned: 5, Done: 2},
		{Day: mineDay(11), Total: 12, Planned: 8, Done: 9}}
}

func (m *memProjects) Snapshots(context.Context, int64) ([]project.Snapshot, error) {
	return sampleSnapshots(), nil
}

// memSettings é o armazenamento falso dos parâmetros.
type memSettings struct {
	mu     sync.Mutex
	health settings.Health
	teams  bool
	jira   string
	saved  settings.Template
	saveEr error
	siem   settings.SIEM
	filter settings.EventFilter
	writes int
}

func newMemSettings() *memSettings {
	return &memSettings{health: settings.Health{StalledDays: 7, Tolerance: 10, SoonDays: 2}}
}

func (m *memSettings) GetHealth(context.Context) (settings.Health, error) { return m.health, nil }
func (m *memSettings) SetHealth(_ context.Context, _ settings.Actor, h settings.Health) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !h.Valid() {
		return settings.ErrInvalid
	}
	m.health = h
	m.writes++
	return nil
}

func (m *memSettings) GetTeams(context.Context) (bool, error) { return m.teams, nil }
func (m *memSettings) SetTeams(_ context.Context, _ settings.Actor, on bool) error {
	m.teams = on
	return nil
}

func TestBuildChart(t *testing.T) {
	c := buildChart(sampleSnapshots(), burnup)
	if len(c.Lines) != 3 || c.Lines[0].Last != 12 || c.Lines[1].Last != 8 || c.Lines[2].Last != 9 {
		t.Fatalf("linhas: %+v", c.Lines)
	}
	// Dias sem foto continuam proporcionais: 2 de 10 dias = 20% da largura.
	if want := "M44.0 "; !strings.HasPrefix(c.Lines[0].Path, want) || c.Lines[2].Dots[1].X != "176.8" {
		t.Errorf("eixo do tempo: %s %s", c.Lines[0].Path, c.Lines[2].Dots[1].X)
	}
	if last := c.Grid[len(c.Grid)-1]; c.Grid[0].Label != 0 || last.Label < 12 || last.Y != "12.0" {
		t.Errorf("escala: %+v", c.Grid)
	}
	d := buildChart(sampleSnapshots(), burndown)
	if len(d.Lines) != 2 || d.Lines[0].Last != 4 || d.Lines[1].Last != 3 {
		t.Errorf("o que falta: %+v", d.Lines)
	}
	if buildChart(nil, burnup).Kind != noPlan || buildChart([]project.Snapshot{{Day: mineDay(1)}}, burnup).Kind != noPlan {
		t.Error("sem fotos ou sem atividades não há gráfico")
	}
	if one := buildChart(sampleSnapshots()[:1], burnup); strings.Contains(one.Lines[0].Path, "NaN") {
		t.Error("um dia só não pode dividir por zero")
	}
}

func TestNiceStep(t *testing.T) {
	for in, want := range map[int]int{1: 1, 4: 1, 5: 2, 9: 5, 30: 10, 100: 50, 5000: 2000} {
		if got := niceStep(in); got != want {
			t.Errorf("niceStep(%d) = %d, esperado %d", in, got, want)
		}
	}
}

func TestChartOnProjectView(t *testing.T) {
	e, c, _ := planEnv(t, "fabio.lins@example.com")
	_, body := get(t, c, e.srv.URL+"/projetos/5")
	wantAll(t, body, `id="andamento"`, "line-done", "Realizado: <strong>9</strong>", "?grafico=burndown")
	_, body = get(t, c, e.srv.URL+"/projetos/5?grafico=burndown")
	wantAll(t, body, "Falta fazer: <strong>3</strong>")
}

// reauth confirma a senha da sessão, como a tela /reauth.
func reauth(t *testing.T, e *env, c *http.Client, tok string) {
	t.Helper()
	if resp, _ := post(t, c, e.srv.URL+"/reauth", url.Values{"csrf": {tok}, "password": {testPW}, "next": {"/"}}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("reautenticação: %d", resp.StatusCode)
	}
}

func TestParamsNeedPermissionAndReauth(t *testing.T) {
	e := newEnv(t)
	e.users.perms[6] = append(e.users.perms[6], "admin.params.manage")
	c := e.client(t)
	tok := e.login(t, c, "fabio.lins@example.com")
	form := url.Values{"csrf": {tok}, "stalled_days": {"10"}, "tolerance": {"5"}, "soon_days": {"3"}}
	if resp, _ := post(t, c, e.srv.URL+"/admin/parametros/saude", form); resp.StatusCode != http.StatusSeeOther || e.settings.writes != 0 {
		t.Fatalf("sem reautenticação não grava: %d", resp.StatusCode)
	}
	reauth(t, e, c, tok)
	if code, body := get(t, c, e.srv.URL+"/admin/parametros/saude"); code != http.StatusOK || !strings.Contains(body, `name="stalled_days"`) {
		t.Fatalf("tela: %d", code)
	}
	post(t, c, e.srv.URL+"/admin/parametros/saude", form)
	if e.settings.health != (settings.Health{StalledDays: 10, Tolerance: 5, SoonDays: 3}) {
		t.Errorf("não gravou: %+v", e.settings.health)
	}
	form.Set("stalled_days", "abc")
	if resp, _ := post(t, c, e.srv.URL+"/admin/parametros/saude", form); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("valor inválido: %d", resp.StatusCode)
	}
	tok = e.login(t, c, "carla.nunes@example.com")
	form.Set("csrf", tok)
	if resp, _ := post(t, c, e.srv.URL+"/admin/parametros/saude", form); resp.StatusCode != http.StatusForbidden {
		t.Errorf("sem permissão: %d", resp.StatusCode)
	}
}
