// Package notify gera os alertas por e-mail e do canal do Teams (funcionalidades 2.3 e 3.2).
//
// Cada alerta vira uma linha na caixa de saída (pmo.outbox). O e-mail sai dela, se estiver ligado
// (delivery.go e internal/mail); o canal do Teams continua em simulação. A varredura olha o estado do banco e a chave de repetição (dedupe_key)
// impede o mesmo alerta duas vezes, mesmo com o servidor reiniciado ou duas cópias rodando.
package notify

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"pmo-si/internal/project"
)

// Tipos de mensagem (iguais ao CHECK da migração 0007).
const (
	KindApproval  = "approval"  // imediato
	KindUnblocked = "unblocked" // imediato
	KindDaily     = "daily"
	KindWeekly    = "weekly"
	KindTeam      = "team"
)

// summaryHour é a hora (São Paulo) a partir da qual os resumos saem.
const summaryHour = 7

// Item é uma linha da mensagem: só ids e contagens. Event é o final da chave do dicionário (notify.event.*).
type Item struct {
	Event      string `json:"event"`
	ProjectID  int64  `json:"project_id,omitempty"`
	ActivityID int64  `json:"activity_id,omitempty"`
	Count      int    `json:"count,omitempty"`
	// Preenchidos só na leitura.
	Project  string `json:"-"`
	Activity string `json:"-"`
}

// Message é uma linha da caixa de saída.
type Message struct {
	ID        int64
	Channel   string
	Recipient string
	Kind      string
	Lang      string
	Items     []Item
	At        time.Time
	// Situação do e-mail (F15), só na leitura: final das chaves notify.delivery.* e notify.reason.*.
	Delivery, Reason string
}

// Prefs são as escolhas da pessoa.
type Prefs struct {
	Immediate, Daily, Weekly bool
	Lang                     string
}

// Store lê o estado dos projetos e grava a caixa de saída.
type Store struct {
	Pool     *pgxpool.Pool
	Projects project.Store
	Now      func() time.Time
}

func (s Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// prefJoin traz a preferência da pessoa u, com os padrões.
const prefJoin = ` LEFT JOIN pmo.notification_preferences np ON np.user_id = u.id `

const prefLang = `coalesce(np.lang, 'pt-BR')`

// Scan gera os alertas que faltam. Pode rodar quantas vezes for.
func (s Store) Scan(ctx context.Context) error {
	for _, step := range []func(context.Context) error{s.Approvals, s.unblocked} {
		if err := step(ctx); err != nil {
			return err
		}
	}
	now := s.now().In(project.Zone)
	if now.Hour() < summaryHour {
		return nil
	}
	for _, step := range []func(context.Context, time.Time) error{s.daily, s.weekly, s.team} {
		if err := step(ctx, project.Today(now)); err != nil {
			return err
		}
	}
	return nil
}

// Approvals avisa do pedido aguardando o aprovador e o substituto que podem decidir (SD2). O servidor chama
// no envio (F11); a varredura repete como garantia, e a chave impede o mesmo alerta duas vezes.
func (s Store) Approvals(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO pmo.outbox (channel, user_id, kind, lang, items, dedupe_key)
		SELECT 'email', u.id, 'approval', `+prefLang+`,
		       jsonb_build_array(jsonb_build_object('event', 'approval', 'project_id', p.id)),
		       'approval:' || p.id || ':' || (SELECT coalesce(max(h.id), 0) FROM pmo.project_history h WHERE h.project_id = p.id) || ':' || u.id
		FROM pmo.projects p
		JOIN pmo.users u ON `+project.CanDecide+prefJoin+`
		WHERE p.status = 'pending_approval' AND coalesce(np.immediate, true)
		ON CONFLICT (dedupe_key) DO NOTHING`)
	if err != nil {
		return err
	}
	return s.requests(ctx)
}

// requests avisa dos pedidos de prazo e de aceite (F14) todos os que podem decidir. A chave é o pedido e a pessoa:
// quem passa a poder decidir depois, por troca de aprovador ou de substituto, também recebe.
func (s Store) requests(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO pmo.outbox (channel, user_id, kind, lang, items, dedupe_key)
		SELECT 'email', u.id, 'approval', `+prefLang+`,
		       jsonb_build_array(jsonb_build_object('event', r.kind || '_approval', 'project_id', p.id)),
		       'request:' || r.id || ':' || u.id
		FROM pmo.project_requests r
		JOIN pmo.projects p ON p.id = r.project_id
		JOIN pmo.users u ON `+project.CanDecideRequest+prefJoin+`
		WHERE r.status = 'pending' AND coalesce(np.immediate, true)
		ON CONFLICT (dedupe_key) DO NOTHING`)
	return err
}

