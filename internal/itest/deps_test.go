package itest

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"pmo-si/internal/auth"
	"pmo-si/internal/project"
)

// world reúne o que os fluxos da Fase 2 em diante usam.
type world struct {
	p                             pools
	t                             *testing.T
	st                            project.Store
	ana, bruno, carla, diego, fab int64
	root                          project.Actor
	due                           string
}

func newWorld(t *testing.T, p pools, users auth.PgUsers) world {
	t.Helper()
	uid := func(subject string) int64 {
		u, found, err := users.BySubject(context.Background(), subject)
		if err != nil || !found {
			t.Fatalf("%s não encontrado: %v", subject, err)
		}
		return u.ID
	}
	return world{t: t, p: p, st: project.Store{Pool: p.app, Scanner: testScanner{}}, ana: uid("ana.prado"), bruno: uid("bruno.teles"), carla: uid("carla.nunes"), diego: uid("diego.ramos"), fab: uid("fabio.lins"),
		root: project.Actor{ID: uid("root"), BreakGlass: true}, due: project.Today(time.Now()).AddDate(0, 1, 0).Format(time.DateOnly)}
}

func as(id int64) project.Actor { return project.Actor{ID: id} }

func (w world) ok(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w world) want(name string, got, want error) {
	w.t.Helper()
	if !errors.Is(got, want) {
		w.t.Errorf("%s: %v, esperado %v", name, got, want)
	}
}

// project cria um projeto de Carla, aprovado por Ana, com uma etapa e as atividades (de Diego).
func (w world) project(title string, acts ...string) (int64, map[string]project.Activity) {
	w.t.Helper()
	ctx := context.Background()
	id, err := w.st.Create(ctx, as(w.carla), project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: title, Objective: "Objetivo sintético", OwnerID: w.carla, ApproverID: w.ana, Due: w.due})
	w.ok(err)
	w.ok(w.st.CreateStage(ctx, as(w.carla), id, "Etapa"))
	pl, err := w.st.Plan(ctx, id)
	w.ok(err)
	for _, a := range acts {
		w.ok(w.st.CreateActivity(ctx, as(w.carla), id, project.ActivityInput{StageID: pl[0].ID, Title: a, AssigneeID: w.diego, Due: w.due}))
	}
	undo := func() {}
	if len(acts) == 0 {
		undo = w.p.fill(w.t, id, w.carla)
	}
	w.ok(w.st.Submit(ctx, as(w.carla), id))
	undo()
	w.ok(w.st.Decide(ctx, as(w.ana), id, project.Approve, "Aprovado no teste"))
	return id, w.activities(id)
}

func (w world) activities(id int64) map[string]project.Activity {
	w.t.Helper()
	pl, err := w.st.Plan(context.Background(), id)
	w.ok(err)
	out := map[string]project.Activity{}
	for _, s := range pl {
		for _, a := range s.Activities {
			out[a.Title] = a
		}
	}
	return out
}

