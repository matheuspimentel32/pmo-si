package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"pmo-si/internal/project"
)

func depList() []project.Dependency {
	return []project.Dependency{
		{ID: 31, ActivityID: 21, Kind: project.DepExternal, Target: "Fornecedor <b>", Ball: "Fornecedor <b>", State: project.DepWaiting, Version: 2},
		{ID: 32, ActivityID: 21, Kind: project.DepActivity, Target: "Pronta", ProjectID: 5, Ball: "Ana Prado", State: project.DepReady, Version: 1},
		{ID: 33, ActivityID: 21, Kind: project.DepProject, Target: "Cancelado", ProjectID: 8, Ball: "Ana Prado", State: project.DepOrphan, Version: 1}}
}

func sampleBlocked() []project.BlockedItem {
	return []project.BlockedItem{{Dependency: depList()[0], Activity: "Listar <i>", Assignee: "Ana Prado", OwnProjectID: 5, OwnProject: "Projeto"},
		{Dependency: depList()[2], Activity: "Outra", OwnProjectID: 5}}
}

func sampleDeps() depsData {
	return depsData{Project: project.Project{ID: 5, Title: "P"}, Activity: project.Activity{ID: 21, Title: "A"}, Deps: depList(), CanEdit: true, CanResolve: true,
		Notice: &notice{"error", "deps.err.cycle"}, Projects: []project.Project{{ID: 8, Title: "Outro"}}, Activities: []project.MyActivity{{ProjectTitle: "P"}}}
}

func (m *memProjects) Dependencies(context.Context, project.Actor, int64) (map[int64][]project.Dependency, error) {
	return map[int64][]project.Dependency{21: depList()}, nil
}
func (m *memProjects) Blocked(context.Context, project.Actor) ([]project.BlockedItem, error) {
	return sampleBlocked(), nil
}
func (m *memProjects) AddDependency(_ context.Context, a project.Actor, pid, aid int64, in project.DepInput) error {
	return m.record(projCall{Op: "dep_add", Actor: a, ID: pid, Arg: fmt.Sprintf("%d|%+v", aid, in)})
}
func (m *memProjects) RemoveDependency(_ context.Context, a project.Actor, pid, aid, id int64, v int) error {
	return m.record(projCall{Op: "dep_remove", Actor: a, ID: pid, Arg: fmt.Sprint(aid, "|", id, "|", v)})
}
func (m *memProjects) ResolveDependency(_ context.Context, a project.Actor, pid, aid, id int64, v int) error {
	return m.record(projCall{Op: "dep_resolve", Actor: a, ID: pid, Arg: fmt.Sprint(aid, "|", id, "|", v)})
}

const depsPath = "/projetos/5/atividades/21/dependencias"

func TestDepsScreenByRole(t *testing.T) {
	e, c, _ := planEnv(t, "carla.nunes@example.com") // responsável do projeto
	_, body := get(t, c, e.srv.URL+depsPath)
	wantAll(t, body, "Fornecedor &lt;b&gt;", `action="`+depsPath+`"`, "/31/resolver", "/31/remover", "Sem responsável: o item")
	if strings.Contains(body, "/32/resolver") {
		t.Error("só a externa é resolvida à mão")
	}
	e, c, _ = planEnv(t, "ana.prado@example.com") // dona da atividade
	_, body = get(t, c, e.srv.URL+depsPath)
	if !strings.Contains(body, "/31/resolver") || strings.Contains(body, "/remover") {
		t.Error("dona da atividade só resolve a externa")
	}
	e, c, _ = planEnv(t, "fabio.lins@example.com")
	_, body = get(t, c, e.srv.URL+depsPath)
	if strings.Contains(body, "/resolver") || strings.Contains(body, "/remover") {
		t.Error("leitor só vê")
	}
	_, body = get(t, c, e.srv.URL+"/projetos/5")
	wantAll(t, body, "Depende de", "Responsável: Fornecedor &lt;b&gt;")
	if strings.Contains(body, "Pronta") {
		t.Error("dependência resolvida não aparece como espera na ficha")
	}
	if code, _ := get(t, c, e.srv.URL+"/projetos/5/atividades/99/dependencias"); code != http.StatusNotFound {
		t.Errorf("atividade inexistente: %d", code)
	}
}

