package itest

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"pmo-si/internal/project"
)

// Activity é uma atividade sintética. O prazo é relativo a hoje (negativo = atrasada, se aberta).
type Activity struct {
	Title, Assignee, Status string
	DueInDays, Weight       int
}

// Stage é uma etapa sintética com as atividades dela.
type Stage struct {
	Name       string
	Activities []Activity
}

// fixturePlans são as etapas e atividades do seed, pelo título do projeto (S10 da F1.4).
var fixturePlans = map[string][]Stage{
	"Revisão trimestral de acessos privilegiados": {
		{"Levantamento", []Activity{
			{"Exportar a lista de contas administrativas", "diego.ramos", project.ActivityDone, -5, 1},
			{"Confirmar o dono de cada conta", "carla.nunes", project.ActivityInProgress, 5, 2},
		}},
		{"Revisão", []Activity{
			{"Revisar acessos com os gestores", "ana.prado", project.ActivityTodo, 20, 3},
			{"Remover acessos sem uso", "diego.ramos", project.ActivityTodo, 40, 2},
		}},
	},
	"Implantação de MFA na VPN": {
		{"Piloto", []Activity{
			{"Escolher o grupo piloto", "diego.ramos", project.ActivityDone, -8, 1},
			{"Configurar o segundo fator no piloto", "carla.nunes", project.ActivityInProgress, -2, 2},
		}},
		{"Implantação", []Activity{
			{"Liberar o novo cliente de VPN", "diego.ramos", project.ActivityBlocked, 10, 2},
			{"Desligar o acesso sem segundo fator", "diego.ramos", project.ActivityTodo, 25, 1},
		}},
	},
	"Hardening de servidores Linux": {
		{"Preparação", []Activity{
			{"Definir a configuração de referência", "carla.nunes", project.ActivityDone, -15, 1},
			{"Aplicar em um servidor de teste", "diego.ramos", project.ActivityTodo, 10, 1},
		}},
		{"Aplicação", nil},
	},
}

// applyPlans grava etapas e atividades nos projetos ativos do seed que ainda não têm nenhuma etapa.
func applyPlans(ctx context.Context, tx pgx.Tx, ids map[string]int64, today time.Time) error {
	for _, p := range fixtureProjects {
		stages, ok := fixturePlans[p.Title]
		if !ok {
			continue
		}
		var projectID int64
		var status string
		err := tx.QueryRow(ctx, `SELECT id, status FROM pmo.projects p WHERE title = $1
			AND status IN ('in_progress', 'paused', 'blocked')
			AND NOT EXISTS (SELECT 1 FROM pmo.stages s WHERE s.project_id = p.id)
			ORDER BY id LIMIT 1`, p.Title).Scan(&projectID, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			continue // já tem etapas ou não está ativo
		}
		if err != nil {
			return err
		}
		for i, st := range stages {
			if err := insertStage(ctx, tx, ids, projectID, i+1, st, today); err != nil {
				return fmt.Errorf("etapa %q: %w", st.Name, err)
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pmo.project_history
			(project_id, actor_user_id, action, from_status, to_status, detail)
			VALUES ($1, $2, $3, $4, $4, '{"seed": "true"}')`, projectID, ids[p.Owner], project.ActSeed, status); err != nil {
			return err
		}
		// Retratos sintéticos dos 20 dias anteriores: a atividade concluída conta desde o prazo dela.
		if _, err := tx.Exec(ctx, `INSERT INTO pmo.project_snapshots
			(project_id, snapshot_date, total_weight, planned_weight, done_weight)
			SELECT $1, d::date, sum(weight), coalesce(sum(weight) FILTER (WHERE due_date <= d), 0),
			       coalesce(sum(weight) FILTER (WHERE status = 'done' AND due_date <= d), 0)
			FROM generate_series($2::date - 20, $2::date - 1, interval '1 day') d, pmo.activities
			WHERE project_id = $1 GROUP BY d ON CONFLICT DO NOTHING`, projectID, today); err != nil {
			return err
		}
	}
	return nil
}

func insertStage(ctx context.Context, tx pgx.Tx, ids map[string]int64, projectID int64, pos int, st Stage, today time.Time) error {
	var stageID int64
	if err := tx.QueryRow(ctx, `INSERT INTO pmo.stages (project_id, name, position) VALUES ($1, $2, $3) RETURNING id`,
		projectID, st.Name, pos).Scan(&stageID); err != nil {
		return err
	}
	for _, a := range st.Activities {
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO pmo.activities
			(project_id, stage_id, title, assignee_user_id, due_date, status, weight) VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
			projectID, stageID, a.Title, ids[a.Assignee], today.AddDate(0, 0, a.DueInDays), a.Status, a.Weight).Scan(&id); err != nil {
			return err
		}
		if a.Status != project.ActivityDone {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pmo.activity_evidence (activity_id, activity_version, comment, created_by)
			VALUES ($1, 1, 'Conferido com a equipe (exemplo).', $2)`, id, ids[a.Assignee]); err != nil {
			return err
		}
	}
	return nil
}

// applyDependencies liga atividades sintéticas do projeto de MFA (2.2), só se ainda não houver nenhuma dependência.
func applyDependencies(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `WITH acts AS (
		SELECT a.id, a.title FROM pmo.activities a JOIN pmo.projects p ON p.id = a.project_id
		WHERE p.title = 'Implantação de MFA na VPN' AND a.removed_at IS NULL AND a.status <> 'done')
		INSERT INTO pmo.dependencies (activity_id, kind, blocking_activity_id, external_party, note)
		SELECT w.id, 'activity', b.id, NULL::text, NULL::text FROM acts w, acts b
		WHERE w.title = 'Desligar o acesso sem segundo fator' AND b.title = 'Liberar o novo cliente de VPN'
		  AND NOT EXISTS (SELECT 1 FROM pmo.dependencies)
		UNION ALL
		SELECT id, 'external', NULL, 'Fornecedor da VPN', 'Aguardando a versão nova do cliente.' FROM acts
		WHERE title = 'Liberar o novo cliente de VPN' AND NOT EXISTS (SELECT 1 FROM pmo.dependencies)`)
	return err
}
