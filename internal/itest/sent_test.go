package itest

import (
	"context"
	"testing"

	"pmo-si/internal/project"
)

// fill põe uma atividade provisória no rascunho, porque o envio exige uma (F11, 11.4). A função
// devolvida a retira. Direto no banco: histórico e trilha ficam só com o que cada teste faz.
func (p pools) fill(t *testing.T, id, assignee int64) (undo func()) {
	t.Helper()
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := p.app.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	const name = "Provisória do teste"
	exec(`WITH s AS (INSERT INTO pmo.stages (project_id, name, position) VALUES ($1, $2, 99) RETURNING id)
		INSERT INTO pmo.activities (project_id, stage_id, title, assignee_user_id, due_date)
		SELECT $1, s.id, $2, $3, current_date + 1 FROM s`, id, name, assignee)
	return func() {
		t.Helper()
		exec(`UPDATE pmo.activities SET removed_at = now() WHERE project_id = $1 AND title = $2 AND removed_at IS NULL`, id, name)
		exec(`UPDATE pmo.stages SET removed_at = now() WHERE project_id = $1 AND name = $2 AND removed_at IS NULL`, id, name)
	}
}

// sent cadastra o projeto e o envia para aprovação, com o plano vazio.
func (p pools) sent(t *testing.T, a project.Actor, in project.Input) (int64, error) {
	t.Helper()
	st := project.Store{Pool: p.app}
	id, err := st.Create(context.Background(), a, in)
	if err != nil {
		return 0, err
	}
	defer p.fill(t, id, in.OwnerID)()
	return id, st.Submit(context.Background(), a, id)
}
