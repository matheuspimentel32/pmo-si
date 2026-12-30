package settings

import (
	"context"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Leitura da trilha de auditoria (8.2). A gravação fica em internal/audit.

// Gravidades de um evento, calculadas pelo banco (migração 0019).
var Severities = []string{"critical", "warning", "info"}

var requestIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Event é uma linha da trilha.
type Event struct {
	ID         int64
	At         time.Time
	ActorID    int64  // 0 = sistema ou desconhecido
	Actor      string // vazio = sistema ou desconhecido
	BreakGlass bool
	Type       string
	Result     string
	Severity   string
	RequestID  string
	SourceIP   string
	Method     string
	Path       string
	UserAgent  string
	Detail     map[string]string
}

// Category é a primeira parte do tipo.
func (e Event) Category() string {
	c, _, _ := strings.Cut(e.Type, ".")
	return c
}

// EventFilter são os filtros da tela. Campo vazio não filtra; Before > 0 continua a lista a partir de um id.
type EventFilter struct {
	Category  string
	Result    string
	Severity  string
	ActorID   int64
	From      time.Time // início do período
	Until     time.Time // fim do período, sem incluir
	IP        netip.Addr
	RequestID string
	RootOnly  bool // só o que a conta root fez, inclusive o login sem ator (14.3)
	Before    int64
}

// Valid confere os filtros contra as listas fixas.
func (f EventFilter) Valid() bool {
	in := func(v string, list ...string) bool { return v == "" || slices.Contains(list, v) }
	return in(f.Category, SIEMCategories...) && in(f.Result, "success", "failure", "denied") && in(f.Severity, Severities...) &&
		(f.RequestID == "" || requestIDRe.MatchString(f.RequestID)) &&
		(f.From.IsZero() || f.Until.IsZero() || f.From.Before(f.Until))
}

func optional[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

// Events lista a trilha, do evento mais novo ao mais antigo.
func (s Store) Events(ctx context.Context, f EventFilter, limit int) ([]Event, error) {
	if !f.Valid() {
		return nil, ErrInvalid
	}
	rows, err := s.Pool.Query(ctx, `SELECT e.id, e.occurred_at, coalesce(e.actor_user_id, 0), coalesce(u.display_name, ''), e.break_glass,
		  e.event_type, e.result, e.severity, coalesce(e.request_id, ''), coalesce(host(e.source_ip), ''),
		  coalesce(e.http_method, ''), coalesce(e.path, ''), coalesce(e.user_agent, ''), e.detail
		FROM pmo.security_events e LEFT JOIN pmo.users u ON u.id = e.actor_user_id
		WHERE ($1::text IS NULL OR split_part(e.event_type, '.', 1) = $1) AND ($2::text IS NULL OR e.result = $2)
		  AND ($3::text IS NULL OR e.severity = $3) AND ($4::bigint IS NULL OR e.actor_user_id = $4)
		  AND ($5::timestamptz IS NULL OR e.occurred_at >= $5) AND ($6::timestamptz IS NULL OR e.occurred_at < $6)
		  AND ($7::inet IS NULL OR e.source_ip = $7) AND ($8::text IS NULL OR e.request_id = $8)
		  AND ($9::bigint IS NULL OR e.id < $9) AND (NOT $10::boolean OR e.break_glass) ORDER BY e.id DESC LIMIT $11`,
		optional(f.Category), optional(f.Result), optional(f.Severity), optional(f.ActorID), optional(f.From), optional(f.Until),
		optional(f.IP), optional(f.RequestID), optional(f.Before), f.RootOnly, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Event])
}

// EventActor é uma pessoa que pode aparecer na trilha.
type EventActor struct {
	ID   int64
	Name string
}

// EventActors lista as pessoas para o filtro, inclusive as excluídas, que aparecem só com um número.
func (s Store) EventActors(ctx context.Context) ([]EventActor, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, display_name FROM pmo.users ORDER BY deleted_at IS NOT NULL, lower(display_name)`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[EventActor])
}
