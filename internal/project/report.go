package project

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// MaxReport limita o relatório de atividades (S5 do plano F3.1).
const MaxReport = 5000

// ActivityReport lista as atividades dos projetos ativos, por projeto e prazo.
func (s Store) ActivityReport(ctx context.Context) ([]MyActivity, error) {
	rows, err := s.Pool.Query(ctx, myActivitySelect+`WHERE a.removed_at IS NULL AND p.status = ANY($1) AND NOT p.archived
		ORDER BY lower(p.title), p.id, a.due_date, a.id LIMIT $2`, active, MaxReport)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, collectMyActivity)
}
