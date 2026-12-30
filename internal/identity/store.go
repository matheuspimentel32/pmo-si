package identity

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"pmo-si/internal/audit"
)

// Tipos de evento desta funcionalidade (plano F1.1b §4).
const (
	EvUserCreate       = "identity.user.create"
	EvUserUpdate       = "identity.user.update"
	EvUserActivate     = "identity.user.activate"
	EvUserDeactivate   = "identity.user.deactivate"
	EvUserDelete       = "identity.user.delete"
	EvUserReset        = "identity.user.reset_access"
	EvUserUnlock       = "identity.user.unlock"
	EvUserLink         = "identity.user.link"
	EvGroupCreate      = "identity.group.create"
	EvGroupUpdate      = "identity.group.update"
	EvMembershipAdd    = "identity.membership.add"
	EvMembershipRemove = "identity.membership.remove"
	EvGroupRoleGrant   = "identity.group_role.grant"
	EvGroupRoleRevoke  = "identity.group_role.revoke"
	EvSettingsUpdate   = "identity.settings.update"
)

// lockKey serializa as gravações de identidade, para as regras P3 e P4 valerem com acessos simultâneos.
const lockKey = 7_110_101

// Actor é quem faz a mudança.
type Actor struct {
	ID         int64
	BreakGlass bool
}

// Result traz avisos de uma gravação bem-sucedida.
type Result struct {
	// AdminApprover lista usuários que, depois da mudança, têm Administrador e Aprovador (D4 = B: aviso).
	AdminApprover []int64
}

// User é uma linha da lista de usuários.
type User struct {
	ID          int64
	Subject     string
	DisplayName string
	Email       string
	Active      bool
	BreakGlass  bool
	Groups      []string
	CreatedAt   time.Time
	LastLogin   *time.Time // nil = nunca entrou
	Local       bool       // entra com senha do próprio sistema (F9)
	MFA         bool       // aplicativo autenticador cadastrado
	MustChange  bool       // senha provisória
	ExpiresAt   *time.Time // fim da senha provisória
	LockedUntil *time.Time // fim do último bloqueio por tentativas erradas (12.3)
}

// Locked diz se a conta está bloqueada agora por tentativas erradas de entrar.
func (u User) Locked(now time.Time) bool { return u.LockedUntil != nil && u.LockedUntil.After(now) }

// UnusedDays é o prazo sem login a partir do qual a conta merece revisão.
const UnusedDays = 90

// Unused diz se a conta ativa está sem login há UnusedDays dias. Quem nunca entrou conta desde o cadastro.
func (u User) Unused(now time.Time) bool {
	last := u.CreatedAt
	if u.LastLogin != nil {
		last = *u.LastLogin
	}
	return u.Active && !u.BreakGlass && last.Before(now.AddDate(0, 0, -UnusedDays))
}

// LastLogin é a expressão SQL do último login com sucesso do usuário u.
const LastLogin = `(SELECT max(e.occurred_at) FROM pmo.security_events e WHERE e.actor_user_id = u.id
	AND e.event_type IN ('auth.login', 'breakglass.login') AND e.result = 'success')`

// Group é uma linha da lista de grupos.
type Group struct {
	ID          int64
	Name        string
	Description string
	Roles       []string
	Members     int
}

// Member é um usuário dentro (ou candidato a entrar) de um grupo.
type Member struct {
	ID          int64
	DisplayName string
	Active      bool
}

// GroupDetail é a tela de um grupo.
type GroupDetail struct {
	Group
	MemberList []Member
	Candidates []Member
}

// Store grava no PostgreSQL. SQL sempre parametrizado.
type Store struct {
	Pool   *pgxpool.Pool
	Logger *slog.Logger
}

// --- leitura -----------------------------------------------------------------

