package itest

import (
	"context"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/auth"
	"pmo-si/internal/notify"
	"pmo-si/internal/project"
)

// commentFlow cobre o plano F7.2.
func commentFlow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	st := w.st
	elisa, _, err := users.BySubject(ctx, "elisa.faria")
	w.ok(err)
	id, _ := w.project("7.2: comentários")
	other, _ := w.project("7.2: outro projeto")

	for name, who := range map[string]int64{"leitor": elisa.ID, "administrador": w.fab} {
		w.want(name, st.AddComment(ctx, as(who), id, "oi"), project.ErrNotCommenter)
	}
	if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'project.comment' AND result = 'denied' AND detail->>'reason' = 'not_commenter'`); n != 2 {
		t.Errorf("recusas registradas: %d", n)
	}
	for _, bad := range []string{"", "  \n ", "a\x00b", strings.Repeat("a", 2001)} {
		w.want("texto inválido", st.AddComment(ctx, as(w.diego), id, bad), project.ErrComment)
	}
	w.want("projeto inexistente", st.AddComment(ctx, as(w.diego), 999999, "x"), project.ErrNotFound)
	w.ok(st.AddComment(ctx, as(w.diego), id, "  Primeiro\r\nlinha 2 "))
	w.ok(st.AddComment(ctx, as(w.ana), id, "Segundo"))
	w.ok(st.AddComment(ctx, w.root, id, "Do root"))
	list, err := st.Comments(ctx, id, 0)
	w.ok(err)
	if len(list) != 3 || list[0].Body != "Primeiro\nlinha 2" || list[0].Author != "Diego Ramos" || !list[2].BreakGlass {
		t.Fatalf("lista: %+v", list)
	}
	if last, err := st.Comments(ctx, id, 2); err != nil || len(last) != 2 || last[0].Body != "Segundo" {
		t.Errorf("últimos 2: %+v %v", last, err)
	}

	// Resumo do dia: Carla (responsável e solicitante) recebe um item só; quem escreveu, nenhum.
	n := notify.Store{Pool: p.app, Projects: st, Now: func() time.Time {
		return project.Today(time.Now()).Add(26 * time.Hour) // 23h de hoje em São Paulo: a janela de 24 h alcança o teste a qualquer hora
	}}
	if _, err := p.mig.Exec(ctx, `ALTER TABLE pmo.outbox DISABLE TRIGGER USER; DELETE FROM pmo.outbox; ALTER TABLE pmo.outbox ENABLE TRIGGER USER`); err != nil {
		t.Fatal(err)
	}
	w.ok(n.Scan(ctx))
	got := func(user int64) int {
		return count(t, p.app, `SELECT count(*) FROM pmo.outbox o, jsonb_array_elements(o.items) i
			WHERE o.user_id = $1 AND i->>'event' = 'comment' AND i->>'project_id' = $2`, user, itoa(id))
	}
	if got(w.carla) != 1 || got(w.diego) != 0 {
		t.Errorf("resumo: carla %d, diego %d", got(w.carla), got(w.diego))
	}

	w.want("remover de outra pessoa", st.RemoveComment(ctx, as(w.ana), id, list[0].ID), project.ErrNotAuthor)
	w.want("remover por outro projeto", st.RemoveComment(ctx, as(w.diego), other, list[0].ID), project.ErrNotFound)
	w.ok(st.Act(ctx, as(w.carla), id, project.OpComplete, project.StatusInProgress, "Fim"))
	w.ok(st.Act(ctx, as(w.carla), id, project.OpArchive, project.StatusDone, ""))
	w.want("arquivado", st.AddComment(ctx, as(w.diego), id, "x"), project.ErrStatus)
	w.ok(st.RemoveComment(ctx, as(w.diego), id, list[0].ID))
	w.want("remover de novo", st.RemoveComment(ctx, as(w.diego), id, list[0].ID), project.ErrNoChange)
	w.ok(st.RemoveComment(ctx, w.root, id, list[1].ID))
	if n := count(t, p.app, `SELECT count(*) FROM pmo.project_comments WHERE project_id = $1 AND body IS NULL AND removed_at IS NOT NULL`, id); n != 2 {
		t.Errorf("removidos: %d", n)
	}
	if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type LIKE 'project.comment%' AND detail::text ~ 'Primeiro|Segundo'`); n != 0 {
		t.Error("texto do comentário no log")
	}
	mustFail(t, p.app, "editar comentário", `UPDATE pmo.project_comments SET body = 'outro' WHERE removed_at IS NULL`)
	mustFail(t, p.app, "restaurar comentário", `UPDATE pmo.project_comments SET body = 'volta', removed_at = NULL, removed_by = NULL WHERE removed_at IS NOT NULL`)
	mustFail(t, p.mig, "apagar comentário", `DELETE FROM pmo.project_comments`)
}
