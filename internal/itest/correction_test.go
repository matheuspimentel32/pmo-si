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

	t.Run("trocar o aprovador (10.3)", func(t *testing.T) {
		const wait, run = project.StatusPending, project.StatusInProgress
		change := func(a project.Actor, id int64, seen string, from, to int64) error {
			return w.st.ChangeApprover(ctx, a, id, seen, from, to, "Férias do aprovador")
		}
		id := pending("F10: trocar aprovador")
		for name, who := range map[string]int64{"quem cadastrou": w.diego, "responsável": w.carla} {
			w.want(name+" troca", change(as(who), id, wait, w.ana, w.bruno), project.ErrNotApprover)
		}
		w.want("sem motivo", w.st.ChangeApprover(ctx, as(w.ana), id, wait, w.ana, w.bruno, " "), project.ErrInvalid)
		w.want("para quem cadastrou", change(as(w.ana), id, wait, w.ana, w.diego), project.ErrSoD)
		w.want("para o responsável", change(w.root, id, wait, w.ana, w.carla), project.ErrSoD)
		w.want("para quem não aprova", change(w.root, id, wait, w.ana, w.fab), project.ErrApproverRole)
		w.want("substituto indica a si mesmo", change(as(w.bruno), id, wait, w.ana, w.bruno), project.ErrSelfAssign)
		w.want("tela antiga: status", change(as(w.ana), id, run, w.ana, w.bruno), project.ErrStatus)
		w.want("tela antiga: aprovador", change(as(w.ana), id, wait, w.bruno, w.bruno), project.ErrApproverChanged)
		w.want("a mesma pessoa", change(as(w.ana), id, wait, w.ana, w.ana), project.ErrNoChange)
		scan()
		w.ok(change(as(w.fab), id, wait, w.ana, w.bruno)) // administrador
		w.want("o aprovador anterior decide", w.st.Decide(ctx, as(w.ana), id, project.Approve, "Motivo"), project.ErrNotApprover)
		scan()
		if told(w.bruno, "approval", id) != 2 || told(w.bruno, "approver_assigned", id) != 1 || told(w.ana, "approver_assigned", id) != 0 {
			t.Error("só o novo aprovador é avisado, na hora e no resumo")
		}
		w.ok(w.st.Decide(ctx, as(w.bruno), id, project.Approve, "Motivo"))
		w.ok(change(as(w.bruno), id, run, w.bruno, w.ana)) // aprovador atual, projeto em andamento
		if pr := get(id); pr.ApproverID != w.ana || pr.Status != run || pr.Baseline == nil {
			t.Errorf("depois da troca: %+v", pr)
		}
		hist, err := w.st.History(ctx, w.root, id)
		w.ok(err)
		last := hist[len(hist)-1]
		if last.Action != "change_approver" || last.Reason == "" || len(last.Changes) != 1 || last.Changes[0].Field != "approver" ||
			last.Changes[0].From != "Bruno Teles" || last.Changes[0].To != "Ana Prado" {
			t.Errorf("histórico da troca: %+v", last)
		}
		w.ok(w.st.Act(ctx, as(w.carla), id, project.OpComplete, run, "Fim"))
		w.want("projeto concluído", change(as(w.ana), id, project.StatusDone, w.ana, w.bruno), project.ErrStatus)
		if ok, no := events("project.change_approver", "success", id), events("project.change_approver", "denied", id); ok != 2 || no != 8 {
			t.Errorf("trocas e recusas na trilha: %d e %d", ok, no)
		}
	})

	t.Run("trocar o aprovador de projeto restrito", func(t *testing.T) {
		in := input("F10: restrito")
		in.Restricted = true
		id, err := w.st.Create(ctx, as(w.diego), in, true)
		w.ok(err)
		w.want("administrador que não abre o projeto", w.st.ChangeApprover(ctx, as(w.fab), id, project.StatusPending, w.ana, w.bruno, "Motivo"), project.ErrNotApprover)
		w.ok(w.st.ChangeApprover(ctx, w.root, id, project.StatusPending, w.ana, w.bruno, "Motivo"))
		if sees(w.ana, id) || !sees(w.bruno, id) {
			t.Error("o acesso acompanha o aprovador")
		}
		w.ok(w.st.Act(ctx, as(w.diego), id, project.OpWithdraw, project.StatusPending, "")) // fora das listas dos outros testes
	})

	t.Run("reabrir projeto concluído (10.4)", func(t *testing.T) {
		const done, run = project.StatusDone, project.StatusInProgress
		id, _ := w.project("F10: reabrir")
		reopen := func(a project.Actor, id int64, seen, reason string) error {
			return w.st.Act(ctx, a, id, project.OpReopen, seen, reason)
		}
		w.want("em andamento", reopen(as(w.carla), id, run, "Motivo"), project.ErrStatus)
		w.ok(w.st.Act(ctx, as(w.carla), id, project.OpComplete, run, "Fim"))
		before := get(id)
		w.want("sem motivo", reopen(as(w.carla), id, done, ""), project.ErrInvalid)
		w.want("quem só executa atividades", reopen(as(w.diego), id, done, "Motivo"), project.ErrNotManager)
		// Prazo vencido não impede reabrir; a linha de base e o prazo ficam.
		if _, err := p.app.Exec(ctx, `UPDATE pmo.projects SET due_date = current_date - 10 WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		w.ok(reopen(as(w.fab), id, done, "Faltou um item")) // administrador
		pr := get(id)
		if pr.Status != run || pr.Baseline == nil || !pr.Baseline.Equal(*before.Baseline) || pr.Due.Equal(before.Due) {
			t.Errorf("reaberto: %+v", pr)
		}
		hs, err := w.st.Healths(ctx, []project.Project{pr})
		w.ok(err)
		if l := hs[id].Level; l != "red" {
			t.Errorf("reaberto com prazo vencido deveria estar em risco: %q", l)
		}
		scan()
		if told(w.carla, "reopened", id) != 1 || told(w.ana, "reopened", id) != 1 || told(w.fab, "reopened", id) != 0 {
			t.Error("responsável e aprovador são avisados; quem reabriu, não")
		}
		w.want("reabrir de novo", reopen(as(w.carla), id, done, "Motivo"), project.ErrStatus)
		w.ok(w.st.ChangeDue(ctx, as(w.carla), id, run, pr.Due.Format(time.DateOnly), w.due, "Novo prazo"))
		w.ok(w.st.Act(ctx, as(w.carla), id, project.OpComplete, run, "Fim de novo"))
		w.ok(w.st.Act(ctx, as(w.carla), id, project.OpArchive, done, ""))
		w.want("arquivado", reopen(as(w.carla), id, done, "Motivo"), project.ErrStatus)
		w.ok(w.st.Act(ctx, as(w.carla), id, project.OpUnarchive, done, ""))
		w.ok(reopen(as(w.bruno), id, done, "Motivo")) // substituto
		w.ok(w.st.Act(ctx, as(w.ana), id, project.OpCancel, run, "Não retomar"))
		w.want("cancelado é definitivo", reopen(as(w.ana), id, project.StatusCancelled, "Motivo"), project.ErrStatus)
		if ok, no := events("project.reopen", "success", id), events("project.reopen", "denied", id); ok != 2 || no != 5 {
			t.Errorf("reaberturas e recusas na trilha: %d e %d", ok, no)
		}
	})

	t.Run("reabrir projeto restrito", func(t *testing.T) {
		in := input("F10: reabrir restrito")
		in.Restricted = true
		id, err := w.st.Create(ctx, as(w.diego), in, true)
		w.ok(err)
		w.ok(w.st.Decide(ctx, as(w.ana), id, project.Approve, "Motivo"))
		w.ok(w.st.Act(ctx, as(w.carla), id, project.OpComplete, project.StatusInProgress, "Fim"))
		w.want("administrador que não abre o projeto", w.st.Act(ctx, as(w.fab), id, project.OpReopen, project.StatusDone, "Motivo"), project.ErrNotManager)
		w.ok(w.st.Act(ctx, as(w.carla), id, project.OpReopen, project.StatusDone, "Motivo"))
		w.ok(w.st.Act(ctx, as(w.ana), id, project.OpCancel, project.StatusInProgress, "Fim do teste"))
		w.ok(w.st.Act(ctx, as(w.carla), id, project.OpArchive, project.StatusCancelled, "")) // fora das listas dos outros testes
	})
}