// unblocked: tudo o que a atividade esperava foi resolvido.
func (s Store) unblocked(ctx context.Context) error {
	deps, err := s.Projects.Released(ctx)
	if err != nil {
		return err
	}
	for _, d := range deps {
		if _, err := s.Pool.Exec(ctx, `INSERT INTO pmo.outbox (channel, user_id, kind, lang, items, dedupe_key)
			SELECT 'email', u.id, 'unblocked', `+prefLang+`, $2, $3 FROM pmo.users u`+prefJoin+`
			WHERE u.id = $1 AND u.active AND NOT u.is_break_glass AND coalesce(np.immediate, true)
			ON CONFLICT (dedupe_key) DO NOTHING`, d.AssigneeID,
			[]Item{{Event: "unblocked", ProjectID: d.ProjectID, ActivityID: d.ActivityID}},
			fmt.Sprintf("unblocked:%d:%d", d.ActivityID, d.LastDepID)); err != nil {
			return err
		}
	}
	return nil
}

// dailySQL junta os assuntos do resumo diário. since é o último resumo da pessoa: nada se perde
// se o servidor ficou desligado, até o limite de 7 dias.
var dailySQL = `WITH people AS (
	SELECT u.id, ` + prefLang + ` AS lang,
	       greatest(coalesce((SELECT max(o.created_at) FROM pmo.outbox o WHERE o.user_id = u.id AND o.kind = 'daily'),
	                         $2::timestamptz - interval '1 day'), $2::timestamptz - interval '7 days') AS since
	FROM pmo.users u` + prefJoin + `
	WHERE u.active AND NOT u.is_break_glass AND coalesce(np.daily, true)
	  AND NOT EXISTS (SELECT 1 FROM pmo.outbox o WHERE o.dedupe_key = 'daily:' || $1::date || ':' || u.id)),
open_acts AS (
	SELECT a.id, a.project_id, a.assignee_user_id, a.due_date FROM pmo.activities a JOIN pmo.projects p ON p.id = a.project_id
	WHERE a.removed_at IS NULL AND a.status <> 'done' AND p.status = ANY($3) AND NOT p.archived),
-- Pedido que ninguém pode decidir (plano F4.3): avisa o solicitante e quem administra usuários.
stuck AS (
	SELECT p.id, p.requester_user_id FROM pmo.projects p
	WHERE ` + project.Stuck + `),
items AS (
	SELECT pe.id AS user_id, 0 AS ord, 'no_approver' AS event, s.id AS project_id, 0::bigint AS activity_id
	FROM people pe JOIN stuck s ON s.requester_user_id = pe.id OR ` + project.HasPerm("pe.id", "'admin.identity.manage'") + `
	UNION ALL
	SELECT pe.id, 1, 'overdue', a.project_id, a.id
	FROM people pe JOIN open_acts a ON a.assignee_user_id = pe.id WHERE a.due_date < $1::date
	UNION ALL
	SELECT pe.id, 2, 'due_soon', a.project_id, a.id
	FROM people pe JOIN open_acts a ON a.assignee_user_id = pe.id WHERE a.due_date BETWEEN $1::date AND $1::date + 2
	UNION ALL
	SELECT DISTINCT pe.id, 3, 'assigned', a.project_id, a.id
	FROM people pe JOIN open_acts a ON a.assignee_user_id = pe.id
	JOIN pmo.project_history h ON h.project_id = a.project_id AND h.action IN ('activity_create', 'activity_update')
		AND h.detail->>'activity_id' = a.id::text AND h.detail->>'to_assignee_id' = pe.id::text
	WHERE h.occurred_at > pe.since AND h.actor_user_id <> pe.id
	UNION ALL
	SELECT pe.id, 4, 'decision_' || h.action, h.project_id, 0
	FROM people pe JOIN pmo.projects p ON p.requester_user_id = pe.id
	JOIN pmo.project_history h ON h.project_id = p.id AND h.from_status = 'pending_approval' AND h.action IN ('approve', 'reject', 'cancel', 'return')
	WHERE h.occurred_at > pe.since
	UNION ALL
	SELECT DISTINCT pe.id, 4, 'approver_assigned', p.id, 0::bigint
	FROM people pe JOIN pmo.projects p ON p.approver_user_id = pe.id AND p.status = ANY($3 || '{pending_approval}'::text[]) AND NOT p.archived
	JOIN pmo.project_history h ON h.project_id = p.id AND h.action = 'change_approver' AND h.detail->>'to_approver_id' = pe.id::text
	WHERE h.occurred_at > pe.since AND h.actor_user_id <> pe.id
	UNION ALL
	SELECT DISTINCT pe.id, 4, 'reopened', p.id, 0::bigint
	FROM people pe JOIN pmo.projects p ON pe.id IN (p.owner_user_id, p.approver_user_id) AND p.status = ANY($3) AND NOT p.archived
	JOIN pmo.project_history h ON h.project_id = p.id AND h.action = 'reopen'
	WHERE h.occurred_at > pe.since AND h.actor_user_id <> pe.id
	UNION ALL
	SELECT pe.id, 5, 'stalled', p.id, 0
	FROM people pe JOIN pmo.projects p ON p.owner_user_id = pe.id AND p.status = 'in_progress' AND NOT p.archived
	WHERE (SELECT max(h.occurred_at) FROM pmo.project_history h WHERE h.project_id = p.id)
	      <= $2::timestamptz - make_interval(days => (SELECT stalled_days FROM pmo.health_settings))
	UNION ALL
	SELECT DISTINCT pe.id, 6, 'comment', p.id, 0::bigint
	FROM people pe JOIN pmo.projects p ON pe.id IN (p.owner_user_id, p.requester_user_id)
	JOIN pmo.project_comments c ON c.project_id = p.id AND c.removed_at IS NULL AND c.author_id <> pe.id
	WHERE c.created_at > pe.since)
INSERT INTO pmo.outbox (channel, user_id, kind, lang, items, dedupe_key, created_at)
SELECT 'email', pe.id, 'daily', pe.lang,
       jsonb_agg(jsonb_build_object('event', i.event, 'project_id', i.project_id, 'activity_id', i.activity_id) ORDER BY i.ord, i.project_id, i.activity_id),
       'daily:' || $1::date || ':' || pe.id, $2::timestamptz
FROM people pe JOIN items i ON i.user_id = pe.id GROUP BY pe.id, pe.lang
ON CONFLICT (dedupe_key) DO NOTHING`

