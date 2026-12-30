package itest

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"pmo-si/internal/auth"
	"pmo-si/internal/project"
	"pmo-si/internal/seed"
)

// planFlow cobre os planos F1.4 §6 e G3-0004 §5. Roda depois do lifecycleFlow.
func planFlow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	st := project.Store{Pool: p.app}
	uid := func(subject string) int64 {
		u, found, err := users.BySubject(ctx, subject)
		if err != nil || !found {
			t.Fatalf("%s não encontrado: %v", subject, err)
		}
		return u.ID
	}
	ana, carla, diego := uid("ana.prado"), uid("carla.nunes"), uid("diego.ramos")
	elisa, root := uid("elisa.faria"), uid("root")
	as := func(id int64) project.Actor { return project.Actor{ID: id} }
	asRoot := project.Actor{ID: root, BreakGlass: true}
	today := project.Today(time.Now())
	due := today.AddDate(0, 1, 0).Format(time.DateOnly)
	want := func(t *testing.T, name string, got, want error) {
		t.Helper()
		if !errors.Is(got, want) {
			t.Errorf("%s: %v, esperado %v", name, got, want)
		}
	}
	ok := func(t *testing.T, name string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// approved cria um projeto cadastrado e conduzido por Carla, aprovado por Ana.
	approved := func(t *testing.T, title string) int64 {
		t.Helper()
		id, err := p.sent(t, as(carla), project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: title, Objective: "Objetivo sintético",
			OwnerID: carla, ApproverID: ana, Due: due})
		ok(t, "criar", err)
		ok(t, "aprovar", st.Decide(ctx, as(ana), id, project.Approve, "Aprovado no teste"))
		return id
	}
	plan := func(t *testing.T, id int64) project.Plan {
		t.Helper()
		pl, err := st.Plan(ctx, id)
		ok(t, "ler plano", err)
		return pl
	}
	last := func(t *testing.T, id int64) project.HistoryEntry {
		t.Helper()
		h, err := st.History(ctx, project.Actor{BreakGlass: true}, id)
		ok(t, "histórico", err)
		return h[len(h)-1]
	}
	in := func(stage, person int64) project.ActivityInput {
		return project.ActivityInput{StageID: stage, Title: "Atividade", AssigneeID: person, Due: due}
	}

	t.Run("seed com etapas nos projetos ativos", func(t *testing.T) {
		if n := count(t, p.app, `SELECT count(DISTINCT project_id) FROM pmo.stages WHERE removed_at IS NULL`); n != len(seed.Plans) {
			t.Errorf("projetos com etapas: %d", n)
		}
	})

	t.Run("etapas: criar, renomear, ordenar e remover", func(t *testing.T) {
		id := approved(t, "Integração 1.4: etapas")
		denied := `SELECT count(*) FROM pmo.security_events WHERE event_type = 'project.stage_create' AND result = 'denied'`
		before := count(t, p.app, denied)
		want(t, "aprovador cria etapa", st.CreateStage(ctx, as(ana), id, "X"), project.ErrNotManager)
		want(t, "membro cria etapa", st.CreateStage(ctx, as(diego), id, "X"), project.ErrNotManager)
		if n := count(t, p.app, denied) - before; n != 2 {
			t.Errorf("recusas viram evento: %d", n)
		}
		for _, name := range []string{"A", "B", "C"} {
			ok(t, "criar etapa", st.CreateStage(ctx, as(carla), id, name))
		}
		want(t, "nome repetido (F11)", st.CreateStage(ctx, as(carla), id, " a "), project.ErrStageExists)
		pl := plan(t, id)
		want(t, "renomear para nome repetido", st.RenameStage(ctx, as(carla), id, pl[0].ID, pl[0].Version, "b"), project.ErrStageExists)
		want(t, "primeira não sobe", st.MoveStage(ctx, as(carla), id, pl[0].ID, pl[0].Version, true), project.ErrNoChange)
		ok(t, "C sobe", st.MoveStage(ctx, as(carla), id, pl[2].ID, pl[2].Version, true))
		want(t, "versão antiga", st.RenameStage(ctx, as(carla), id, pl[2].ID, pl[2].Version, "Z"), project.ErrItemChanged)
		pl = plan(t, id)
		if pl[0].Name != "A" || pl[1].Name != "C" || pl[2].Name != "B" {
			t.Fatalf("ordem: %+v", pl)
		}
		ok(t, "renomear", st.RenameStage(ctx, as(carla), id, pl[1].ID, pl[1].Version, "C2"))
		if h := last(t, id); h.Action != "stage_update" || len(h.Changes) != 1 || h.Changes[0].From != "C" || h.Changes[0].To != "C2" {
			t.Errorf("histórico: %+v", h)
		}
		ok(t, "atividade em A", st.CreateActivity(ctx, as(carla), id, in(pl[0].ID, diego)))
		want(t, "etapa com atividade", st.RemoveStage(ctx, as(carla), id, pl[0].ID, pl[0].Version, "Motivo"), project.ErrStageNotEmpty)
		want(t, "remover sem motivo", st.RemoveStage(ctx, as(carla), id, pl[2].ID, pl[2].Version, ""), project.ErrInvalid)
		ok(t, "remover vazia", st.RemoveStage(ctx, as(carla), id, pl[2].ID, pl[2].Version, "Não precisa"))
		ok(t, "só a grafia do próprio nome", st.RenameStage(ctx, as(carla), id, pl[0].ID, pl[0].Version, "a"))
		ok(t, "nome de etapa removida pode voltar", st.CreateStage(ctx, as(carla), id, "B"))
		back := plan(t, id)[2]
		ok(t, "e sair de novo", st.RemoveStage(ctx, as(carla), id, back.ID, back.Version, "Não precisa"))
		if len(plan(t, id)) != 2 || count(t, p.app, `SELECT count(*) FROM pmo.stages WHERE project_id = $1 AND name <> 'Provisória do teste'`, id) != 4 {
			t.Error("removida sai da tela e fica no banco (D3 = A)")
		}
		want(t, "atividade em etapa removida", st.CreateActivity(ctx, as(carla), id, in(pl[2].ID, diego)), project.ErrNotFound)
	})

	t.Run("atividades: criar, editar e remover", func(t *testing.T) {
		id, other := approved(t, "Integração 1.4: atividades"), approved(t, "Integração 1.4: outro projeto")
		ok(t, "etapa", st.CreateStage(ctx, as(carla), id, "E1"))
		ok(t, "etapa", st.CreateStage(ctx, as(carla), id, "E2"))
		ok(t, "etapa", st.CreateStage(ctx, as(carla), other, "Outra"))
		e1, e2, foreign := plan(t, id)[0].ID, plan(t, id)[1].ID, plan(t, other)[0].ID
		want(t, "etapa de outro projeto", st.CreateActivity(ctx, as(carla), id, in(foreign, diego)), project.ErrNotFound)
		want(t, "leitor recebe atividade", st.CreateActivity(ctx, as(carla), id, in(e1, elisa)), project.ErrAssigneeRole)
		want(t, "root recebe atividade", st.CreateActivity(ctx, as(carla), id, in(e1, root)), project.ErrAssigneeRole)
		want(t, "membro cria", st.CreateActivity(ctx, as(diego), id, in(e1, diego)), project.ErrNotManager)
		ok(t, "criar", st.CreateActivity(ctx, as(carla), id, in(e1, diego)))
		a := plan(t, id)[0].Activities[0]
		if a.Status != project.ActivityTodo || a.Weight != 1 || a.AssigneeID != diego {
			t.Fatalf("atividade: %+v", a)
		}
		same := in(e1, diego)
		want(t, "nada mudou", st.UpdateActivity(ctx, as(carla), id, a.ID, a.Version, same), project.ErrNoChange)
		want(t, "pelo id de outro projeto", st.UpdateActivity(ctx, as(carla), other, a.ID, a.Version, same), project.ErrNotFound)
		change := in(e2, carla)
		change.Weight = "5"
		ok(t, "editar", st.UpdateActivity(ctx, as(carla), id, a.ID, a.Version, change))
		h := last(t, id)
		got := map[string]string{}
		for _, c := range h.Changes {
			got[c.Field] = c.From + ">" + c.To
		}
		if h.Item != "Atividade" || got["stage"] != "E1>E2" || got["weight"] != "1>5" || got["assignee"] != "Diego Ramos>Carla Nunes" || len(got) != 3 {
			t.Errorf("histórico: %+v", h)
		}
		want(t, "tela antiga", st.UpdateActivity(ctx, as(carla), id, a.ID, a.Version, same), project.ErrItemChanged)
		ok(t, "remover", st.RemoveActivity(ctx, as(carla), id, a.ID, a.Version+1, "Duplicada"))
		if total, _ := plan(t, id).Count(); total != 0 {
			t.Error("removida sai das contas")
		}
		want(t, "mexer em removida", st.SetActivityStatus(ctx, as(carla), id, a.ID, a.Version+2, project.StatusChange{Status: project.ActivityDone, Reason: "Evidência do teste"}), project.ErrNotFound)
	})

	t.Run("status: dono da atividade, só com projeto em andamento", func(t *testing.T) {
		id := approved(t, "Integração 1.4: status")
		ok(t, "etapa", st.CreateStage(ctx, as(carla), id, "E1"))
		ok(t, "criar", st.CreateActivity(ctx, as(carla), id, in(plan(t, id)[0].ID, diego)))
		a := plan(t, id)[0].Activities[0]
		want(t, "outra pessoa", st.SetActivityStatus(ctx, as(ana), id, a.ID, 1, project.StatusChange{Status: project.ActivityDone, Reason: "Evidência do teste"}), project.ErrNotAssignee)
		want(t, "bloquear sem motivo", st.SetActivityStatus(ctx, as(diego), id, a.ID, 1, project.StatusChange{Status: project.ActivityBlocked}), project.ErrInvalid)
		ok(t, "dono bloqueia", st.SetActivityStatus(ctx, as(diego), id, a.ID, 1, project.StatusChange{Status: project.ActivityBlocked, Reason: "Esperando acesso"}))
		if h := last(t, id); h.ItemFrom != "todo" || h.ItemTo != "blocked" || h.Reason != "Esperando acesso" || h.ActorName != "Diego Ramos" {
			t.Errorf("histórico: %+v", h)
		}
		ok(t, "pausar projeto", st.Act(ctx, as(carla), id, project.OpPause, "in_progress", "Motivo do teste"))
		want(t, "projeto pausado (S4)", st.SetActivityStatus(ctx, as(diego), id, a.ID, 2, project.StatusChange{Status: project.ActivityDone, Reason: "Evidência do teste"}), project.ErrStatus)
		ok(t, "planejar pausado", st.CreateStage(ctx, as(carla), id, "E2"))
		ok(t, "retomar", st.Act(ctx, as(carla), id, project.OpResume, "paused", ""))

		want(t, "concluir com aberta sem motivo (D4 = A)", st.RequestAcceptance(ctx, as(carla), id, "in_progress", "", 0), project.ErrOpenActivities)
		ok(t, "concluir com motivo", st.RequestAcceptance(ctx, as(carla), id, "in_progress", "Resto não é mais preciso", 0))
		if h := last(t, id); h.Action != "acceptance_request" || h.OpenAtDone != "1" {
			t.Errorf("histórico da conclusão: %+v", h)
		}
		want(t, "planejar aguardando aceite", st.CreateStage(ctx, as(carla), id, "E3"), project.ErrStatus)
		newWorld(t, p, users).accept(id)
		want(t, "planejar encerrado", st.CreateStage(ctx, as(carla), id, "E3"), project.ErrStatus)
	})

	t.Run("root: pode, com marca e evento", func(t *testing.T) {
		id := approved(t, "Integração 1.4: root")
		ok(t, "root cria etapa", st.CreateStage(ctx, asRoot, id, "E1"))
		if h := last(t, id); !h.BreakGlass {
			t.Error("histórico sem marca de root")
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'project.break_glass'
			AND detail->>'action' = 'project.stage_create' AND detail->>'project_id' = $1`, strconv.FormatInt(id, 10)); n != 1 {
			t.Error("uso do root sem evento")
		}
	})

	t.Run("duas abas: só uma vence", func(t *testing.T) {
		id := approved(t, "Integração 1.4: corrida")
		ok(t, "etapa", st.CreateStage(ctx, as(carla), id, "E1"))
		ok(t, "criar", st.CreateActivity(ctx, as(carla), id, in(plan(t, id)[0].ID, diego)))
		a := plan(t, id)[0].Activities[0]
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i, status := range []string{project.ActivityDone, project.ActivityInProgress} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = st.SetActivityStatus(ctx, as(diego), id, a.ID, a.Version, project.StatusChange{Status: status, Reason: "Evidência do teste"})
			}()
		}
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Errorf("deveria vencer só uma: %v", errs)
		}
		for _, err := range errs {
			if err != nil && !errors.Is(err, project.ErrItemChanged) {
				t.Errorf("erro inesperado: %v", err)
			}
		}
	})

	t.Run("0004: barreiras do banco", func(t *testing.T) {
		id, other := approved(t, "Integração 1.4: banco"), approved(t, "Integração 1.4: banco 2")
		ok(t, "etapa", st.CreateStage(ctx, as(carla), id, "E1"))
		ok(t, "etapa", st.CreateStage(ctx, as(carla), other, "E1"))
		e1, foreign := plan(t, id)[0].ID, plan(t, other)[0].ID
		ok(t, "criar", st.CreateActivity(ctx, as(carla), id, in(e1, diego)))
		a := plan(t, id)[0].Activities[0].ID
		mustFail(t, p.app, "etapa de outro projeto", `UPDATE pmo.activities SET stage_id = $2 WHERE id = $1`, a, foreign)
		mustFail(t, p.app, "trocar de projeto", `UPDATE pmo.activities SET project_id = $2, stage_id = $3 WHERE id = $1`, a, other, foreign)
		mustFail(t, p.app, "status inválido", `UPDATE pmo.activities SET status = 'x' WHERE id = $1`, a)
		mustFail(t, p.app, "peso inválido", `UPDATE pmo.activities SET weight = 0 WHERE id = $1`, a)
		mustFail(t, p.app, "DELETE pela aplicação", `DELETE FROM pmo.activities WHERE id = $1`, a)
		mustFail(t, p.mig, "DELETE pelo migrador", `DELETE FROM pmo.activities WHERE id = $1`, a)
		mustFail(t, p.mig, "TRUNCATE", `TRUNCATE pmo.stages CASCADE`)
		if _, err := p.app.Exec(ctx, `UPDATE pmo.activities SET removed_at = now() WHERE id = $1`, a); err != nil {
			t.Fatal(err)
		}
		mustFail(t, p.app, "restaurar removida", `UPDATE pmo.activities SET removed_at = NULL WHERE id = $1`, a)
	})

	t.Run("eventos sem título nem motivo (G3-S6)", func(t *testing.T) {
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type ~ '^project\.(stage|activity)_'
			AND (detail ? 'item' OR detail ? 'title' OR detail::text LIKE '%Atividade%' OR detail::text LIKE '%Esperando%')`); n != 0 {
			t.Errorf("%d eventos com texto livre", n)
		}
	})
}
