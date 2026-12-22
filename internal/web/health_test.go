package web

import (
	"context"
	"strings"
	"testing"

	"pmo-si/internal/project"
)

func sampleHealth() project.Health {
	return project.Health{Level: project.HealthRed, HasPlan: true, Planned: 60, Done: 25,
		Reasons: []project.HealthReason{{Key: project.ReasonOverdue}, {Key: project.ReasonLate, Count: 2}, {Key: project.ReasonStalled},
			{Key: project.ReasonBehind}, {Key: project.ReasonSoon, Count: 1}}}
}

// Healths: todo projeto em andamento está em risco.
func (m *memProjects) Healths(_ context.Context, ps []project.Project) (map[int64]project.Health, error) {
	out := map[int64]project.Health{}
	for _, p := range ps {
		if p.Status == project.StatusInProgress {
			out[p.ID] = sampleHealth()
		}
	}
	return out, nil
}

func TestHealthOnProjectView(t *testing.T) {
	e, c, _ := planEnv(t, "fabio.lins@example.com")
	_, body := get(t, c, e.srv.URL+"/projetos/5")
	wantAll(t, body, "Saúde", "Em risco", "Prazo final vencido", "Atividades atrasadas: 2", "Realizado: 25% · Planejado: 60%")
	e.proj.status = project.StatusPaused
	if _, body = get(t, c, e.srv.URL+"/projetos/5"); strings.Contains(body, "Saúde") {
		t.Error("projeto pausado não tem saúde (D2 = A)")
	}
}

func TestHealthRowsFilter(t *testing.T) {
	items := []project.Project{{ID: 1}, {ID: 2}, {ID: 3}}
	hs := map[int64]project.Health{1: {Level: project.HealthRed}, 2: {Level: project.HealthGreen}}
	if n := len(healthRows(items, hs, "")); n != 3 {
		t.Errorf("sem filtro: %d", n)
	}
	if got := healthRows(items, hs, project.HealthGreen); len(got) != 1 || got[0].ID != 2 {
		t.Errorf("filtro verde: %+v", got)
	}
}

func TestHealthFilterOnList(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "fabio.lins@example.com")
	_, body := get(t, c, e.srv.URL+"/projetos?health=red")
	wantAll(t, body, `<option value="red" selected>`, `href="/projetos/5"`)
	if _, body = get(t, c, e.srv.URL+"/projetos?health=green"); strings.Contains(body, `href="/projetos/5"`) {
		t.Error("filtro verde não mostra projeto em risco")
	}
	if _, body = get(t, c, e.srv.URL+"/projetos?health=xx"); !strings.Contains(body, `href="/projetos/5"`) {
		t.Error("valor inválido vale como todas")
	}
	if _, body = get(t, c, e.srv.URL+"/arquivados?health=red"); strings.Contains(body, `name="health"`) || !strings.Contains(body, `href="/projetos/5"`) {
		t.Error("arquivados ignora a saúde")
	}
}