func (s Store) daily(ctx context.Context, today time.Time) error {
	_, err := s.Pool.Exec(ctx, dailySQL, today, s.now(), project.ActiveStatuses)
	return err
}

// portfolio conta, entre os projetos que viewer pode abrir, os ativos por saúde e os parados por decisão.
func (s Store) portfolio(ctx context.Context, viewer project.Actor) ([]Item, error) {
	p := s.Projects
	p.Now = s.Now
	list, err := p.List(ctx, project.ListFilter{Viewer: viewer})
	if err != nil {
		return nil, err
	}
	healths, err := p.Healths(ctx, list)
	if err != nil {
		return nil, err
	}
	count := map[string]int{}
	for _, it := range list {
		if h, ok := healths[it.ID]; ok {
			count["health_"+h.Level]++
		} else {
			count["status_"+it.Status]++
		}
	}
	var out []Item
	for _, k := range []string{"health_red", "health_stalled", "health_yellow", "health_green", "status_paused", "status_blocked", "status_pending_approval", "status_pending_acceptance"} {
		if count[k] > 0 {
			out = append(out, Item{Event: k, Count: count[k]})
		}
	}
	return out, nil
}

// weekly: resumo do portfólio para quem aprova projetos, uma vez por semana. Cada pessoa recebe a conta só
// dos projetos que ela pode abrir: o total não revela que existe projeto restrito (8.3).
func (s Store) weekly(ctx context.Context, today time.Time) error {
	monday := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7)).Format(time.DateOnly)
	rows, err := s.Pool.Query(ctx, `SELECT u.id, `+prefLang+` FROM pmo.users u`+prefJoin+`
		WHERE coalesce(np.weekly, true) AND `+project.HasPerm("u.id", "'project.approve'")+`
		AND NOT EXISTS (SELECT 1 FROM pmo.outbox o WHERE o.dedupe_key = 'weekly:' || $1::text || ':' || u.id) ORDER BY u.id`, monday)
	if err != nil {
		return err
	}
	type recipient struct {
		ID   int64
		Lang string
	}
	people, err := pgx.CollectRows(rows, pgx.RowToStructByPos[recipient])
	if err != nil {
		return err
	}
	for _, p := range people {
		items, err := s.portfolio(ctx, project.Actor{ID: p.ID})
		if err != nil {
			return err
		}
		if len(items) == 0 {
			continue
		}
		if _, err := s.Pool.Exec(ctx, `INSERT INTO pmo.outbox (channel, user_id, kind, lang, items, dedupe_key)
			VALUES ('email', $1, 'weekly', $2, $3, 'weekly:' || $4::text || ':' || $1::bigint)
			ON CONFLICT (dedupe_key) DO NOTHING`, p.ID, p.Lang, items, monday); err != nil {
			return err
		}
	}
	return nil
}

