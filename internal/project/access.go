package project

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"pmo-si/internal/audit"
)

// Acesso por projeto (8.3, plano F8): aberto ou restrito, com pessoas e grupos que acompanham.
// A lista não dá papel nem permissão; a rota continua exigindo project.view.

// Níveis de quem foi adicionado (texto igual ao CHECK da 0020).
const (
	LevelView    = "view"
	LevelComment = "comment"
)

const maxAccess = 200 // linhas por projeto

// Eventos de segurança e ações do histórico: só ids e códigos.
const (
	EvAccessVisibility = "project.access_visibility"
	EvAccessSet        = "project.access_set"
	EvAccessRemove     = "project.access_remove"
)

// AllowAccess é a chave de Allowed para mudar quem acessa o projeto.
const AllowAccess = "access"

// ErrNotAccessManager: o ator não pode mudar o acesso nesta fase do projeto.
var ErrNotAccessManager = errors.New("project: sem permissão para mudar o acesso do projeto")

// ErrAccessLimit: a lista chegou ao limite.
var ErrAccessLimit = errors.New("project: limite de pessoas e grupos no projeto")

func init() {
	for _, ev := range []string{EvAccessVisibility, EvAccessSet, EvAccessRemove} {
		securityOnSuccess[ev] = true
	}
}

// fill troca os marcadores. Só recebe trechos fixos do código (apelido, coluna ou $n), nunca entrada da tela.
func fill(sql, alias, user, root string) string {
	return strings.NewReplacer("{p}", alias, "{u}", user, "{root}", root).Replace(sql)
}

// participantSQL: quem cadastrou, responsável, aprovador, substituto e quem tem atividade.
const participantSQL = `({u} IN ({p}.requester_user_id, {p}.owner_user_id, {p}.approver_user_id)
	OR EXISTS (SELECT 1 FROM pmo.approver_substitutes vis_sb
		WHERE vis_sb.approver_user_id = {p}.approver_user_id AND vis_sb.substitute_user_id = {u})
	OR EXISTS (SELECT 1 FROM pmo.activities vis_a
		WHERE vis_a.project_id = {p}.id AND vis_a.assignee_user_id = {u} AND vis_a.removed_at IS NULL))`

// addedSQL: pessoa ou grupo da lista de acesso, que só vale depois da aprovação (linha de base preenchida).
const addedSQL = `({p}.baseline_due_date IS NOT NULL AND EXISTS (SELECT 1 FROM pmo.project_access vis_ac
	WHERE vis_ac.project_id = {p}.id AND (vis_ac.user_id = {u} OR vis_ac.group_id IN
		(SELECT vis_ug.group_id FROM pmo.user_groups vis_ug WHERE vis_ug.user_id = {u}))))`

// draftSQL: rascunho, ou projeto cancelado enquanto era rascunho (12.1). Cancelado não reabre, então a
// linha do histórico basta para reconhecer. Pedido cancelado pelo aprovador já tinha sido enviado e não entra.
const draftSQL = `({p}.status = 'draft' OR {p}.status = 'cancelled' AND EXISTS (SELECT 1 FROM pmo.project_history vis_h
	WHERE vis_h.project_id = {p}.id AND vis_h.action = '` + ActCancelDraft + `'))`

// visibleSQL é a regra única de quem abre o projeto. Rascunho, também depois de cancelado: só quem
// cadastrou, responsável, aprovador e root (F7.5 e 12.1).
const visibleSQL = `({root} OR {u} IN ({p}.requester_user_id, {p}.owner_user_id, {p}.approver_user_id)
	OR (NOT ` + draftSQL + ` AND (NOT {p}.restricted OR ` + participantSQL + ` OR ` + addedSQL + `)))`

// Visible monta a condição "a pessoa pode abrir o projeto do apelido". Só aceita trechos fixos do código.
func Visible(alias, user, root string) string { return fill(visibleSQL, alias, user, root) }

// canCommentSQL: participante segue o papel (F7.2); para quem foi adicionado vale o nível, o da pessoa
// antes do grupo e, entre grupos, o maior; os demais, só em projeto aberto, seguem o papel.
var canCommentSQL = `SELECT ` + Visible("p", "$1::bigint", "false") + ` AND CASE
	WHEN ` + fill(participantSQL, "p", "$1::bigint", "false") + ` THEN ` + hasPerm("$1::bigint", commentPerms) + `
	ELSE coalesce(
		(SELECT ac.level = 'comment' FROM pmo.project_access ac
			WHERE ac.project_id = p.id AND ac.user_id = $1::bigint AND p.baseline_due_date IS NOT NULL),
		(SELECT bool_or(ac.level = 'comment') FROM pmo.project_access ac JOIN pmo.user_groups ug ON ug.group_id = ac.group_id
			WHERE ac.project_id = p.id AND ug.user_id = $1::bigint AND p.baseline_due_date IS NOT NULL),
		` + hasPerm("$1::bigint", commentPerms) + `) END
	FROM pmo.projects p WHERE p.id = $2`

