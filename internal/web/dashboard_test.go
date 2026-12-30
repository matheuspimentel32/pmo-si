package web

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"pmo-si/internal/audit"
	"pmo-si/internal/project"
)

func (m *memProjects) ActivityReport(context.Context, project.Actor) ([]project.MyActivity, error) {
	return []project.MyActivity{{Activity: project.Activity{Title: "=1+1", AssigneeName: "Ana; Prado", Due: mineDay(1),
		Status: project.ActivityTodo, Weight: 3}, ProjectTitle: "@projeto", ProjectStatus: project.StatusInProgress}}, nil
}

func sampleDashboard() dashboardData {
	var items []project.Project
	for i := range 10 {
		items = append(items, project.Project{ID: int64(i + 1), Status: project.StatusInProgress, Due: mineDay(20 + i)})
	}
	hs := map[int64]project.Health{}
	for i, p := range items {
		hs[p.ID] = project.Health{Level: project.HealthLevels[i%4], Reasons: []project.HealthReason{{Key: project.ReasonLate, Count: 1}}}
	}
	items = append(items, project.Project{ID: 20, Status: project.StatusBlocked}, project.Project{ID: 21, Status: project.StatusDone},
		project.Project{ID: 22, Status: project.StatusPending}, project.Project{ID: 23, Status: project.StatusAcceptance})
	return buildDashboard(items, hs, mineDay(21))
}

func TestBuildDashboard(t *testing.T) {
	d := sampleDashboard()
	want := map[string]int{"red": 3, "stalled": 3, "yellow": 2, "green": 2, "paused": 0, "blocked": 1, "pending_approval": 1, "pending_acceptance": 1}
	for _, tl := range d.Tiles {
		if tl.Count != want[tl.Key] {
			t.Errorf("%s: %d, esperado %d", tl.Key, tl.Count, want[tl.Key])
		}
	}
	if len(d.Tiles) != len(want) || len(d.Attention) != 9 || d.Attention[0].Health.Level != project.HealthRed || d.Attention[8].ID != 20 {
		t.Errorf("atenção: %+v", d.Attention)
	}
	if len(d.Soon) != 9 { // o que venceu ontem não é "próximo prazo"
		t.Errorf("próximos prazos: %d", len(d.Soon))
	}
	if rows, more := cut(d.Attention, 8); len(rows) != 8 || more != 1 {
		t.Errorf("corte: %d e %d", len(rows), more)
	}
}

func TestDashboardAndTV(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	_, body := get(t, c, e.srv.URL+"/painel")
	wantAll(t, body, "Prazo final vencido", `href="/projetos?health=red"`, `action="/painel/tv"`, `class="sidebar"`)
	if strings.Contains(body, "http-equiv") {
		t.Error("só a TV se atualiza sozinha")
	}
	_, body = get(t, c, e.srv.URL+"/painel/tv")
	wantAll(t, body, `http-equiv="refresh" content="60"`, `class="tv"`, "Em risco", `class="lang"`, `href="/painel"`)
	for _, no := range []string{`class="sidebar"`, "Prazo final vencido", "Atividades atrasadas", `href="/projetos/5"`} {
		if strings.Contains(body, no) {
			t.Errorf("TV não deveria ter %q", no)
		}
	}
	e.login(t, c, "root@pmo-si.invalid")
	if _, body = get(t, c, e.srv.URL+"/painel/tv"); strings.Contains(body, "http-equiv") {
		t.Error("com o root a TV não se atualiza sozinha (S2)")
	}
}

func TestDashboardAndCSVRequirePermission(t *testing.T) {
	e := newEnv(t)
	e.users.perms[3] = nil
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	for _, path := range []string{"/painel", "/painel/tv", "/relatorios/projetos.csv", "/relatorios/atividades.csv"} {
		if code, _ := get(t, c, e.srv.URL+path); code != http.StatusForbidden {
			t.Errorf("%s sem permissão: %d", path, code)
		}
	}
}

func TestSafeCell(t *testing.T) {
	for in, want := range map[string]string{"": "", "Projeto": "Projeto", "=1+1": "'=1+1", "+x": "'+x", "-x": "'-x", "@x": "'@x", "\tx": "'\tx", "a=b": "a=b"} {
		if got := safeCell(in); got != want {
			t.Errorf("safeCell(%q) = %q", in, got)
		}
	}
}

func TestCSVReports(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "fabio.lins@example.com")
	code, body := get(t, c, e.srv.URL+"/relatorios/atividades.csv")
	if code != http.StatusOK || !strings.HasPrefix(body, "\ufeffProjeto;") {
		t.Fatalf("atividades: %d %q", code, body)
	}
	wantAll(t, body, `'@projeto;Em andamento;'=1+1;"Ana; Prado";01/12/2026;A fazer;Sim;3`)
	_, body = get(t, c, e.srv.URL+"/relatorios/projetos.csv?status=in_progress&health=red&owner=3")
	wantAll(t, body, "Em andamento;Em risco;", ";31/03/2027;12;;Aberto\r\n")
	if f := e.proj.lastFilter; f.Status != "in_progress" || f.OwnerID != 3 {
		t.Errorf("o CSV usa os filtros da lista: %+v", f)
	}
	if strings.Contains(body, "Aguardando") {
		t.Error("filtro de saúde também vale no CSV")
	}
	n := 0
	for _, ev := range e.audit.events {
		if ev.Type == audit.ReportExport && ev.Detail["rows"] == "1" {
			n++
		}
	}
	if n != 2 {
		t.Errorf("eventos de download: %d", n)
	}
}

func TestCSVLinkKeepsFilters(t *testing.T) {
	d := projectListData{Archived: true, Status: "done", OwnerID: 3}
	if got := csvLink(d); got != "/relatorios/projetos.csv?archived=1&owner=3&status=done" {
		t.Error(got)
	}
	if got := csvLink(projectListData{}); got != "/relatorios/projetos.csv" {
		t.Error(got)
	}
}
