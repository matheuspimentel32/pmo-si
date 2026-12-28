package itest

import (
	"context"
	"testing"
	"time"

	"pmo-si/internal/auth"
	"pmo-si/internal/notify"
	"pmo-si/internal/project"
)

// correctionFlow cobre o plano F10.
func correctionFlow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	input := func(title string) project.Input {
		return project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: title, Objective: "Objetivo sintético",
			OwnerID: w.carla, ApproverID: w.ana, Due: w.due}
	}
	pending := func(title string) int64 {
		t.Helper()
		id, err := w.st.Create(ctx, as(w.diego), input(title), true)
		w.ok(err)
		return id
	}
	get := func(id int64) project.Project {
		t.Helper()
		pr, found, err := w.st.Get(ctx, id)
		if err != nil || !found {
			t.Fatalf("projeto %d: %v", id, err)
		}
		return pr
	}
	events := func(ty, result string, id int64) int {
		t.Helper()
		return count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = $1 AND result = $2
			AND detail->>'project_id' = $3`, ty, result, itoa(id))
	}
	sees := func(user, id int64) bool {
		t.Helper()
		ok, err := w.st.CanSee(ctx, as(user), id)
		w.ok(err)
		return ok
	}
	// Fim do dia de hoje: a janela de 24 horas do resumo alcança o que o teste acabou de fazer, a qualquer hora.
	alerts := notify.Store{Pool: p.app, Projects: w.st, Now: func() time.Time { return project.Today(time.Now()).Add(26 * time.Hour) }}
	scan := func() {
		t.Helper()
		if _, err := p.mig.Exec(ctx, `ALTER TABLE pmo.outbox DISABLE TRIGGER USER; DELETE FROM pmo.outbox WHERE kind IN ('daily', 'team');
			ALTER TABLE pmo.outbox ENABLE TRIGGER USER`); err != nil {
			t.Fatal(err)
		}
		w.ok(alerts.Scan(ctx))
	}
	told := func(user int64, event string, id int64) int {
		t.Helper()
		return count(t, p.app, `SELECT count(*) FROM pmo.outbox o, jsonb_array_elements(o.items) i
			WHERE o.user_id = $1 AND i->>'event' = $2 AND i->>'project_id' = $3`, user, event, itoa(id))
	}

	t.Run("devolver para correção (10.1)", func(t *testing.T) {
		id := pending("F10: devolver")
		scan()
		w.want("responsável devolve", w.st.Decide(ctx, as(w.carla), id, project.Return, "Motivo"), project.ErrNotApprover)
		w.want("sem motivo", w.st.Decide(ctx, as(w.ana), id, project.Return, ""), project.ErrInvalid)
		if !sees(w.bruno, id) {
			t.Error("substituto vê o pedido")
		}
		w.ok(w.st.Decide(ctx, as(w.bruno), id, project.Return, "Falta o fornecedor"))
		if pr := get(id); pr.Status != project.StatusDraft || pr.Baseline != nil {
			t.Fatalf("devolvido: %s, linha de base %v", pr.Status, pr.Baseline)
		}
		if sees(w.bruno, id) || !sees(w.ana, id) || !sees(w.diego, id) {
			t.Error("rascunho devolvido: só quem cadastrou, responsável e aprovador")
		}
		hist, err := w.st.History(ctx, w.root, id)
		w.ok(err)
		if r := project.Returned(hist); r == nil || r.Reason != "Falta o fornecedor" || !r.Substitute {
			t.Errorf("devolução no histórico: %+v", r)
		}
		w.want("aprovar rascunho", w.st.Decide(ctx, as(w.ana), id, project.Approve, "Motivo"), project.ErrStatus)
		scan()
		if told(w.diego, "decision_return", id) != 1 {
			t.Error("quem cadastrou é avisado")
		}
		in := input("F10: devolver, corrigido")
		w.ok(w.st.UpdateDraft(ctx, as(w.diego), id, in, true))
		scan()
		if n := told(w.ana, "approval", id); n != 2 {
			t.Errorf("o reenvio avisa o aprovador de novo: %d", n)
		}
		w.ok(w.st.Decide(ctx, as(w.ana), id, project.Approve, "Agora sim"))
		if pr := get(id); pr.Status != project.StatusInProgress || pr.Baseline == nil || pr.Title != in.Title {
			t.Errorf("aprovado depois da correção: %+v", pr)
		}
		w.want("devolver projeto aprovado", w.st.Decide(ctx, as(w.ana), id, project.Return, "Motivo"), project.ErrStatus)
		if events("project.return", "success", id) != 1 || events("project.return", "denied", id) != 2 {
			t.Error("devolução e recusas na trilha")
		}
		mustFail(t, p.app, "aprovado volta a rascunho", `UPDATE pmo.projects SET status = 'draft' WHERE id = $1`, id)
	})

	t.Run("retirar o pedido (10.2)", func(t *testing.T) {
		id := pending("F10: retirar")
		const wait = project.StatusPending
		w.want("responsável retira", w.st.Act(ctx, as(w.carla), id, project.OpWithdraw, wait, ""), project.ErrNotRequester)
		w.want("aprovador retira", w.st.Act(ctx, as(w.ana), id, project.OpWithdraw, wait, ""), project.ErrNotRequester)
		w.want("editar sem retirar", w.st.UpdateDraft(ctx, as(w.diego), id, input("X"), false), project.ErrStatus)
		w.ok(w.st.Act(ctx, as(w.diego), id, project.OpWithdraw, wait, ""))
		w.want("retirar de novo", w.st.Act(ctx, as(w.diego), id, project.OpWithdraw, wait, ""), project.ErrStatus)
		w.want("aprovar o retirado", w.st.Decide(ctx, as(w.ana), id, project.Approve, "Motivo"), project.ErrStatus)
		in := input("F10: retirar, outro aprovador")
		in.ApproverID = w.bruno
		w.ok(w.st.UpdateDraft(ctx, as(w.diego), id, in, true))
		w.want("o aprovador anterior não decide", w.st.Decide(ctx, as(w.ana), id, project.Approve, "Motivo"), project.ErrNotApprover)
		w.ok(w.st.Decide(ctx, as(w.bruno), id, project.Approve, "Motivo"))
		w.want("retirar aprovado", w.st.Act(ctx, as(w.diego), id, project.OpWithdraw, project.StatusInProgress, ""), project.ErrStatus)
		if events("project.withdraw", "success", id) != 1 || events("project.withdraw", "denied", id) != 4 {
			t.Error("retirada e recusas na trilha")
		}
	})

	t.Run("retirar e aprovar ao mesmo tempo: só um vence", func(t *testing.T) {
		for i := range 5 {
			id := pending("F10: corrida " + itoa(int64(i)))
			errs := make(chan error, 2)
			go func() { errs <- w.st.Act(ctx, as(w.diego), id, project.OpWithdraw, project.StatusPending, "") }()
			go func() { errs <- w.st.Decide(ctx, as(w.ana), id, project.Approve, "Motivo") }()
			a, b := <-errs, <-errs
			if (a == nil) == (b == nil) {
				t.Fatalf("esperado um sucesso e uma recusa: %v / %v", a, b)
			}
			if a == nil {
				a = b
			}
			w.want("quem perdeu", a, project.ErrStatus)
		}
	})
}
