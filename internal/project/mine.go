package project

import (
	"context"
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
	a.due_date, a.status, a.weight, a.version, coalesce(a.jira_key, ''), p.id, p.title, p.status
	FROM pmo.activities a
	JOIN pmo.users u    ON u.id = a.assignee_user_id
	JOIN pmo.projects p ON p.id = a.project_id `

func collectMyActivity(row pgx.CollectableRow) (MyActivity, error) {
	var m MyActivity
	err := row.Scan(&m.ID, &m.StageID, &m.Title, &m.AssigneeID, &m.AssigneeName, &m.Due, &m.Status,
		&m.Weight, &m.Version, &m.JiraKey, &m.ProjectID, &m.ProjectTitle, &m.ProjectStatus)
	return m, err
}

// Attention é um projeto parado (pausado ou bloqueado) ou em andamento com saúde diferente de verde.
type Attention struct {
	Project
	Health Health // vazia quando o projeto está pausado ou bloqueado
}

// needsAttention diz se o projeto entra no bloco do Início.
func needsAttention(p Project, h Health) bool { return p.Status != StatusInProgress || !h.OK() }

// NeedsAttention lista os projetos ativos da pessoa (responsável, aprovadora ou com atividade
// aberta: D2 = A da 1.5) que precisam de atenção.
func (s Store) NeedsAttention(ctx context.Context, userID int64) ([]Attention, error) {
	rows, err := s.Pool.Query(ctx, projectSelect+`WHERE p.status = ANY($2) AND NOT p.archived
		AND (p.owner_user_id = $1 OR p.approver_user_id = $1 OR EXISTS (SELECT 1 FROM pmo.activities a
			WHERE a.project_id = p.id AND a.assignee_user_id = $1 AND a.removed_at IS NULL AND a.status <> 'done'))
		ORDER BY p.due_date, lower(p.title), p.id`, userID, active)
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
	var out []Attention
	for _, p := range projects {
		if h := healths[p.ID]; needsAttention(p, h) {
			out = append(out, Attention{Project: p, Health: h})
		}
	}
	return out, nil
}