// team: uma mensagem por dia no canal da equipe, só quando há novidade. Sem nomes nem motivos.
// Projeto restrito não vai para o canal (S3 do plano F8).
func (s Store) team(ctx context.Context, today time.Time) error {
	key := "team:" + today.Format(time.DateOnly)
	var skip bool
	var since time.Time
	err := s.Pool.QueryRow(ctx, `SELECT NOT (SELECT enabled FROM pmo.teams_settings) OR EXISTS (SELECT 1 FROM pmo.outbox WHERE dedupe_key = $1),
		greatest(coalesce((SELECT max(created_at) FROM pmo.outbox WHERE kind = 'team'), $2::timestamptz - interval '1 day'),
		         $2::timestamptz - interval '7 days')`, key, s.now()).Scan(&skip, &since)
	if err != nil || skip {
		return err
	}
	rows, err := s.Pool.Query(ctx, `SELECT 'team_' || h.action, h.project_id FROM pmo.project_history h
		JOIN pmo.projects p ON p.id = h.project_id AND NOT p.restricted
		WHERE h.occurred_at > $1 AND h.action IN ('approve', 'block', 'acceptance_approve', 'reopen', 'cancel') AND h.to_status <> h.from_status
		ORDER BY h.occurred_at, h.id LIMIT 50`, since)
	if err != nil {
		return err
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Item, error) {
		var it Item
		err := row.Scan(&it.Event, &it.ProjectID)
		return it, err
	})
	if err != nil || len(items) == 0 {
		return err
	}
	_, err = s.Pool.Exec(ctx, `INSERT INTO pmo.outbox (channel, kind, lang, items, dedupe_key, created_at)
		VALUES ('teams', 'team', 'pt-BR', $1, $2, $3) ON CONFLICT (dedupe_key) DO NOTHING`, items, key, s.now())
	return err
}

// --- leitura -----------------------------------------------------------------