const userSelect = `SELECT u.id, u.subject, u.display_name, u.email, u.active, u.is_break_glass,
	coalesce(array_agg(g.name ORDER BY g.name) FILTER (WHERE g.name IS NOT NULL), '{}'),
	u.created_at, ` + LastLogin + `, u.local_login,
	EXISTS (SELECT 1 FROM pmo.user_mfa m WHERE m.user_id = u.id AND m.confirmed_at IS NOT NULL),
	u.must_change_password, u.password_expires_at, u.locked_until
	FROM pmo.users u
	LEFT JOIN pmo.user_groups ug ON ug.user_id = u.id
	LEFT JOIN pmo.groups g       ON g.id = ug.group_id `

func scanUserRow(row pgx.CollectableRow) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Subject, &u.DisplayName, &u.Email, &u.Active, &u.BreakGlass, &u.Groups, &u.CreatedAt, &u.LastLogin,
		&u.Local, &u.MFA, &u.MustChange, &u.ExpiresAt, &u.LockedUntil)
	return u, err
}

// ListUsers lista todos os usuários, menos os excluídos, com os grupos de cada um (S7: sem paginação).
func (s Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.Pool.Query(ctx, userSelect+`WHERE u.deleted_at IS NULL GROUP BY u.id ORDER BY u.is_break_glass, lower(u.display_name)`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanUserRow)
}

// GetUser busca um usuário.
func (s Store) GetUser(ctx context.Context, id int64) (User, bool, error) {
	rows, err := s.Pool.Query(ctx, userSelect+`WHERE u.id = $1 AND u.deleted_at IS NULL GROUP BY u.id`, id)
	if err != nil {
		return User{}, false, err
	}
	u, err := pgx.CollectExactlyOneRow(rows, scanUserRow)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, false, nil
	}
	return u, err == nil, err
}

const groupSelect = `SELECT g.id, g.name, coalesce(g.description, ''),
	coalesce((SELECT array_agg(ro.code ORDER BY ro.id) FROM pmo.group_roles gr
	          JOIN pmo.roles ro ON ro.id = gr.role_id WHERE gr.group_id = g.id), '{}'),
	(SELECT count(*) FROM pmo.user_groups ug WHERE ug.group_id = g.id)
	FROM pmo.groups g `

func scanGroupRow(row pgx.CollectableRow) (Group, error) {
	var g Group
	err := row.Scan(&g.ID, &g.Name, &g.Description, &g.Roles, &g.Members)
	return g, err
}

// ListGroups lista os grupos com papéis e quantidade de membros.
func (s Store) ListGroups(ctx context.Context) ([]Group, error) {
	rows, err := s.Pool.Query(ctx, groupSelect+`ORDER BY lower(g.name)`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanGroupRow)
}

// GetGroup busca um grupo, seus membros e quem pode entrar nele.
func (s Store) GetGroup(ctx context.Context, id int64) (GroupDetail, bool, error) {
	rows, err := s.Pool.Query(ctx, groupSelect+`WHERE g.id = $1`, id)
	if err != nil {
		return GroupDetail{}, false, err
	}
	g, err := pgx.CollectExactlyOneRow(rows, scanGroupRow)
	if errors.Is(err, pgx.ErrNoRows) {
		return GroupDetail{}, false, nil
	}
	if err != nil {
		return GroupDetail{}, false, err
	}
	d := GroupDetail{Group: g}
	if d.MemberList, err = s.members(ctx, `EXISTS`, id); err != nil {
		return GroupDetail{}, false, err
	}
	if d.Candidates, err = s.members(ctx, `NOT EXISTS`, id); err != nil {
		return GroupDetail{}, false, err
	}
	return d, true, nil
}

// members lista usuários dentro (EXISTS) ou fora (NOT EXISTS) do grupo. O root nunca aparece.
func (s Store) members(ctx context.Context, exists string, groupID int64) ([]Member, error) {
	rows, err := s.Pool.Query(ctx, `SELECT u.id, u.display_name, u.active FROM pmo.users u
		WHERE NOT u.is_break_glass AND u.deleted_at IS NULL AND `+exists+` (SELECT 1 FROM pmo.user_groups ug
		WHERE ug.user_id = u.id AND ug.group_id = $1)
		ORDER BY lower(u.display_name)`, groupID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Member, error) {
		var m Member
		err := row.Scan(&m.ID, &m.DisplayName, &m.Active)
		return m, err
	})
}

