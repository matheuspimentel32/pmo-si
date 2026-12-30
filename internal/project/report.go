package project

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// MaxReport limita o relatório de atividades (S5 do plano F3.1).
const MaxReport = 5000

// ActivityReport lista as atividades dos projetos ativos que viewer pode abrir, por projeto e prazo.
func (s Store) ActivityReport(ctx context.Context, viewer Actor) ([]MyActivity, error) {
	rows, err := s.Pool.Query(ctx, myActivitySelect+`WHERE a.removed_at IS NULL AND p.status = ANY($1) AND NOT p.archived
		AND `+Visible("p", "$3::bigint", "$4::boolean")+`
		ORDER BY lower(p.title), p.id, a.due_date, a.id LIMIT $2`, underway, MaxReport, viewer.ID, viewer.BreakGlass)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, collectMyActivity)
}
