package itest

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"pmo-si/internal/auth"
	"pmo-si/internal/identity"
	"pmo-si/internal/notify"
	"pmo-si/internal/project"
	"pmo-si/internal/settings"
)

// notifyFlow cobre o plano F2.3 (alertas simulados) e o canal da equipe (3.2).
func notifyFlow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	// Relógio às 6h e às 8h de hoje, em São Paulo: o resumo só sai a partir das 7h.
	today := project.Today(time.Now())
	at := func(days, hour int) func() time.Time {
		return func() time.Time {
			return time.Date(today.Year(), today.Month(), today.Day()+days, hour, 0, 0, 0, project.Zone)
		}
	}
	early := notify.Store{Pool: p.app, Projects: w.st, Now: at(0, 6)}
	n := func(sql string, args ...any) int {
		t.Helper()
		return count(t, p.app, `SELECT count(*) FROM pmo.outbox WHERE `+sql, args...)
	}

	pend, err := p.sent(t, as(w.carla), project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: "Alerta: pedido", Objective: "Objetivo", OwnerID: w.carla, ApproverID: w.ana, Due: w.due})
	w.ok(err)
	pid, acts := w.project("Alerta: projeto", "Espera", "Antes")
	w.ok(w.st.AddDependency(ctx, as(w.carla), pid, acts["Espera"].ID, project.DepInput{Kind: project.DepActivity, TargetID: acts["Antes"].ID}))
	const forProject = `items->0->>'project_id' = $1::bigint::text`
	// F11: o aviso do envio não espera a varredura, que depois não repete o mesmo alerta.
	w.ok(early.Approvals(ctx))
	if got := n(`kind = 'approval' AND `+forProject, pend); got != 2 {
		t.Errorf("aviso no envio: %d", got)
	}
	for range 2 {
		w.ok(early.Scan(ctx))
	}
	if got := n(`kind = 'approval' AND `+forProject, pend); got != 2 {
		t.Errorf("aprovação pendente para Ana e Bruno (substituto), uma vez cada: %d", got)
	}
	if n(`kind = 'unblocked' AND `+forProject, pid) != 0 || n(`kind IN ('daily','weekly','team')`) != 0 {
		t.Error("nada liberado ainda e nenhum resumo antes das 7h")
	}
	w.ok(w.st.SetActivityStatus(ctx, as(w.diego), pid, acts["Antes"].ID, acts["Antes"].Version, project.StatusChange{Status: project.ActivityDone, Reason: "Evidência do teste"}))

	// Bruno desliga o resumo semanal.
	w.ok(early.SetPrefs(ctx, w.bruno, notify.Prefs{Immediate: true, Daily: true, Lang: "en-US"}))
	// Fim do dia de hoje: a janela de 24 horas alcança o que o teste acabou de fazer, a qualquer hora.
	late := notify.Store{Pool: p.app, Projects: w.st, Now: at(0, 23)}
	for range 2 {
		w.ok(late.Scan(ctx))
	}
	if got := n(`kind = 'unblocked' AND user_id = $2 AND `+forProject, pid, w.diego); got != 1 {
		t.Errorf("bloqueio liberado: %d", got)
	}
	if n(`kind = 'weekly' AND user_id = $1`, w.ana) != 1 || n(`kind = 'weekly' AND user_id = $1`, w.bruno) != 0 || n(`kind = 'weekly' AND user_id = $1`, w.diego) != 0 {
		t.Error("semanal só para quem aprova e não desligou")
	}
	if n(`kind = 'team'`) != 1 {
		t.Error("uma mensagem por dia no canal da equipe")
	}
	if n(`user_id = $1`, w.root.ID) != 0 {
		t.Error("o root não recebe alertas")
	}
	ms, err := late.Messages(ctx, as(w.diego), w.diego, 50)
	w.ok(err)
	events := map[string]bool{}
	for _, m := range ms {
		if m.Recipient != "Diego Ramos" {
			t.Errorf("alerta de outra pessoa: %+v", m)
		}
		if m.Kind == notify.KindDaily {
			for _, it := range m.Items {
				if it.Project == "Alerta: projeto" && it.Activity == "Espera" {
					events[it.Event] = true
				}
			}
		}
	}
	if !events["assigned"] || events["overdue"] {
		t.Errorf("resumo do Diego: %v", events)
	}
	// Quase no prazo e depois do prazo.
	due := notify.Store{Pool: p.app, Projects: w.st, Now: at(40, 8)}
	w.ok(due.Scan(ctx))
	ms, err = due.Messages(ctx, as(w.carla), w.carla, 1)
	w.ok(err)
	if len(ms) != 1 || ms[0].Kind != notify.KindDaily {
		t.Fatalf("resumo da Carla: %+v", ms)
	}
	stalled := false
	for _, it := range ms[0].Items {
		stalled = stalled || it.Event == "stalled" && it.Project == "Alerta: projeto"
	}
	if !stalled {
		t.Errorf("projeto parado avisa o responsável: %+v", ms[0].Items)
	}

	stuckApproval(t, p, w, at)

	set := settings.Store{Pool: p.app}
	w.ok(set.SetTeams(ctx, settings.Actor{ID: w.fab}, false))
	w.want("sem mudança", set.SetTeams(ctx, settings.Actor{ID: w.fab}, false), settings.ErrNoChange)
	before := n(`kind = 'team'`)
	w.ok(w.st.Act(ctx, as(w.carla), pid, project.OpBlock, project.StatusInProgress, "Teste"))
	w.ok(notify.Store{Pool: p.app, Projects: w.st, Now: at(2, 8)}.Scan(ctx))
	if n(`kind = 'team'`) != before {
		t.Error("canal desligado não recebe")
	}
	w.ok(set.SetTeams(ctx, settings.Actor{ID: w.fab}, true))
	mustFail(t, p.app, "mudar alerta", `UPDATE pmo.outbox SET kind = 'daily'`)
	mustFail(t, p.app, "marcar como enviado", `INSERT INTO pmo.outbox (channel, kind, lang, items, dedupe_key, status) VALUES ('teams','team','pt-BR','[]','x','sent')`)
}