func TestDepsActions(t *testing.T) {
	e, c, tok := planEnv(t, "carla.nunes@example.com")
	resp, _ := post(t, c, e.srv.URL+depsPath, url.Values{"csrf": {tok}, "kind": {"project"}, "target_project": {"8"}, "target_activity": {"22"}, "note": {"n"}})
	if last, _ := e.proj.last(); resp.StatusCode != http.StatusSeeOther || last.Op != "dep_add" || last.Arg != "21|{Kind:project TargetID:8 Party: Note:n}" {
		t.Errorf("usa só o alvo do tipo escolhido: %d %+v", resp.StatusCode, last)
	}
	post(t, c, e.srv.URL+depsPath+"/31/resolver", url.Values{"csrf": {tok}, "version": {"2"}})
	if last, _ := e.proj.last(); last.Op != "dep_resolve" || last.Arg != "21|31|2" {
		t.Errorf("resolver: %+v", last)
	}
	post(t, c, e.srv.URL+depsPath+"/31/remover", url.Values{"csrf": {tok}, "version": {"2"}})
	if last, _ := e.proj.last(); last.Op != "dep_remove" {
		t.Errorf("remover: %+v", last)
	}
	for err, want := range map[error]int{project.ErrCycle: 400, project.ErrDepExists: 400, project.ErrNotManager: 403, project.ErrItemChanged: 409} {
		e.proj.nextErr = err
		if resp, body := post(t, c, e.srv.URL+depsPath, url.Values{"csrf": {tok}, "kind": {"external"}, "party": {"Área X"}}); resp.StatusCode != want || !strings.Contains(body, "Área X") {
			t.Errorf("%v: %d", err, resp.StatusCode)
		}
	}
	if resp, _ := post(t, c, e.srv.URL+depsPath, url.Values{"kind": {"external"}}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("sem CSRF: %d", resp.StatusCode)
	}
}

func TestBlockedList(t *testing.T) {
	e, c, _ := planEnv(t, "fabio.lins@example.com")
	_, body := get(t, c, e.srv.URL+"/travando")
	wantAll(t, body, "Listar &lt;i&gt;", "Fornecedor &lt;b&gt;", "Área ou fornecedor externo", "Sem responsável: o item")
}

// Concluir com dependência pendente pede justificativa própria (relatório de 2026-12-29, nº 5).
func TestDoneWithPendingDependency(t *testing.T) {
	e, c, tok := planEnv(t, "carla.nunes@example.com")
	_, body := get(t, c, e.srv.URL+"/projetos/5")
	if strings.Count(body, `name="dep_reason"`) != 1 { // só a atividade 21 espera algo
		t.Error("o campo aparece só na atividade com dependência pendente")
	}
	form := url.Values{"csrf": {tok}, "version": {"1"}, "status": {"done"}, "note": {"Feito"}, "dep_reason": {"Resolvido <por> telefone"}}
	post(t, c, e.srv.URL+"/projetos/5/atividades/21/status", form)
	if last, _ := e.proj.last(); last.Op != "act_status" || e.proj.depReason != "Resolvido <por> telefone" {
		t.Errorf("justificativa não chegou: %+v %q", last, e.proj.depReason)
	}
	e.proj.nextErr = project.ErrDepsPending
	resp, body := post(t, c, e.srv.URL+"/projetos/5/atividades/21/status", form)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("sem justificativa: %d", resp.StatusCode)
	}
	wantAll(t, body, "ainda tem dependência pendente", "Resolvido &lt;por&gt; telefone", ">Feito</textarea>")
}