// Messages lista as mensagens mais recentes; userID 0 = todas (tela da Administração). viewer é quem
// está lendo: título de projeto que ele não pode abrir não aparece (planos F7.5 e F8).
func (s Store) Messages(ctx context.Context, viewer project.Actor, userID int64, limit int) ([]Message, error) {
	rows, err := s.Pool.Query(ctx, `SELECT o.id, o.channel, coalesce(u.display_name, ''), o.kind, o.lang, o.items, o.created_at,
		CASE WHEN o.channel <> 'email' THEN '' WHEN d.status IN ('sent', 'failed', 'skipped') THEN d.status
		     WHEN NOT ms.enabled OR o.id <= ms.after_id THEN 'screen_only' WHEN d.status = 'retry' THEN 'retry' ELSE 'waiting' END, coalesce(d.reason, '')
		FROM pmo.outbox o CROSS JOIN pmo.mail_settings ms LEFT JOIN pmo.users u ON u.id = o.user_id
		LEFT JOIN pmo.mail_deliveries d ON d.outbox_id = o.id
		WHERE $1::bigint = 0 OR o.user_id = $1 ORDER BY o.id DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Message, error) {
		var m Message
		err := row.Scan(&m.ID, &m.Channel, &m.Recipient, &m.Kind, &m.Lang, &m.Items, &m.At, &m.Delivery, &m.Reason)
		return m, err
	})
	if err != nil {
		return nil, err
	}
	return out, s.fillTitles(ctx, viewer, out)
}

// fillTitles busca os títulos atuais dos projetos e atividades citados. O que viewer não pode abrir fica vazio.
func (s Store) fillTitles(ctx context.Context, viewer project.Actor, ms []Message) error {
	var pids, aids []int64
	for _, m := range ms {
		for _, it := range m.Items {
			pids, aids = append(pids, it.ProjectID), append(aids, it.ActivityID)
		}
	}
	titles := map[string]string{}
	seen := ` AND ` + project.Visible("p", "$3::bigint", "$4::boolean")
	rows, err := s.Pool.Query(ctx, `SELECT 'p' || p.id, p.title FROM pmo.projects p WHERE p.id = ANY($1)`+seen+`
		UNION ALL SELECT 'a' || a.id, a.title FROM pmo.projects p JOIN pmo.activities a ON a.project_id = p.id
		WHERE a.id = ANY($2)`+seen, pids, aids, viewer.ID, viewer.BreakGlass)
	if err != nil {
		return err
	}
	var key, title string
	if _, err := pgx.ForEachRow(rows, []any{&key, &title}, func() error {
		titles[key] = title
		return nil
	}); err != nil {
		return err
	}
	for _, m := range ms {
		for i := range m.Items {
			m.Items[i].Project = titles["p"+strconv.FormatInt(m.Items[i].ProjectID, 10)]
			m.Items[i].Activity = titles["a"+strconv.FormatInt(m.Items[i].ActivityID, 10)]
		}
	}
	return nil
}

// GetPrefs lê a preferência da pessoa, ou os padrões.
func (s Store) GetPrefs(ctx context.Context, userID int64) (Prefs, error) {
	p := Prefs{Immediate: true, Daily: true, Weekly: true, Lang: "pt-BR"}
	err := s.Pool.QueryRow(ctx, `SELECT immediate, daily, weekly, lang FROM pmo.notification_preferences WHERE user_id = $1`, userID).
		Scan(&p.Immediate, &p.Daily, &p.Weekly, &p.Lang)
	if err == pgx.ErrNoRows {
		err = nil
	}
	return p, err
}

// SetPrefs grava a preferência da própria pessoa.
func (s Store) SetPrefs(ctx context.Context, userID int64, p Prefs) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO pmo.notification_preferences (user_id, immediate, daily, weekly, lang)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT (user_id) DO UPDATE SET immediate = EXCLUDED.immediate,
			daily = EXCLUDED.daily, weekly = EXCLUDED.weekly, lang = EXCLUDED.lang, updated_at = now()`,
		userID, p.Immediate, p.Daily, p.Weekly, p.Lang)
	return err
}