// stuckApproval cobre o plano F4.3: pedido que ninguém pode decidir avisa o solicitante e o administrador.
func stuckApproval(t *testing.T, p pools, w world, at func(days, hour int) func() time.Time) {
	ctx := context.Background()
	create := func(title string, approver int64) int64 {
		t.Helper()
		id, err := p.sent(t, as(w.carla), project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: title, Objective: "Objetivo", OwnerID: w.carla, ApproverID: approver, Due: w.due})
		w.ok(err)
		return id
	}
	// Ana tem Bruno como substituto; Bruno não tem ninguém.
	covered, stuck := create("Alerta: com substituto", w.ana), create("Alerta: sem saída", w.bruno)
	ident, byFab := identity.Store{Pool: p.app}, identity.Actor{ID: w.fab}
	setActive := func(id int64, active bool) {
		t.Helper()
		_, err := ident.SetActive(ctx, byFab, id, active)
		w.ok(err)
	}
	// warned roda a varredura num dia ainda sem resumo e diz quem foi avisado do pedido.
	warned := func(day int, projectID int64) map[int64]bool {
		t.Helper()
		var last int64
		w.ok(p.app.QueryRow(ctx, `SELECT coalesce(max(id), 0) FROM pmo.outbox`).Scan(&last))
		w.ok(notify.Store{Pool: p.app, Projects: w.st, Now: at(day, 8)}.Scan(ctx))
		out := map[int64]bool{}
		for _, id := range []int64{w.ana, w.bruno, w.carla, w.diego, w.fab, w.root.ID} {
			if count(t, p.app, `SELECT count(*) FROM pmo.outbox o, jsonb_array_elements(o.items) i WHERE o.id > $1 AND o.user_id = $2
				AND o.kind = 'daily' AND i->>'event' = 'no_approver' AND i->>'project_id' = $3::bigint::text`, last, id, projectID) > 0 {
				out[id] = true
			}
		}
		return out
	}
	if got := warned(41, stuck); len(got) != 0 {
		t.Errorf("Bruno pode decidir, ninguém é avisado: %v", got)
	}
	setActive(w.bruno, false)
	if got := warned(42, stuck); len(got) != 2 || !got[w.carla] || !got[w.fab] {
		t.Errorf("avisar só o solicitante e o administrador: %v", got)
	}
	// F4.3 §5: o administrador destrava com um substituto, mesmo com o aprovador sem acesso.
	w.want("substituto sem o papel", w.st.SetSubstitute(ctx, as(w.fab), w.bruno, w.diego), project.ErrSubstitute)
	w.want("o administrador indica a si mesmo", w.st.SetSubstitute(ctx, as(w.fab), w.bruno, w.fab), project.ErrSubstitute)
	w.want("sem pedido aguardando", w.st.SetSubstitute(ctx, as(w.fab), w.diego, w.ana), project.ErrSubstitute)
	w.want("Ana ainda não é substituta", w.st.Decide(ctx, as(w.ana), stuck, project.Approve, "Teste"), project.ErrNotApprover)
	brunoRow := func() (project.SubstituteRow, bool) {
		t.Helper()
		rows, err := w.st.Substitutes(ctx)
		w.ok(err)
		for _, r := range rows {
			if r.ApproverID == w.bruno {
				return r, true
			}
		}
		return project.SubstituteRow{}, false
	}
	r0, _ := brunoRow()
	w.ok(w.st.SetSubstitute(ctx, as(w.fab), w.bruno, w.ana))
	// Ana não decide o que ela mesma pediu: esse continua contado como parado; os outros não.
	own := count(t, p.app, `SELECT count(*) FROM pmo.projects WHERE approver_user_id = $1 AND status = 'pending_approval'
		AND $2 IN (requester_user_id, owner_user_id)`, w.bruno, w.ana)
	if r, ok := brunoRow(); !ok || r.ApproverOK || !r.CanSet || r0.Stuck <= own || r.Stuck != own {
		t.Errorf("pedidos parados: antes %d, depois %d, esperado %d", r0.Stuck, r.Stuck, own)
	}
	w.ok(w.st.Decide(ctx, as(w.ana), stuck, project.Approve, "Decidido pela substituta"))
	// Encerra os outros pedidos do Bruno, se houver, para testar a regra sem nenhum aguardando.
	rows, err := p.app.Query(ctx, `SELECT id FROM pmo.projects WHERE approver_user_id = $1 AND status = 'pending_approval'`, w.bruno)
	w.ok(err)
	left, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	w.ok(err)
	for _, id := range left {
		w.ok(w.st.Decide(ctx, w.root, id, project.Cancel, "Limpeza do teste"))
	}
	if r, ok := brunoRow(); !ok || r.ApproverOK || r.CanSet || r.SubstituteID != w.ana {
		t.Errorf("sem pedido aguardando, só remover: %+v %v", r, ok)
	}
	w.ok(w.st.RemoveSubstitute(ctx, as(w.fab), w.bruno))
	w.want("sem pedido, não aceita de novo", w.st.SetSubstitute(ctx, as(w.fab), w.bruno, w.ana), project.ErrSubstitute)
	if _, ok := brunoRow(); ok {
		t.Error("sem acesso, sem pedido e sem substituto não aparece")
	}
	setActive(w.bruno, true)
	setActive(w.ana, false)
	if got := warned(43, covered); len(got) != 0 {
		t.Errorf("o substituto pode decidir, ninguém é avisado: %v", got)
	}
	setActive(w.ana, true)
}