// --- gravação: usuários ------------------------------------------------------

// CreateUser cria usuário sem senha local: entra pela Microsoft. O usuário local é criado por CreateLocalUser.
func (s Store) CreateUser(ctx context.Context, a Actor, in UserInput) (int64, Result, error) {
	in = in.Clean()
	if len(ValidateUser(in, true)) > 0 {
		return 0, Result{}, ErrInvalid
	}
	var id int64
	d := map[string]string{}
	res, err := s.write(ctx, a, EvUserCreate, d, func(tx pgx.Tx) ([]int64, error) {
		err := tx.QueryRow(ctx, `INSERT INTO pmo.users (subject, display_name, email) VALUES ($1, $2, $3) RETURNING id`,
			in.Subject, in.DisplayName, in.Email).Scan(&id)
		d["user_id"] = strconv.FormatInt(id, 10)
		return nil, err
	})
	return id, res, err
}

// UpdateUser troca nome e e-mail. O subject não muda (S3).
func (s Store) UpdateUser(ctx context.Context, a Actor, id int64, in UserInput) (Result, error) {
	in = in.Clean()
	if len(ValidateUser(in, false)) > 0 {
		return Result{}, ErrInvalid
	}
	d := map[string]string{"user_id": strconv.FormatInt(id, 10)}
	return s.write(ctx, a, EvUserUpdate, d, func(tx pgx.Tx) ([]int64, error) {
		if err := editableUser(ctx, tx, id); err != nil {
			return nil, err
		}
		var name, email bool
		err := tx.QueryRow(ctx, `UPDATE pmo.users u SET display_name = $2, email = $3, updated_at = now()
			FROM (SELECT display_name, email FROM pmo.users WHERE id = $1) old
			WHERE u.id = $1
			RETURNING old.display_name <> $2, old.email <> $3`, id, in.DisplayName, in.Email).Scan(&name, &email)
		d["fields"] = changedFields(name, email) // só o nome do campo, nunca o valor (S5)
		return nil, err
	})
}

func changedFields(name, email bool) string {
	switch {
	case name && email:
		return "display_name,email"
	case name:
		return "display_name"
	case email:
		return "email"
	}
	return "none"
}

