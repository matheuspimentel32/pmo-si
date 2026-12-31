package itest

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"pmo-si/internal/project"
)

// Project é um projeto sintético (spec §2: cerca de 8 projetos em estados variados).
// As pessoas são subjects de Users; o seed grava direto no banco, sem as regras de transição (S11).
type Project struct {
	Title, Objective           string
	Requester, Owner, Approver string
	Status                     string
	DueInDays                  int
}

// fixtureProjects do seed. Respeitam a separação de funções: aprovador ≠ solicitante e ≠ responsável.
var fixtureProjects = []Project{
	{"Revisão trimestral de acessos privilegiados", "Revisar contas administrativas e remover acessos sem uso.",
		"carla.nunes", "carla.nunes", "ana.prado", project.StatusInProgress, 45},
	{"Implantação de MFA na VPN", "Exigir segundo fator em todo acesso remoto.",
		"diego.ramos", "diego.ramos", "bruno.teles", project.StatusInProgress, 20},
	{"Inventário de ativos em nuvem", "Levantar contas, serviços e responsáveis em nuvem.",
		"carla.nunes", "diego.ramos", "ana.prado", project.StatusPending, 90},
	{"Política de classificação da informação", "Publicar a política e o guia de rotulagem.",
		"ana.prado", "carla.nunes", "bruno.teles", project.StatusPending, 60},
	{"Teste de restauração de backup", "Restaurar uma amostra de sistemas críticos e medir o tempo.",
		"diego.ramos", "carla.nunes", "ana.prado", project.StatusDraft, 30},
	{"Campanha de conscientização sobre phishing", "Simulações mensais e trilha de treinamento.",
		"bruno.teles", "diego.ramos", "ana.prado", project.StatusPaused, 75},
	{"Hardening de servidores Linux", "Aplicar a linha de base de configuração segura.",
		"carla.nunes", "carla.nunes", "bruno.teles", project.StatusBlocked, 15},
	{"Plano de resposta a incidentes", "Atualizar o plano e fazer um exercício de mesa.",
		"diego.ramos", "diego.ramos", "ana.prado", project.StatusDone, -10},
	{"Troca do antivírus legado", "Substituir a ferramenta atual por outra solução.",
		"ana.prado", "diego.ramos", "bruno.teles", project.StatusRejected, 120},
	{"Auditoria de regras de firewall 2025", "Revisar e remover regras sem uso nos firewalls de borda.",
		"carla.nunes", "carla.nunes", "ana.prado", project.StatusDone, -60},
}

// archivedSeed são os projetos do seed que já nascem arquivados (S8 da F1.3).
var archivedSeed = map[string]bool{"Auditoria de regras de firewall 2025": true}

// Substitute do seed: Bruno substitui Ana (definido pelo administrador Fábio).
var Substitute = struct{ Approver, Substitute, By string }{"ana.prado", "bruno.teles", "fabio.lins"}

// approvedStatus tem linha de base (CHECK da migração 0003).
var approvedStatus = map[string]bool{
	project.StatusInProgress: true, project.StatusPaused: true, project.StatusBlocked: true, project.StatusDone: true,
}

// applyProjects grava os projetos que ainda não existem (pelo título), cada um com uma linha de histórico.
func applyProjects(ctx context.Context, tx pgx.Tx, now time.Time) (int, error) {
	ids, err := userIDs(ctx, tx)
	if err != nil {
		return 0, err
	}
	today := project.Today(now)
	created := 0
	for _, p := range fixtureProjects {
		due := today.AddDate(0, 0, p.DueInDays)
		var baseline *time.Time
		if approvedStatus[p.Status] {
			baseline = &due
		}
		var id int64
		err := tx.QueryRow(ctx, `INSERT INTO pmo.projects
			(title, objective, requester_user_id, owner_user_id, approver_user_id, due_date, baseline_due_date, status, archived)
			SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9
			WHERE NOT EXISTS (SELECT 1 FROM pmo.projects WHERE title = $1)
			RETURNING id`,
			p.Title, p.Objective, ids[p.Requester], ids[p.Owner], ids[p.Approver], due, baseline, p.Status, archivedSeed[p.Title]).Scan(&id)
		if err == pgx.ErrNoRows {
			continue // já existe
		}
		if err != nil {
			return 0, fmt.Errorf("projeto %q: %w", p.Title, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pmo.project_history (project_id, actor_user_id, action, to_status, detail)
			VALUES ($1, $2, $3, $4, '{"seed": "true"}')`, id, ids[p.Requester], project.ActSeed, p.Status); err != nil {
			return 0, err
		}
		if err := insertRisk(ctx, tx, id, fixtureRisks[p.Title]); err != nil {
			return 0, err
		}
		if err := insertDetails(ctx, tx, id, fixtureDetails[p.Title]); err != nil {
			return 0, err
		}
		created++
	}
	if err := applyPlans(ctx, tx, ids, today); err != nil {
		return 0, err
	}
	if err := applyDependencies(ctx, tx); err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO pmo.approver_substitutes (approver_user_id, substitute_user_id, updated_by)
		VALUES ($1, $2, $3) ON CONFLICT (approver_user_id) DO NOTHING`,
		ids[Substitute.Approver], ids[Substitute.Substitute], ids[Substitute.By])
	return created, err
}

// userIDs lê os ids dos usuários sintéticos pelo subject.
func userIDs(ctx context.Context, tx pgx.Tx) (map[string]int64, error) {
	ids := map[string]int64{}
	for _, u := range fixtureUsers {
		var id int64
		if err := tx.QueryRow(ctx, `SELECT id FROM pmo.users WHERE subject = $1`, u.Subject).Scan(&id); err != nil {
			return nil, fmt.Errorf("usuário %s: %w", u.Subject, err)
		}
		ids[u.Subject] = id
	}
	return ids, nil
}
