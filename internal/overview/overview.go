// Package overview lê os indicadores da Administração. Só leitura.
package overview

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"pmo-si/internal/identity"
	"pmo-si/internal/project"
)

// Overview são os números da visão geral.
type Overview struct {
	Active       int // contas ativas, sem a root
	Unused       int // contas ativas sem login há identity.UnusedDays dias
	Deactivated  int
	NoGroup      int // contas ativas sem grupo: não abrem nada
	Locked       int // bloqueadas agora por senha errada
	AdminApprove int // contas com Administrador e Aprovador ao mesmo tempo

	LoginFailuresDay  int // últimas 24 horas
	LoginFailuresWeek int // últimos 7 dias
	DeniedWeek        int // acessos negados
	RootLoginsWeek    int

	StuckApprovals   int // pedidos que ninguém pode decidir
	PendingApprovals int
}

// Retention descreve o que está guardado na trilha de auditoria.
type Retention struct {
	Total  int64
	Oldest *time.Time
}

// Store lê do PostgreSQL.
type Store struct{ Pool *pgxpool.Pool }

var overviewSQL = `WITH people AS (
	SELECT u.id, u.active, u.locked_until, ` + identity.LastLogin + ` AS last_login, u.created_at,
		(SELECT count(*) FROM pmo.user_groups ug WHERE ug.user_id = u.id) AS groups,
		(SELECT count(DISTINCT r.code) FROM pmo.user_groups ug JOIN pmo.group_roles gr ON gr.group_id = ug.group_id
		   JOIN pmo.roles r ON r.id = gr.role_id WHERE ug.user_id = u.id AND r.code IN ('admin', 'approver')) AS conflicting
	FROM pmo.users u WHERE NOT u.is_break_glass AND u.deleted_at IS NULL),
	recent AS (SELECT id, event_type, result, severity, request_id, occurred_at FROM pmo.security_events WHERE occurred_at > now() - interval '7 days')
	SELECT
	(SELECT count(*) FROM people WHERE active),
	(SELECT count(*) FROM people WHERE active AND coalesce(last_login, created_at) < now() - make_interval(days => $1)),
	(SELECT count(*) FROM people WHERE NOT active),
	(SELECT count(*) FROM people WHERE active AND groups = 0),
	(SELECT count(*) FROM pmo.users WHERE locked_until > now()),
	(SELECT count(*) FROM people WHERE active AND conflicting = 2),
	(SELECT count(*) FROM recent WHERE ` + loginFailure + ` AND occurred_at > now() - interval '24 hours'),
	(SELECT count(*) FROM recent WHERE ` + loginFailure + `),
	-- Uma recusa por tentativa: a do root gera dois eventos na mesma requisição.
	(SELECT count(DISTINCT coalesce(request_id, id::text)) FROM recent WHERE result = 'denied' AND severity = 'critical'),
	(SELECT count(*) FROM recent WHERE event_type = 'breakglass.login' AND result = 'success'),
	(SELECT count(*) FROM pmo.projects p WHERE ` + project.Stuck + `),
	(SELECT count(*) FROM pmo.projects WHERE status = 'pending_approval')`

const loginFailure = `(event_type IN ('auth.login_failed', 'auth.mfa_failed', 'auth.sso', 'breakglass.login') AND result <> 'success')`

// Load calcula os indicadores.
func (s Store) Load(ctx context.Context) (Overview, error) {
	var o Overview
	err := s.Pool.QueryRow(ctx, overviewSQL, identity.UnusedDays).Scan(&o.Active, &o.Unused, &o.Deactivated, &o.NoGroup, &o.Locked,
		&o.AdminApprove, &o.LoginFailuresDay, &o.LoginFailuresWeek, &o.DeniedWeek, &o.RootLoginsWeek, &o.StuckApprovals, &o.PendingApprovals)
	return o, err
}

// Retention diz quantos eventos existem e desde quando.
func (s Store) Retention(ctx context.Context) (Retention, error) {
	var r Retention
	err := s.Pool.QueryRow(ctx, `SELECT count(*), min(occurred_at) FROM pmo.security_events`).Scan(&r.Total, &r.Oldest)
	return r, err
}
