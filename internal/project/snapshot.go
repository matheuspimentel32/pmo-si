package project

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Retrato diário (funcionalidade 2.1, plano F2.1): a "foto" do andamento de cada projeto.

// Snapshot é o retrato de um dia. Os números são pesos somados das atividades.
type Snapshot struct {
	Day     time.Time
	Total   int // tudo o que há para fazer
	Planned int // o que tinha prazo até o dia
	Done    int // o que estava concluído
}

// maxSnapshots limita o gráfico aos dias mais recentes (cerca de dois anos).
const maxSnapshots = 730

// TakeSnapshots grava ou refaz o retrato de hoje dos projetos ativos (S1). Os dias anteriores não
// mudam: o banco recusa. O dia é o do banco, no fuso de São Paulo, o mesmo da trava (S3).
func (s Store) TakeSnapshots(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO pmo.project_snapshots
		(project_id, snapshot_date, total_weight, planned_weight, done_weight)
		SELECT p.id, d.today, coalesce(sum(a.weight), 0),
		       coalesce(sum(a.weight) FILTER (WHERE a.due_date <= d.today), 0),
		       coalesce(sum(a.weight) FILTER (WHERE a.status = 'done'), 0)
		FROM (SELECT (now() AT TIME ZONE 'America/Sao_Paulo')::date AS today) d
		CROSS JOIN pmo.projects p
		LEFT JOIN pmo.activities a ON a.project_id = p.id AND a.removed_at IS NULL
		WHERE p.status = ANY($1) AND NOT p.archived
		GROUP BY p.id, d.today
		ON CONFLICT (project_id, snapshot_date) DO UPDATE SET total_weight = EXCLUDED.total_weight,
			planned_weight = EXCLUDED.planned_weight, done_weight = EXCLUDED.done_weight, taken_at = now()`, underway)
	return err
}

// Snapshots lista os retratos do projeto, do mais antigo ao mais novo.
func (s Store) Snapshots(ctx context.Context, projectID int64) ([]Snapshot, error) {
	rows, err := s.Pool.Query(ctx, `SELECT * FROM (
		SELECT snapshot_date, total_weight, planned_weight, done_weight FROM pmo.project_snapshots
		WHERE project_id = $1 ORDER BY snapshot_date DESC LIMIT $2) x ORDER BY snapshot_date`, projectID, maxSnapshots)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Snapshot])
}

// recentSnapshots é quantos retratos por projeto o Início usa.
const recentSnapshots = 90

// RecentSnapshots lista os últimos retratos de cada projeto, do mais antigo ao mais novo.
func (s Store) RecentSnapshots(ctx context.Context, ids []int64) (map[int64][]Snapshot, error) {
	rows, err := s.Pool.Query(ctx, `SELECT i.id, x.* FROM unnest($1::bigint[]) AS i(id) CROSS JOIN LATERAL (
		SELECT snapshot_date, total_weight, planned_weight, done_weight FROM pmo.project_snapshots
		WHERE project_id = i.id ORDER BY snapshot_date DESC LIMIT $2) x ORDER BY i.id, x.snapshot_date`, ids, recentSnapshots)
	if err != nil {
		return nil, err
	}
	out := map[int64][]Snapshot{}
	var id int64
	var sn Snapshot
	_, err = pgx.ForEachRow(rows, []any{&id, &sn.Day, &sn.Total, &sn.Planned, &sn.Done}, func() error {
		out[id] = append(out[id], sn)
		return nil
	})
	return out, err
}
