package itest

import (
	"context"
	"slices"
	"testing"
	"time"

	"pmo-si/internal/auth"
	"pmo-si/internal/project"
)

// mineFlow cobre o plano F1.5 §6. Roda depois do planFlow.
func mineFlow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	st := project.Store{Pool: p.app}
	uid := func(subject string) int64 {
		u, found, err := users.BySubject(ctx, subject)
		if err != nil || !found {
			t.Fatalf("%s não encontrado: %v", subject, err)
		}
		return u.ID
	}
	ana, carla, diego, fabio := uid("ana.prado"), uid("carla.nunes"), uid("diego.ramos"), uid("fabio.lins")
	as := func(id int64) project.Actor { return project.Actor{ID: id} }
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	today := project.Today(time.Now())
	due := today.AddDate(0, 1, 0).Format(time.DateOnly)

	id, err := p.sent(t, as(carla), project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: "Integração 1.5", Objective: "Objetivo sintético",
		OwnerID: carla, ApproverID: ana, Due: due})
	ok(err)
	ok(st.Decide(ctx, as(ana), id, project.Approve, "Aprovado no teste"))
	ok(st.CreateStage(ctx, as(carla), id, "Etapa"))
	pl, err := st.Plan(ctx, id)
	ok(err)
	for _, a := range []struct {
		title  string
		person int64
	}{{"b do Diego", diego}, {"A do Diego", diego}, {"da Carla", carla}, {"removida", diego}, {"concluída", diego}} {
		ok(st.CreateActivity(ctx, as(carla), id, project.ActivityInput{StageID: pl[0].ID, Title: a.title, AssigneeID: a.person, Due: due}))
	}
	pl, err = st.Plan(ctx, id)
	ok(err)
	for _, a := range pl[0].Activities {
		switch a.Title {
		case "removida":
			ok(st.RemoveActivity(ctx, as(carla), id, a.ID, a.Version, "Não precisa"))
		case "concluída":
			ok(st.SetActivityStatus(ctx, as(diego), id, a.ID, a.Version, project.StatusChange{Status: project.ActivityDone, Reason: "Evidência do teste"}))
		}
	}
	mine := func(s project.Store, user int64) (titles []string) {
		t.Helper()
		items, err := s.MyActivities(ctx, user)
		ok(err)
		for _, it := range items {
			if it.AssigneeID != user {
				t.Errorf("item de outra pessoa: %+v", it)
			}
			if it.ProjectID == id {
				titles = append(titles, it.Title)
			}
		}
		return titles
	}
	attention := func(s project.Store, user int64) *project.MyProject {
		t.Helper()
		items, err := s.MyProjects(ctx, as(user))
		ok(err)
		for i := range items {
			if items[i].ID == id && items[i].Attention() {
				return &items[i]
			}
		}
		return nil
	}

	if got := mine(st, diego); len(got) != 2 || got[0] != "A do Diego" || got[1] != "b do Diego" {
		t.Errorf("itens do Diego: %v", got)
	}
	if attention(st, carla) != nil {
		t.Error("projeto em dia não está em risco")
	}
	// Saúde (1.6): 1 de 4 atividades concluída, nenhuma com prazo até hoje.
	pr, _, err := st.Get(ctx, id)
	ok(err)
	hs, err := st.Healths(ctx, []project.Project{pr})
	ok(err)
	if h := hs[id]; h.Level != project.HealthGreen || h.Done != 25 || h.Planned != 0 {
		t.Errorf("saúde em dia: %+v", h)
	}
	// Prazo do projeto antes do das atividades: contam as 3 abertas, sem a concluída e a removida (F11, 11.12).
	shift := func(days int) {
		t.Helper()
		_, err := p.app.Exec(ctx, `UPDATE pmo.projects SET due_date = due_date + $2::int WHERE id = $1`, id, days)
		ok(err)
	}
	shift(-1)
	hs, err = st.Healths(ctx, []project.Project{pr})
	ok(err)
	if h := hs[id]; h.Level != project.HealthYellow || !slices.Contains(h.Reasons, project.HealthReason{Key: project.ReasonAfterDue, Count: 3}) {
		t.Errorf("atividades depois do prazo final: %+v", h)
	}
	shift(1)
	list, err := st.MyProjects(ctx, as(diego))
	ok(err)
	found := false
	for i, m := range list {
		if m.ID == id {
			found = m.Done == 1 && m.Total == 4 && m.NextTitle == "b do Diego" && m.NextDue.Format(time.DateOnly) == due
		}
		if i > 0 && m.Attention() && !list[i-1].Attention() {
			t.Error("os que pedem atenção vêm primeiro")
		}
	}
	if !found {
		t.Errorf("Meus projetos do Diego: %+v", list)
	}
	week := project.Store{Pool: p.app, Now: func() time.Time { return time.Now().AddDate(0, 0, 7) }}
	if a := attention(week, carla); a == nil || a.Health.Level != project.HealthStalled {
		t.Errorf("7 dias sem atualização é parado: %+v", a)
	}
	soon := project.Store{Pool: p.app, Now: func() time.Time { return time.Now().AddDate(0, 1, -2) }}
	if a := attention(soon, carla); a == nil || !a.Health.Has(project.ReasonSoon) || a.Health.Has(project.ReasonLate) {
		t.Errorf("vence em 2 dias sem início: %+v", a)
	}
	rep, err := st.ActivityReport(ctx, project.Actor{BreakGlass: true})
	ok(err)
	n := 0
	for _, a := range rep {
		if a.ProjectID == id {
			n++
		}
	}
	if n != 4 {
		t.Errorf("relatório: %d atividades, esperado 4 (sem a removida, com a concluída)", n)
	}
	// Dois meses depois, prazo e atividades venceram.
	future := project.Store{Pool: p.app, Now: func() time.Time { return time.Now().AddDate(0, 2, 0) }}
	for name, user := range map[string]int64{"responsável": carla, "aprovadora": ana, "com atividade": diego} {
		if a := attention(future, user); a == nil || a.Health.Level != project.HealthRed || !a.Health.Has(project.ReasonLate) || !a.Health.Has(project.ReasonStalled) {
			t.Errorf("%s deveria ver o projeto em risco: %+v", name, a)
		}
	}
	if attention(future, fabio) != nil {
		t.Error("quem não participa não vê o projeto no bloco (D2 = A)")
	}
	// Pausado: aparece como parado e as atividades continuam em Meus itens (S2).
	ok(st.Act(ctx, as(carla), id, project.OpPause, project.StatusInProgress, "Pausa de teste"))
	if a := attention(st, carla); a == nil || a.Status != project.StatusPaused || a.Health.Level != "" {
		t.Errorf("pausado: %+v", a)
	}
	if len(mine(st, diego)) != 2 {
		t.Error("atividades de projeto pausado continuam na lista")
	}
	// Encerrado: some dos dois lugares.
	ok(st.Act(ctx, as(ana), id, project.OpCancel, project.StatusPaused, "Cancelado no teste"))
	if len(mine(st, diego)) != 0 || attention(future, carla) != nil {
		t.Error("projeto encerrado não aparece")
	}
}
