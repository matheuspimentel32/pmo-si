package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/project"
)

// O relógio dos testes marca domingo, 2026-12-20: a semana termina nesse dia.

func mineDay(day int) time.Time { return time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC) }

func (m *memProjects) MyActivities(_ context.Context, userID int64) ([]project.MyActivity, error) {
	m.mu.Lock()
	m.mineUsers = append(m.mineUsers, userID)
	m.mu.Unlock()
	if userID != 3 {
		return nil, nil
	}
	item := func(title string, day int, projStatus string) project.MyActivity {
		return project.MyActivity{Activity: project.Activity{ID: 21, Title: title, Due: mineDay(day), Status: project.ActivityBlocked},
			ProjectID: 5, ProjectTitle: "Revisão <i>", ProjectStatus: projStatus}
	}
	return []project.MyActivity{item("Atrasada <b>1", 1, project.StatusInProgress), item("Atrasada 2", 2, project.StatusPaused),
		item("Atrasada 3", 3, project.StatusInProgress), item("Atrasada 4", 4, project.StatusInProgress),
		item("Vence hoje", 20, project.StatusInProgress), item("Sexta linha", 20, project.StatusInProgress),
		item("Vence amanhã", 21, project.StatusInProgress)}, nil
}

func (m *memProjects) RecentSnapshots(context.Context, []int64) (map[int64][]project.Snapshot, error) {
	return map[int64][]project.Snapshot{5: sampleSnapshots()}, nil
}

func (m *memProjects) MyProjects(_ context.Context, a project.Actor) ([]project.MyProject, error) {
	if a.ID != 3 {
		return nil, nil
	}
	return []project.MyProject{
		{Project: project.Project{ID: 5, Title: "Vencido <b>", Status: project.StatusInProgress, Due: mineDay(1)}, Health: sampleHealth(), Done: 1, Total: 4, NextTitle: "Listar <i>", NextDue: mineDay(2)},
		{Project: project.Project{ID: 6, Title: "Em pausa", Status: project.StatusPaused, Due: mineDay(30)}}}, nil
}

func sampleMine() mineData {
	m := &memProjects{}
	items, _ := m.MyActivities(context.Background(), 3)
	a := project.GroupByDue(items, mineDay(20))
	return mineData{Today: mineDay(20), Groups: []mineGroup{{"late", a.Late}, {"week", nil}, {"later", a.Later}}}
}

func sampleHome() homeData {
	m := &memProjects{}
	items, _ := m.MyActivities(context.Background(), 3)
	list, _ := m.MyProjects(context.Background(), project.Actor{ID: 3})
	mine := block[homeProject]{Total: 2, Items: []homeProject{{list[0], buildChart(sampleSnapshots(), burnup), true}, {MyProject: list[1], Chart: chartData{Kind: noPlan}}}}
	pend := []homeApproval{{Project: sampleProject(project.StatusPending), Kind: "start", Anchor: "p5", AsSubstitute: true},
		{Project: sampleProject(project.StatusInProgress), Kind: "dues", Anchor: "r8", AsNamed: true}}
	return homeData{Today: mineDay(20), Pending: newBlock(items), Projects: mine, Approvals: newBlock(pend)}
}

func wantAll(t *testing.T, body string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(body, w) {
			t.Errorf("tela sem %q", w)
		}
	}
}

func TestMyItemsGroups(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	code, body := get(t, c, e.srv.URL+"/meus-itens?user=1") // id na URL não muda nada
	if code != http.StatusOK {
		t.Fatalf("GET /meus-itens: %d", code)
	}
	wantAll(t, body, "Atrasada &lt;b&gt;1", "Revisão &lt;i&gt;", `href="/projetos/5#etapas"`, "Projeto: Pausado",
		"Bloqueada", `aria-current="page">Meus itens`)
	late, week, later := strings.Index(body, `id="late"`), strings.Index(body, `id="week"`), strings.Index(body, `id="later"`)
	today, tomorrow := strings.Index(body, "Vence hoje"), strings.Index(body, "Vence amanhã")
	if !(late < week && week < today && today < later && later < tomorrow) {
		t.Error("atividades fora do grupo certo")
	}
	for _, id := range e.proj.mineUsers {
		if id != 3 {
			t.Errorf("leu atividades do usuário %d", id)
		}
	}
}

func TestHomeBlocks(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	_, body := get(t, c, e.srv.URL+"/")
	wantAll(t, body, `Minhas pendências <span class="badge">6</span>`, "Vence hoje", "Vencido &lt;b&gt;", "Em risco", "Prazo final vencido",
		"Atividades atrasadas: 2", "Pausado")
	if strings.Contains(body, "Sexta linha") || strings.Contains(body, "Vence amanhã") {
		t.Error("o bloco mostra só 5 linhas, sem as de depois")
	}
	if strings.Contains(body, `id="aprovacoes"`) {
		t.Error("aprovações só para quem tem project.approve")
	}
}

// TestHomeProjects: uma linha por projeto; ao expandir, o resumo e o gráfico, e o endereço troca o gráfico.
func TestHomeProjects(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	_, body := get(t, c, e.srv.URL+"/")
	wantAll(t, body, `Meus projetos <span class="badge">2</span>`, `<details class="mine" id="projeto-5">`, "1/4", "Listar &lt;i&gt; · 02/12/2026",
		`href="/?projeto=5&amp;grafico=burndown#projeto-5"`, `line-done`, `href="/projetos/5"`)
	if strings.Count(body, `<svg class="chart"`) != 1 {
		t.Error("projeto sem retrato não tem gráfico")
	}
	_, body = get(t, c, e.srv.URL+"/?projeto=5&grafico=burndown")
	wantAll(t, body, `<details class="mine" id="projeto-5" open>`, `line-left`, `href="/?projeto=5#projeto-5"`)
	if code, _ := get(t, c, e.srv.URL+"/?projeto=x&grafico=y"); code != http.StatusOK {
		t.Errorf("parâmetro inválido: %d", code)
	}
}

func TestHomeApproverAndEmptyBlocks(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "ana.prado@example.com")
	_, body := get(t, c, e.srv.URL+"/")
	wantAll(t, body, `id="aprovacoes"`, `href="/aprovacoes#p5"`, "Nenhuma pendência atrasada ou para esta semana.", "Você ainda não participa de nenhum projeto.")
}

func TestMineWithoutProjectView(t *testing.T) {
	e := newEnv(t)
	e.users.perms[3] = nil
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	for _, path := range []string{"/", "/meus-itens"} {
		code, body := get(t, c, e.srv.URL+path)
		if code != http.StatusOK || strings.Contains(body, "Atrasada") && strings.Contains(body, "Revisão") {
			t.Errorf("%s sem project.view: %d", path, code)
		}
	}
	if len(e.proj.mineUsers) != 0 {
		t.Error("sem project.view nada é lido")
	}
}

func TestMyItemsRequiresLogin(t *testing.T) {
	e := newEnv(t)
	if code, _ := get(t, e.client(t), e.srv.URL+"/meus-itens"); code != http.StatusSeeOther {
		t.Errorf("sem login: %d", code)
	}
}