// SetActive ativa ou desativa. Desativar apaga as sessões do usuário na hora.
func (s Store) SetActive(ctx context.Context, a Actor, id int64, active bool) (Result, error) {
	ev := EvUserDeactivate
	if active {
		ev = EvUserActivate
	}
	d := map[string]string{"user_id": strconv.FormatInt(id, 10)}
	return s.write(ctx, a, ev, d, func(tx pgx.Tx) ([]int64, error) {
		if err := editableUser(ctx, tx, id); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.users SET active = $2, updated_at = now() WHERE id = $1`, id, active); err != nil {
			return nil, err
		}
		if !active {
			_, err := tx.Exec(ctx, `DELETE FROM pmo.sessions WHERE user_id = $1`, id)
			return nil, err
		}
		return []int64{id}, nil
	})
}

// Unlock encerra antes do prazo o bloqueio por tentativas erradas (12.3). Não muda a senha, o aplicativo
// autenticador nem as sessões. Ninguém desbloqueia a própria conta, e a root espera o prazo.
func (s Store) Unlock(ctx context.Context, a Actor, id int64) (Result, error) {
	d := map[string]string{"user_id": strconv.FormatInt(id, 10)}
	return s.write(ctx, a, EvUserUnlock, d, func(tx pgx.Tx) ([]int64, error) {
		if err := editableUser(ctx, tx, id); err != nil {
			return nil, err
		}
		if id == a.ID {
			return nil, ErrSelfUnlock
		}
		tag, err := tx.Exec(ctx, `UPDATE pmo.users SET failed_logins = 0, locked_until = NULL, updated_at = now()
			WHERE id = $1 AND locked_until > now()`, id)
		return nil, rowsOr(tag, err, ErrNoChange)
	})
}

// openDuties conta o que ficaria sem dono: projeto que a pessoa conduz, pedido que ela aprova e atividade aberta.
const openDuties = `SELECT
	(SELECT count(*) FROM pmo.projects p WHERE NOT p.archived AND
		(p.owner_user_id = $1 AND p.status IN ('pending_approval', 'in_progress', 'paused', 'blocked', 'pending_acceptance')
		 OR p.approver_user_id = $1 AND p.status IN ('pending_approval', 'pending_acceptance'))) +
	(SELECT count(*) FROM pmo.activities a JOIN pmo.projects p ON p.id = a.project_id
		WHERE a.assignee_user_id = $1 AND a.removed_at IS NULL AND a.status <> 'done' AND NOT p.archived
		AND p.status IN ('pending_approval', 'in_progress', 'paused', 'blocked', 'pending_acceptance'))`

// DeleteUser apaga nome, e-mail, login e senha e tira todo acesso, na hora e sem volta. A linha fica só com
// o número, porque os logs e o histórico, que não são alterados, apontam para ela (plano F4.2).
func (s Store) DeleteUser(ctx context.Context, a Actor, id int64) (Result, error) {
	d := map[string]string{"user_id": strconv.FormatInt(id, 10)}
	return s.write(ctx, a, EvUserDelete, d, func(tx pgx.Tx) ([]int64, error) {
		if err := editableUser(ctx, tx, id); err != nil {
			return nil, err
		}
		// A trava da linha impede que alguém entregue um projeto ou atividade à pessoa no meio da exclusão.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM pmo.users WHERE id = $1 FOR UPDATE`, id); err != nil {
			return nil, err
		}
		var open int
		if err := tx.QueryRow(ctx, openDuties, id).Scan(&open); err != nil {
			return nil, err
		}
		if open > 0 {
			return nil, ErrOpenDuties
		}
		for _, sql := range []string{
			`DELETE FROM pmo.sessions WHERE user_id = $1`,
			`DELETE FROM pmo.user_mfa WHERE user_id = $1`,
			`DELETE FROM pmo.user_groups WHERE user_id = $1`,
			`DELETE FROM pmo.project_access WHERE user_id = $1`,
			`DELETE FROM pmo.notification_preferences WHERE user_id = $1`,
			`DELETE FROM pmo.approver_substitutes WHERE $1 IN (approver_user_id, substitute_user_id)`,
			`UPDATE pmo.users SET subject = 'excluido-' || id, display_name = 'Usuário excluído ' || id,
				email = 'excluido-' || id || '@excluido.invalid', password_hash = NULL, failed_logins = 0, locked_until = NULL,
				local_login = false, must_change_password = false, password_expires_at = NULL,
				active = false, deleted_at = now(), updated_at = now() WHERE id = $1`,
		} {
			if _, err := tx.Exec(ctx, sql, id); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
}

// editableUser recusa usuário inexistente ou excluído e a conta root (P1).
func editableUser(ctx context.Context, tx pgx.Tx, id int64) error {
	var bg, deleted bool
	err := tx.QueryRow(ctx, `SELECT is_break_glass, deleted_at IS NOT NULL FROM pmo.users WHERE id = $1`, id).Scan(&bg, &deleted)
	if err == nil && deleted {
		return ErrNotFound // excluído não volta nem recebe nome novo
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err == nil && bg {
		return ErrBreakGlass
	}
	return err
}

// --- gravação: grupos --------------------------------------------------------

// CreateGroup cria um grupo vazio.
func (s Store) CreateGroup(ctx context.Context, a Actor, in GroupInput) (int64, Result, error) {
	in = in.Clean()
	if len(ValidateGroup(in)) > 0 {
		return 0, Result{}, ErrInvalid
	}
	var id int64
	d := map[string]string{"group": in.Name}
	res, err := s.write(ctx, a, EvGroupCreate, d, func(tx pgx.Tx) ([]int64, error) {
		err := tx.QueryRow(ctx, `INSERT INTO pmo.groups (name, description) VALUES ($1, nullif($2, '')) RETURNING id`,
			in.Name, in.Description).Scan(&id)
		d["group_id"] = strconv.FormatInt(id, 10)
		return nil, err
	})
	return id, res, err
}

// UpdateGroup troca nome e descrição.
func (s Store) UpdateGroup(ctx context.Context, a Actor, id int64, in GroupInput) (Result, error) {
	in = in.Clean()
	if len(ValidateGroup(in)) > 0 {
		return Result{}, ErrInvalid
	}
	d := map[string]string{"group_id": strconv.FormatInt(id, 10), "group": in.Name}
	return s.write(ctx, a, EvGroupUpdate, d, func(tx pgx.Tx) ([]int64, error) {
		tag, err := tx.Exec(ctx, `UPDATE pmo.groups SET name = $2, description = nullif($3, '') WHERE id = $1`,
			id, in.Name, in.Description)
		if err == nil && tag.RowsAffected() == 0 {
			err = ErrNotFound
		}
		return nil, err
	})
}

// AddMember coloca o usuário no grupo. O root fica fora dos grupos (P1).
func (s Store) AddMember(ctx context.Context, a Actor, groupID, userID int64) (Result, error) {
	d := map[string]string{"group_id": strconv.FormatInt(groupID, 10), "user_id": strconv.FormatInt(userID, 10)}
	return s.write(ctx, a, EvMembershipAdd, d, func(tx pgx.Tx) ([]int64, error) {
		if err := editableUser(ctx, tx, userID); err != nil {
			return nil, err
		}
		if err := SelfAssignRule(ctx, tx, a, userID == a.ID); err != nil {
			return nil, err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO pmo.user_groups (user_id, group_id)
			SELECT $1, id FROM pmo.groups WHERE id = $2 ON CONFLICT DO NOTHING`, userID, groupID)
		return []int64{userID}, rowsOr(tag, err, ErrNoChange)
	})
}

// RemoveMember tira o usuário do grupo.
func (s Store) RemoveMember(ctx context.Context, a Actor, groupID, userID int64) (Result, error) {
	d := map[string]string{"group_id": strconv.FormatInt(groupID, 10), "user_id": strconv.FormatInt(userID, 10)}
	return s.write(ctx, a, EvMembershipRemove, d, func(tx pgx.Tx) ([]int64, error) {
		tag, err := tx.Exec(ctx, `DELETE FROM pmo.user_groups WHERE user_id = $1 AND group_id = $2`, userID, groupID)
		return nil, rowsOr(tag, err, ErrNotFound)
	})
}

// GrantRole dá o papel ao grupo.
func (s Store) GrantRole(ctx context.Context, a Actor, groupID int64, role string) (Result, error) {
	if !ValidRole(role) {
		return Result{}, ErrInvalid
	}
	d := map[string]string{"group_id": strconv.FormatInt(groupID, 10), "role": role}
	return s.write(ctx, a, EvGroupRoleGrant, d, func(tx pgx.Tx) ([]int64, error) {
		var member bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pmo.user_groups WHERE user_id = $1 AND group_id = $2)`,
			a.ID, groupID).Scan(&member); err != nil {
			return nil, err
		}
		if err := SelfAssignRule(ctx, tx, a, member); err != nil {
			return nil, err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO pmo.group_roles (group_id, role_id)
			SELECT g.id, r.id FROM pmo.groups g, pmo.roles r WHERE g.id = $1 AND r.code = $2
			ON CONFLICT DO NOTHING`, groupID, role)
		if err := rowsOr(tag, err, ErrNoChange); err != nil {
			return nil, err
		}
		return groupMembers(ctx, tx, groupID)
	})
}

// RevokeRole tira o papel do grupo.
func (s Store) RevokeRole(ctx context.Context, a Actor, groupID int64, role string) (Result, error) {
	if !ValidRole(role) {
		return Result{}, ErrInvalid
	}
	d := map[string]string{"group_id": strconv.FormatInt(groupID, 10), "role": role}
	return s.write(ctx, a, EvGroupRoleRevoke, d, func(tx pgx.Tx) ([]int64, error) {
		tag, err := tx.Exec(ctx, `DELETE FROM pmo.group_roles gr USING pmo.roles r
			WHERE gr.role_id = r.id AND gr.group_id = $1 AND r.code = $2`, groupID, role)
		return nil, rowsOr(tag, err, ErrNotFound)
	})
}

// --- configuração (P5, migração 0002) ----------------------------------------

// Settings é a configuração de identidade.
type Settings struct {
	AllowSelfAssign bool
}

type queryer interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// readSettings lê a linha única. Sem linha, vale o mais seguro: desligada (S12).
func readSettings(ctx context.Context, q queryer) (Settings, error) {
	var st Settings
	err := q.QueryRow(ctx, `SELECT allow_self_assign FROM pmo.identity_settings WHERE id`).Scan(&st.AllowSelfAssign)
	if errors.Is(err, pgx.ErrNoRows) {
		return Settings{}, nil
	}
	return st, err
}

// GetSettings lê a configuração atual.
func (s Store) GetSettings(ctx context.Context) (Settings, error) { return readSettings(ctx, s.Pool) }

// SetSelfAssign liga ou desliga a autoatribuição. Evento com o antes e o depois.
func (s Store) SetSelfAssign(ctx context.Context, a Actor, allow bool) (Result, error) {
	d := map[string]string{"setting": "allow_self_assign", "to": strconv.FormatBool(allow)}
	return s.write(ctx, a, EvSettingsUpdate, d, func(tx pgx.Tx) ([]int64, error) {
		cur, err := readSettings(ctx, tx)
		if err != nil {
			return nil, err
		}
		if cur.AllowSelfAssign == allow {
			return nil, ErrNoChange
		}
		d["from"] = strconv.FormatBool(cur.AllowSelfAssign)
		tag, err := tx.Exec(ctx, `UPDATE pmo.identity_settings SET allow_self_assign = $1, updated_at = now(), updated_by = $2
			WHERE id`, allow, a.ID)
		return nil, rowsOr(tag, err, ErrNotFound)
	})
}

// SelfAssignRule lê a configuração dentro da transação (sob o mesmo bloqueio) e aplica a P5.
// Exportada para o pacote project usar na escolha de substituto (adendo F1.2, opção A).
func SelfAssignRule(ctx context.Context, tx pgx.Tx, a Actor, targetsSelf bool) error {
	if !targetsSelf || a.BreakGlass {
		return nil
	}
	st, err := readSettings(ctx, tx)
	if err != nil {
		return err
	}
	return checkSelfAssign(a, targetsSelf, st.AllowSelfAssign)
}

func rowsOr(tag pgconn.CommandTag, err, none error) error {
	if err == nil && tag.RowsAffected() == 0 {
		return none
	}
	return err
}

func groupMembers(ctx context.Context, tx pgx.Tx, groupID int64) ([]int64, error) {
	rows, err := tx.Query(ctx, `SELECT user_id FROM pmo.user_groups WHERE group_id = $1`, groupID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// --- transação com evento ----------------------------------------------------

// write roda a mudança e o evento na mesma transação, com as regras P3 e P4.
// change devolve os usuários cujos papéis podem ter mudado (para o aviso da D4).
func (s Store) write(ctx context.Context, a Actor, ev string, d map[string]string,
	change func(pgx.Tx) ([]int64, error)) (Result, error) {
	res, err := s.inTx(ctx, a, ev, d, change)
	switch {
	case err == nil:
		s.log(a, ev, audit.Success, nil)
	case IsDenied(err):
		d["reason"] = denyReason(err)
		if derr := s.event(ctx, s.Pool, a, ev, audit.Denied, d); derr != nil {
			s.log(a, ev, audit.Denied, derr)
			return Result{}, derr
		}
		s.log(a, ev, audit.Denied, nil)
	}
	return res, err
}

func (s Store) inTx(ctx context.Context, a Actor, ev string, d map[string]string,
	change func(pgx.Tx) ([]int64, error)) (Result, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }() // sem efeito depois do Commit
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockKey); err != nil {
		return Result{}, err
	}
	before, err := guards(ctx, tx, a)
	if err != nil {
		return Result{}, err
	}
	affected, err := change(tx)
	if err != nil {
		return Result{}, mapPgErr(err)
	}
	after, err := guards(ctx, tx, a)
	if err != nil {
		return Result{}, err
	}
	if err := checkGuards(before, after); err != nil {
		return Result{}, err
	}
	var res Result
	if res.AdminApprover, err = adminApprover(ctx, tx, affected); err != nil {
		return Result{}, err
	}
	if len(res.AdminApprover) > 0 {
		d["admin_approver_users"] = JoinIDs(res.AdminApprover)
	}
	if err := s.event(ctx, tx, a, ev, audit.Success, d); err != nil {
		return Result{}, err
	}
	return res, tx.Commit(ctx)
}

// guards tira o retrato usado nas regras P3 (último admin) e P4 (o próprio acesso).
func guards(ctx context.Context, tx pgx.Tx, a Actor) (guardState, error) {
	var g guardState
	err := tx.QueryRow(ctx, `SELECT
		(SELECT count(DISTINCT u.id) FROM pmo.users u
		   JOIN pmo.user_groups ug ON ug.user_id = u.id
		   JOIN pmo.group_roles gr ON gr.group_id = ug.group_id
		   JOIN pmo.roles r        ON r.id = gr.role_id
		  WHERE u.active AND NOT u.is_break_glass AND r.code = 'admin'),
		EXISTS (SELECT 1 FROM pmo.users u
		   JOIN pmo.user_groups ug      ON ug.user_id = u.id
		   JOIN pmo.group_roles gr      ON gr.group_id = ug.group_id
		   JOIN pmo.role_permissions rp ON rp.role_id = gr.role_id
		  WHERE u.id = $1 AND u.active AND rp.permission_code = 'admin.identity.manage')`,
		a.ID).Scan(&g.activeAdmins, &g.actorCanManage)
	if a.BreakGlass {
		g.actorCanManage = false // o root tem tudo fixo no código; P4 não se aplica
	}
	return g, err
}

// adminApprover devolve, entre os afetados, quem está ativo com Administrador e Aprovador.
func adminApprover(ctx context.Context, tx pgx.Tx, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT u.id FROM pmo.users u
		JOIN pmo.user_groups ug ON ug.user_id = u.id
		JOIN pmo.group_roles gr ON gr.group_id = ug.group_id
		JOIN pmo.roles r        ON r.id = gr.role_id
		WHERE u.id = ANY($1) AND u.active AND r.code IN ('admin', 'approver')
		GROUP BY u.id HAVING count(DISTINCT r.code) = 2
		ORDER BY u.id`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// event grava o evento de segurança (na transação, ou no pool para recusas).
func (s Store) event(ctx context.Context, q audit.Execer, a Actor, ev, result string, d map[string]string) error {
	return audit.Insert(ctx, q, audit.Event{ActorID: audit.ID(a.ID), BreakGlass: a.BreakGlass, Type: ev, Result: result, Detail: d})
}

// log espelha o resultado final no log do processo (sem dados pessoais).
func (s Store) log(a Actor, ev, result string, err error) {
	if s.Logger == nil {
		return
	}
	attrs := []any{"type", ev, "result", result, "actor_id", a.ID, "break_glass", a.BreakGlass}
	if err != nil {
		s.Logger.Error("identity_change_failed", append(attrs, "error", err.Error())...)
		return
	}
	s.Logger.Info("security_event", attrs...)
}

// mapPgErr traduz violação de unicidade e de CHECK para erros da tela.
func mapPgErr(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "23505":
			return ErrDuplicate
		case "23514", "22001":
			return ErrInvalid
		}
	}
	return err
}