// CanSee diz se o ator pode abrir o projeto.
func (s Store) CanSee(ctx context.Context, a Actor, projectID int64) (bool, error) {
	return canSee(ctx, s.Pool, a, projectID)
}

func canSee(ctx context.Context, q querier, a Actor, projectID int64) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `SELECT `+Visible("p", "$1::bigint", "$2::boolean")+` FROM pmo.projects p WHERE p.id = $3`,
		a.ID, a.BreakGlass, projectID).Scan(&ok)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return ok, err
}

// AccessEntry é uma pessoa ou um grupo da lista. Um dos ids é zero.
type AccessEntry struct {
	ID      int64
	UserID  int64
	GroupID int64
	Name    string
	Level   string
}

// IsGroup diz se a linha é de um grupo.
func (e AccessEntry) IsGroup() bool { return e.GroupID != 0 }

// Access lista quem foi adicionado ao projeto: grupos e depois pessoas, por nome.
func (s Store) Access(ctx context.Context, projectID int64) ([]AccessEntry, error) {
	rows, err := s.Pool.Query(ctx, `SELECT ac.id, coalesce(ac.user_id, 0), coalesce(ac.group_id, 0),
		coalesce(g.name, u.display_name), ac.level
		FROM pmo.project_access ac LEFT JOIN pmo.users u ON u.id = ac.user_id LEFT JOIN pmo.groups g ON g.id = ac.group_id
		WHERE ac.project_id = $1 ORDER BY ac.group_id IS NULL, lower(coalesce(g.name, u.display_name)), ac.id`, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AccessEntry])
}

