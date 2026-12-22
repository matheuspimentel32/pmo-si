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

func (m *memProjects) NeedsAttention(_ context.Context, userID int64) ([]project.Attention, error) {
	if userID != 3 {
		return nil, nil
	}
	return []project.Attention{
		{Project: project.Project{ID: 5, Title: "Vencido <b>", Status: project.StatusInProgress, Due: mineDay(1)}, Health: sampleHealth()},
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
	att, _ := m.NeedsAttention(context.Background(), 3)
	pend := []project.Pending{{Project: sampleProject(project.StatusPending), AsSubstitute: true}}
	return homeData{Today: mineDay(20), Pending: newBlock(items), Attention: newBlock(att), Approvals: newBlock(pend)}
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

func TestHomeApproverAndEmptyBlocks(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "ana.prado@example.com")
	_, body := get(t, c, e.srv.URL+"/")
	wantAll(t, body, `id="aprovacoes"`, `href="/aprovacoes#p5"`, "Nada atrasado nem para esta semana.", "Nenhum projeto seu em risco ou parado.")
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