// depsFlow cobre o plano F2.2.
func depsFlow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	p1, a1 := w.project("Dependências 1", "A", "B", "C")
	p2, a2 := w.project("Dependências 2", "X", "Y")
	on := func(a project.Activity) project.DepInput {
		return project.DepInput{Kind: project.DepActivity, TargetID: a.ID}
	}
	add := func(pid int64, act project.Activity, in project.DepInput) error {
		return w.st.AddDependency(ctx, as(w.carla), pid, act.ID, in)
	}
	w.want("aprovador não cria", w.st.AddDependency(ctx, as(w.ana), p1, a1["A"].ID, on(a1["B"])), project.ErrNotManager)
	w.want("dono da atividade não cria (D1)", w.st.AddDependency(ctx, as(w.diego), p1, a1["A"].ID, on(a1["B"])), project.ErrNotManager)
	w.want("atividade de outro projeto na URL", add(p1, a2["X"], on(a1["B"])), project.ErrNotFound)
	w.ok(add(p1, a1["A"], on(a1["B"])))
	w.want("repetida", add(p1, a1["A"], on(a1["B"])), project.ErrDepExists)
	w.want("de si mesma", add(p1, a1["A"], on(a1["A"])), project.ErrCycle)
	w.want("ciclo direto", add(p1, a1["B"], on(a1["A"])), project.ErrCycle)
	w.ok(add(p1, a1["B"], on(a2["X"])))
	w.want("ciclo entre projetos", add(p2, a2["X"], on(a1["A"])), project.ErrCycle)
	w.want("esperar o próprio projeto", add(p1, a1["C"], project.DepInput{Kind: project.DepProject, TargetID: p1}), project.ErrCycle)
	w.want("ciclo pelo projeto", add(p2, a2["X"], project.DepInput{Kind: project.DepProject, TargetID: p1}), project.ErrCycle)
	w.ok(add(p1, a1["C"], project.DepInput{Kind: project.DepProject, TargetID: p2}))
	w.want("ciclo por quem espera o projeto", add(p2, a2["Y"], on(a1["C"])), project.ErrCycle)
	w.want("alvo inexistente", add(p1, a1["A"], project.DepInput{Kind: project.DepActivity, TargetID: 1 << 40}), project.ErrInvalid)
	w.ok(add(p1, a1["A"], project.DepInput{Kind: project.DepExternal, Party: "Fornecedor X", Note: "Aguardando contrato"}))

	deps := func(act string) map[string]project.Dependency {
		t.Helper()
		all, err := w.st.Dependencies(ctx, w.root, p1)
		w.ok(err)
		out := map[string]project.Dependency{}
		for _, d := range all[a1[act].ID] {
			out[d.Target] = d
		}
		return out
	}
	blocked := func() (n int) {
		t.Helper()
		items, err := w.st.Blocked(ctx, w.root)
		w.ok(err)
		for _, b := range items {
			if b.OwnProjectID == p1 {
				n++
			}
		}
		return n
	}
	if d := deps("A")["B"]; d.Ball != "Diego Ramos" || d.State != project.DepWaiting {
		t.Errorf("com a bola: %+v", d)
	}
	if n := blocked(); n != 4 {
		t.Errorf("travando: %d, esperado 4", n)
	}
	// Resolver: a externa à mão; a atividade sozinha, ao concluir.
	ext := deps("A")["Fornecedor X"]
	w.want("aprovador não resolve", w.st.ResolveDependency(ctx, as(w.ana), p1, a1["A"].ID, ext.ID, ext.Version), project.ErrNotAssignee)
	w.ok(w.st.ResolveDependency(ctx, as(w.diego), p1, a1["A"].ID, ext.ID, ext.Version))
	w.want("versão antiga", w.st.ResolveDependency(ctx, as(w.diego), p1, a1["A"].ID, ext.ID, ext.Version), project.ErrItemChanged)
	b := deps("A")["B"]
	w.want("atividade não se resolve à mão", w.st.ResolveDependency(ctx, as(w.carla), p1, a1["A"].ID, b.ID, b.Version), project.ErrInvalid)
	// B ainda espera X (outro projeto): concluir assim pede uma justificativa própria, que fica no histórico.
	done := project.StatusChange{Status: project.ActivityDone, Reason: "Evidência do teste"}
	finish := func() error { return w.st.SetActivityStatus(ctx, as(w.diego), p1, a1["B"].ID, a1["B"].Version, done) }
	w.want("concluir com dependência pendente", finish(), project.ErrDepsPending)
	done.DepReason = strings.Repeat("x", 1001)
	w.want("justificativa longa demais", finish(), project.ErrDepsPending)
	done.DepReason = "X foi atendida por telefone"
	w.ok(finish())
	hist, err := w.st.History(ctx, w.root, p1)
	w.ok(err)
	if h := hist[len(hist)-1]; !slices.Contains(h.Changes, project.Change{Field: "dep_reason", To: done.DepReason}) || h.Reason != done.Reason {
		t.Errorf("justificativa no histórico: %+v", h)
	}
	if d := deps("A"); d["B"].State != project.DepReady || d["Fornecedor X"].State != project.DepReady {
		t.Errorf("deveriam estar resolvidas: %+v", d)
	}
	if n := blocked(); n != 1 { // B foi concluída e A está livre; sobra C
		t.Errorf("travando depois: %d, esperado 1", n)
	}
	// Remover e recriar.
	w.ok(w.st.RemoveDependency(ctx, as(w.carla), p1, a1["A"].ID, b.ID, b.Version))
	if _, still := deps("A")["B"]; still {
		t.Error("removida sai da tela")
	}
	// Projeto esperado cancelado: sem quem resolva (S7).
	w.ok(w.st.Act(ctx, as(w.ana), p2, project.OpCancel, project.StatusInProgress, "Cancelado no teste"))
	if d := deps("C")["Dependências 2"]; d.State != project.DepOrphan {
		t.Errorf("projeto cancelado: %+v", d)
	}
	h, err := w.st.History(ctx, w.root, p1)
	w.ok(err)
	if last := h[len(h)-1]; last.Action != "dependency_remove" || last.Item != "A" || len(last.Changes) != 1 || last.Changes[0].To != "B" {
		t.Errorf("histórico: %+v", last)
	}

	// Corrida: duas pessoas criam os dois lados de um ciclo ao mesmo tempo; só uma consegue.
	p3, a3 := w.project("Dependências corrida 1", "M")
	p4, a4 := w.project("Dependências corrida 2", "N")
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); errs[0] = add(p3, a3["M"], on(a4["N"])) }()
	go func() { defer wg.Done(); errs[1] = add(p4, a4["N"], on(a3["M"])) }()
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !(errors.Is(errs[0], project.ErrCycle) || errors.Is(errs[1], project.ErrCycle)) {
		t.Errorf("corrida: %v / %v", errs[0], errs[1])
	}
}