// AccessChoices lista quem pode ser adicionado: usuários ativos com project.view e todos os grupos.
func (s Store) AccessChoices(ctx context.Context) (users, groups []Person, err error) {
	if users, err = s.people(ctx, "project.view"); err != nil {
		return nil, nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT id, name FROM pmo.groups ORDER BY lower(name)`)
	if err != nil {
		return nil, nil, err
	}
	groups, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Person])
	return users, groups, err
}

// checkAccess: no rascunho, quem cadastrou; aguardando decisão, o aprovador (ou o substituto), que confere
// o acesso; depois, o responsável ou o aprovador. O root pode sempre, com marca.
// Vale também no projeto encerrado ou arquivado: tirar o acesso de alguém não pode depender do status.
func checkAccess(m manager, s state) error {
	ok := m.actor.BreakGlass
	switch s.status {
	case StatusDraft:
		ok = ok || (m.hasCreate && m.actor.ID == s.requester)
	case StatusPending:
		ok = ok || approverOnly(m, s) == nil
	default:
		ok = ok || ownerOnly(m, s) == nil || approverOnly(m, s) == nil
	}
	if !ok {
		return ErrNotAccessManager
	}
	return nil
}

// changeAccess trava o projeto, confere quem pode e roda a mudança com a linha do histórico.
func (s Store) changeAccess(ctx context.Context, a Actor, projectID int64, ev string, d map[string]string,
	change func(tx pgx.Tx, h planHistory) error) error {
	d["project_id"] = idText(projectID)
	return s.run(ctx, a, ev, d, func(tx pgx.Tx) error {
		cur, err := lockProject(ctx, tx, projectID)
		if err != nil {
			return err
		}
		m, err := loadManager(ctx, tx, a, cur.approver)
		if err != nil {
			return err
		}
		if err := checkAccess(m, cur.state); err != nil {
			return err
		}
		return change(tx, planHistory{a, projectID, cur.status, historyAction(ev)})
	})
}

func visibilityCode(restricted bool) string {
	if restricted {
		return "restricted"
	}
	return "open"
}

// setRestricted grava a visibilidade; sem mudança, ErrNoChange.
func setRestricted(ctx context.Context, tx pgx.Tx, projectID int64, restricted bool) error {
	tag, err := tx.Exec(ctx, `UPDATE pmo.projects SET restricted = $2, updated_at = now()
		WHERE id = $1 AND restricted <> $2`, projectID, restricted)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNoChange
	}
	return err
}

// draftVisibility aplica a escolha do formulário do rascunho, com evento e histórico só quando muda.
func (s Store) draftVisibility(ctx context.Context, tx pgx.Tx, a Actor, projectID int64, restricted bool) error {
	err := setRestricted(ctx, tx, projectID, restricted)
	if errors.Is(err, ErrNoChange) {
		return nil
	}
	if err != nil {
		return err
	}
	to := visibilityCode(restricted)
	if err := s.event(ctx, tx, a, EvAccessVisibility, audit.Success, map[string]string{"project_id": idText(projectID), "to": to}); err != nil {
		return err
	}
	h := planHistory{a, projectID, StatusDraft, historyAction(EvAccessVisibility)}
	return h.add(ctx, tx, "", map[string]string{"to_visibility": to})
}

// SetRestricted abre ou restringe o projeto.
func (s Store) SetRestricted(ctx context.Context, a Actor, projectID int64, restricted bool) error {
	to := visibilityCode(restricted)
	return s.changeAccess(ctx, a, projectID, EvAccessVisibility, map[string]string{"to": to}, func(tx pgx.Tx, h planHistory) error {
		if err := setRestricted(ctx, tx, projectID, restricted); err != nil {
			return err
		}
		return h.add(ctx, tx, "", map[string]string{"to_visibility": to})
	})
}

// targetDetail são os ids de quem ganhou ou perdeu acesso, para o evento e o histórico.
func targetDetail(userID, groupID int64) map[string]string {
	if groupID != 0 {
		return map[string]string{"access_group_id": idText(groupID)}
	}
	return map[string]string{"access_user_id": idText(userID)}
}

// SetAccess adiciona uma pessoa ou um grupo, ou troca o nível de quem já está. Só um dos ids é preenchido.
func (s Store) SetAccess(ctx context.Context, a Actor, projectID, userID, groupID int64, level string) error {
	if (userID > 0) == (groupID > 0) || level != LevelView && level != LevelComment {
		return ErrInvalid
	}
	d := targetDetail(userID, groupID)
	d["to_level"] = level
	return s.changeAccess(ctx, a, projectID, EvAccessSet, d, func(tx pgx.Tx, h planHistory) error {
		if userID > 0 {
			if err := lockPeople(ctx, tx, userID); err != nil {
				return err
			}
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT `+hasPerm("$1", "'project.view'"), userID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return ErrInvalid // inativa, excluída, root ou sem papel que abra projetos
			}
		}
		var from string
		var n int
		if err := tx.QueryRow(ctx, `SELECT coalesce(max(level) FILTER (WHERE user_id = nullif($2::bigint, 0) OR group_id = nullif($3::bigint, 0)), ''), count(*)
			FROM pmo.project_access WHERE project_id = $1`, projectID, userID, groupID).Scan(&from, &n); err != nil {
			return err
		}
		var err error
		switch {
		case from == level:
			return ErrNoChange
		case from != "":
			_, err = tx.Exec(ctx, `UPDATE pmo.project_access SET level = $4 WHERE project_id = $1
				AND (user_id = nullif($2::bigint, 0) OR group_id = nullif($3::bigint, 0))`, projectID, userID, groupID, level)
		case n >= maxAccess:
			return ErrAccessLimit
		default:
			_, err = tx.Exec(ctx, `INSERT INTO pmo.project_access (project_id, user_id, group_id, level)
				VALUES ($1, nullif($2::bigint, 0), nullif($3::bigint, 0), $4)`, projectID, userID, groupID, level)
		}
		if err != nil {
			return err
		}
		detail := targetDetail(userID, groupID)
		detail["from_level"], detail["to_level"] = from, level
		return h.add(ctx, tx, "", detail)
	})
}

// RemoveAccess tira uma linha da lista.
func (s Store) RemoveAccess(ctx context.Context, a Actor, projectID, id int64) error {
	d := map[string]string{}
	return s.changeAccess(ctx, a, projectID, EvAccessRemove, d, func(tx pgx.Tx, h planHistory) error {
		var userID, groupID int64
		err := tx.QueryRow(ctx, `DELETE FROM pmo.project_access WHERE id = $1 AND project_id = $2
			RETURNING coalesce(user_id, 0), coalesce(group_id, 0)`, id, projectID).Scan(&userID, &groupID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoChange // outra pessoa já tirou
		}
		if err != nil {
			return err
		}
		detail := targetDetail(userID, groupID)
		for k, v := range detail {
			d[k] = v
		}
		return h.add(ctx, tx, "", detail)
	})
}
