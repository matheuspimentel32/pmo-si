package project

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"pmo-si/internal/identity"
	"pmo-si/internal/settings"
)

// Modelos de projeto (2.4), chave do Jira (3.4) e troca do responsável.

const (
	EvTemplateApply = "project.template_apply"
	EvJira          = "project.jira"
	EvChangeOwner   = "project.change_owner"
)

func init() {
	breakGlassMarked[EvTemplateApply] = true
	breakGlassMarked[EvJira] = true
}

// ErrHasStages: o modelo só entra em projeto que ainda não tem etapas.
var ErrHasStages = errors.New("project: o projeto já tem etapas")

// ErrOwnerChanged: o responsável mudou desde que a tela foi aberta.
var ErrOwnerChanged = errors.New("project: o responsável mudou desde que a tela foi aberta")

// ApplyTemplate cria as etapas do modelo no projeto vazio.
func (s Store) ApplyTemplate(ctx context.Context, a Actor, projectID, templateID int64) error {
	return s.changePlan(ctx, a, projectID, EvTemplateApply, func(tx pgx.Tx, h planHistory) error {
		var name string
		var stages []string
		err := tx.QueryRow(ctx, `SELECT name, stages FROM pmo.project_templates WHERE id = $1 AND active`, templateID).Scan(&name, &stages)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalid
		}
		if err != nil {
			return err
		}
		var has bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pmo.stages WHERE project_id = $1 AND removed_at IS NULL)`,
			projectID).Scan(&has); err != nil {
			return err
		}
		if has {
			return ErrHasStages
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pmo.stages (project_id, name, position)
			SELECT $1, s.name, s.pos FROM unnest($2::text[]) WITH ORDINALITY AS s(name, pos)`, projectID, stages); err != nil {
			return err
		}
		return h.add(ctx, tx, "", map[string]string{"template_id": idText(templateID), "item": name})
	})
}

// SetJiraKey muda a chave do ticket do projeto; vazia, tira.
func (s Store) SetJiraKey(ctx context.Context, a Actor, projectID int64, key string) error {
	key, ok := settings.CleanJiraKey(key)
	if !ok {
		return ErrInvalid
	}
	return s.changePlan(ctx, a, projectID, EvJira, func(tx pgx.Tx, h planHistory) error {
		var cur string
		if err := tx.QueryRow(ctx, `SELECT coalesce(jira_key, '') FROM pmo.projects WHERE id = $1`, projectID).Scan(&cur); err != nil {
			return err
		}
		if cur == key {
			return ErrNoChange
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.projects SET jira_key = nullif($2, ''), updated_at = now() WHERE id = $1`,
			projectID, key); err != nil {
			return err
		}
		return h.add(ctx, tx, "", map[string]string{"from_jira": cur, "to_jira": key})
	})
}

// ChangeOwner troca o responsável do projeto ativo, com motivo. Fazem a troca o responsável atual,
// o aprovador indicado (ou o substituto dele) e o root. Valem as mesmas regras do cadastro: o novo
// responsável precisa do papel e não pode ser o aprovador (SD1, SD3); indicar a si mesmo segue a P5.
func (s Store) ChangeOwner(ctx context.Context, a Actor, id int64, seen string, seenOwner, newOwner int64, reason string) error {
	reason = strings.TrimSpace(CleanReason(reason))
	if newOwner <= 0 || !ValidReason(reason) {
		return ErrInvalid
	}
	d := map[string]string{"project_id": idText(id), "to_owner_id": idText(newOwner)}
	return s.run(ctx, a, EvChangeOwner, d, func(tx pgx.Tx) error {
		cur, err := s.lockFor(ctx, tx, a, id, OpChangeOwner, seen)
		if err != nil {
			return err
		}
		d["from_owner_id"] = idText(cur.owner)
		if cur.owner != seenOwner {
			return ErrOwnerChanged
		}
		if cur.owner == newOwner {
			return ErrNoChange
		}
		if newOwner == cur.approver {
			return ErrSoD
		}
		if err := identity.SelfAssignRule(ctx, tx, identity.Actor{ID: a.ID, BreakGlass: a.BreakGlass}, newOwner == a.ID); err != nil {
			return err
		}
		if err := lockPeople(ctx, tx, newOwner); err != nil {
			return err
		}
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT `+hasPerm("$1", "'project.manage'"), newOwner).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrOwnerRole
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.projects SET owner_user_id = $2, updated_at = now() WHERE id = $1`, id, newOwner); err != nil {
			return err
		}
		return addHistory(ctx, tx, a, id, string(OpChangeOwner), cur.status, cur.status, reason,
			map[string]string{"from_assignee_id": idText(cur.owner), "to_assignee_id": idText(newOwner)})
	})
}
