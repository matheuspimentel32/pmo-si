package project

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// Meus itens e Início (funcionalidade 1.5, plano F1.5). Só leitura.
// O id do usuário vem sempre da sessão, nunca da URL.

// MyActivity é uma atividade com o projeto dela.
type MyActivity struct {
	Activity
	ProjectID     int64
	ProjectTitle  string
	ProjectStatus string
}

// Agenda são as minhas atividades agrupadas pelo prazo.
type Agenda struct {
	Late  []MyActivity // venceram antes de hoje
	Week  []MyActivity // de hoje até domingo (S1)
	Later []MyActivity
}

// Pending são as atrasadas e as desta semana, nessa ordem.
func (a Agenda) Pending() []MyActivity {
	out := make([]MyActivity, 0, len(a.Late)+len(a.Week))
	return append(append(out, a.Late...), a.Week...)
}

// weekEnd é o domingo da semana de today (no domingo, o próprio dia).
func weekEnd(today time.Time) time.Time {
	return today.AddDate(0, 0, (7-int(today.Weekday()))%7)
}

// GroupByDue separa as atividades pelo prazo e mantém a ordem recebida.
func GroupByDue(items []MyActivity, today time.Time) Agenda {
	var a Agenda
	end := weekEnd(today)
	for _, it := range items {
		switch {
		case it.Late(today):
			a.Late = append(a.Late, it)
		case !it.Due.After(end):
			a.Week = append(a.Week, it)
		default:
			a.Later = append(a.Later, it)
		}
	}
	return a
}

// MyActivities lista as atividades abertas da pessoa em projetos ativos (S2, S3), por prazo e título (S6).
func (s Store) MyActivities(ctx context.Context, userID int64) ([]MyActivity, error) {
	rows, err := s.Pool.Query(ctx, myActivitySelect+`WHERE a.assignee_user_id = $1 AND a.removed_at IS NULL
		AND a.status <> 'done' AND p.status = ANY($2) AND NOT p.archived
		ORDER BY a.due_date, lower(a.title), a.id`, userID, active)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, collectMyActivity)
}

const myActivitySelect = `SELECT a.id, a.stage_id, a.title, a.assignee_user_id, u.display_name,
	a.due_date, a.status, a.weight, a.version, coalesce(a.reference, ''), p.id, p.title, p.status
	FROM pmo.activities a
	JOIN pmo.users u    ON u.id = a.assignee_user_id
	JOIN pmo.projects p ON p.id = a.project_id `

func collectMyActivity(row pgx.CollectableRow) (MyActivity, error) {
	var m MyActivity
	err := row.Scan(&m.ID, &m.StageID, &m.Title, &m.AssigneeID, &m.AssigneeName, &m.Due, &m.Status,
		&m.Weight, &m.Version, &m.Reference, &m.ProjectID, &m.ProjectTitle, &m.ProjectStatus)
	return m, err
}

// MyProject é um projeto de que a pessoa participa, com o resumo do Início (8.4).
type MyProject struct {
	Project
	Health      Health // vazia fora de Em andamento
	Done, Total int    // atividades concluídas e todas
	NextTitle   string // próxima atividade aberta; vazio = nenhuma
	NextDue     time.Time
}

// Attention diz se o projeto pede atenção: pausado, bloqueado ou com saúde diferente de verde.
func (m MyProject) Attention() bool {
	return m.Status == StatusPaused || m.Status == StatusBlocked || !m.Health.OK()
}

// MyProjects lista os projetos não encerrados de que a pessoa participa ou para os quais foi adicionada;
// o root vê todos (S5 do plano F8). Primeiro os que pedem atenção, depois por prazo.
func (s Store) MyProjects(ctx context.Context, a Actor) ([]MyProject, error) {
	mine := fill(`({root} OR `+participantSQL+` OR `+addedSQL+`)`, "p", "$1::bigint", "$2::boolean")
	rows, err := s.Pool.Query(ctx, projectSelect+`WHERE NOT p.archived AND p.status <> ALL($3)
		AND `+Visible("p", "$1::bigint", "$2::boolean")+` AND `+mine+`
		ORDER BY p.due_date, lower(p.title), p.id LIMIT $4`, a.ID, a.BreakGlass, closed, MaxList)
	if err != nil {
		return nil, err
	}
	projects, err := pgx.CollectRows(rows, collectProject)
	if err != nil {
		return nil, err
	}
	healths, err := s.Healths(ctx, projects)
	if err != nil {
		return nil, err
	}
	out := make([]MyProject, len(projects))
	index := map[int64]int{}
	ids := make([]int64, len(projects))
	for i, p := range projects {
		out[i], index[p.ID], ids[i] = MyProject{Project: p, Health: healths[p.ID]}, i, p.ID
	}
	if err := s.fillProgress(ctx, ids, index, out); err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(x, y MyProject) int {
		if x.Attention() == y.Attention() {
			return 0
		}
		if x.Attention() {
			return -1
		}
		return 1
	})
	return out, nil
}

// fillProgress conta as atividades e acha a próxima aberta de cada projeto.
func (s Store) fillProgress(ctx context.Context, ids []int64, index map[int64]int, out []MyProject) error {
	rows, err := s.Pool.Query(ctx, `SELECT a.project_id, count(*) FILTER (WHERE a.status = 'done'), count(*),
		coalesce((array_agg(a.title ORDER BY a.due_date, a.id) FILTER (WHERE a.status <> 'done'))[1], ''),
		coalesce(min(a.due_date) FILTER (WHERE a.status <> 'done'), 'epoch'::date)
		FROM pmo.activities a WHERE a.project_id = ANY($1) AND a.removed_at IS NULL GROUP BY a.project_id`, ids)
	if err != nil {
		return err
	}
	var id int64
	var m MyProject
	_, err = pgx.ForEachRow(rows, []any{&id, &m.Done, &m.Total, &m.NextTitle, &m.NextDue}, func() error {
		p := &out[index[id]]
		p.Done, p.Total, p.NextTitle, p.NextDue = m.Done, m.Total, m.NextTitle, m.NextDue
		return nil
	})
	return err
}
