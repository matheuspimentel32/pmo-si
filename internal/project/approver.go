package project

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"pmo-si/internal/identity"
)

// Troca do aprovador (10.3, plano F10).

// EvChangeApprover é o evento da troca. Muda quem decide: grava também quando dá certo.
const EvChangeApprover = "project.change_approver"

// ErrApproverChanged: o aprovador mudou desde que a tela foi aberta.
var ErrApproverChanged = errors.New("project: o aprovador mudou desde que a tela foi aberta")

// ChangeApprover troca o aprovador do pedido aguardando ou do projeto ativo, com motivo. Fazem a troca
// o aprovador atual, o substituto, o administrador que pode abrir o projeto e o root; quem cadastrou e
// o responsável, nunca (D1 = A). O novo aprovador segue as regras do cadastro (SD1, SD3) e a P5.
func (s Store) ChangeApprover(ctx context.Context, a Actor, id int64, seen string, seenApprover, newApprover int64, reason string) error {
	reason = strings.TrimSpace(CleanReason(reason))
	if newApprover <= 0 || !ValidReason(reason) {
		return ErrInvalid
	}
	d := map[string]string{"project_id": idText(id), "to_approver_id": idText(newApprover)}
	return s.run(ctx, a, EvChangeApprover, d, func(tx pgx.Tx) error {
		cur, err := s.lockFor(ctx, tx, a, id, OpChangeApprover, seen)
		if err != nil {
			return err
		}
		d["from_approver_id"] = idText(cur.approver)
		if cur.approver != seenApprover {
			return ErrApproverChanged
		}
		if cur.approver == newApprover {
			return ErrNoChange
		}
		if err := checkNewApprover(ctx, tx, a, cur.people, newApprover); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.projects SET approver_user_id = $2, updated_at = now() WHERE id = $1`, id, newApprover); err != nil {
			return err
		}
		return addHistory(ctx, tx, a, id, string(OpChangeApprover), cur.status, cur.status, reason,
			map[string]string{"from_approver_id": idText(cur.approver), "to_approver_id": idText(newApprover)})
	})
}

// checkNewApprover: não é quem cadastrou nem o responsável (SD1), tem o papel agora (SD3) e, se for o
// próprio ator, a autoatribuição está ligada (P5).
func checkNewApprover(ctx context.Context, tx pgx.Tx, a Actor, p people, approver int64) error {
	p.approver = approver
	if err := checkPeople(p); err != nil {
		return err
	}
	if err := identity.SelfAssignRule(ctx, tx, identity.Actor{ID: a.ID, BreakGlass: a.BreakGlass}, approver == a.ID); err != nil {
		return err
	}
	if err := lockPeople(ctx, tx, approver); err != nil {
		return err
	}
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT `+hasPerm("$1", "'project.approve'"), approver).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrApproverRole
	}
	return nil
}
