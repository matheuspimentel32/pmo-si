package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// SIEM em modo simulação: os eventos das categorias escolhidas entram numa fila visível na
// Administração, já no formato final. Nada é enviado: endereço e credencial só no Gate 5.

// EvSIEM é o evento da mudança da configuração do SIEM.
const EvSIEM = "params.siem.update"

// Formatos do envio.
const (
	FormatJSON   = "json"
	FormatSyslog = "syslog" // RFC 5424
)

// SIEMCategories são as categorias de evento: a primeira parte do tipo.
var SIEMCategories = []string{"auth", "breakglass", "access", "identity", "project", "params", "report", "admin", "system"}

// SIEM é a configuração do envio.
type SIEM struct {
	Enabled    bool
	Format     string
	Categories []string
}

// Has diz se a categoria está escolhida.
func (c SIEM) Has(category string) bool { return slices.Contains(c.Categories, category) }

// Valid confere formato e categorias; ligado, exige ao menos uma.
func (c SIEM) Valid() bool {
	for _, cat := range c.Categories {
		if !slices.Contains(SIEMCategories, cat) {
			return false
		}
	}
	return (c.Format == FormatJSON || c.Format == FormatSyslog) && (!c.Enabled || len(c.Categories) > 0)
}

// GetSIEM lê a configuração.
func (s Store) GetSIEM(ctx context.Context) (SIEM, error) {
	var c SIEM
	err := s.Pool.QueryRow(ctx, `SELECT enabled, format, categories FROM pmo.siem_settings WHERE id`).Scan(&c.Enabled, &c.Format, &c.Categories)
	return c, err
}

// SetSIEM muda a configuração. Ao ligar, a fila começa dali em diante, sem os eventos antigos.
func (s Store) SetSIEM(ctx context.Context, a Actor, c SIEM) error {
	if c.Categories == nil {
		c.Categories = []string{}
	}
	if !c.Valid() {
		return ErrInvalid
	}
	return s.change(ctx, a, EvSIEM, func(tx pgx.Tx) (map[string]string, error) {
		var cur SIEM
		if err := tx.QueryRow(ctx, `SELECT enabled, format, categories FROM pmo.siem_settings WHERE id FOR UPDATE`).
			Scan(&cur.Enabled, &cur.Format, &cur.Categories); err != nil {
			return nil, err
		}
		sort.Strings(cur.Categories)
		sort.Strings(c.Categories)
		if cur.Enabled == c.Enabled && cur.Format == c.Format && slices.Equal(cur.Categories, c.Categories) {
			return nil, ErrNoChange
		}
		_, err := tx.Exec(ctx, `UPDATE pmo.siem_settings SET format = $2, categories = $3, updated_at = now(), updated_by = $4,
			last_event_id = CASE WHEN $1 AND NOT enabled THEN (SELECT coalesce(max(id), 0) FROM pmo.security_events) ELSE last_event_id END,
			enabled = $1 WHERE id`, c.Enabled, c.Format, c.Categories, a.ID)
		return map[string]string{"enabled": strconv.FormatBool(c.Enabled), "format": c.Format,
			"categories": strings.Join(c.Categories, ",")}, err
	})
}

// siemEvent é o evento no formato de envio: ids, códigos e a origem, sem nome nem e-mail.
type siemEvent struct {
	ID         int64             `json:"id"`
	Time       time.Time         `json:"time"`
	Type       string            `json:"type"`
	Result     string            `json:"result"`
	ActorID    int64             `json:"actor_id,omitempty"`
	BreakGlass bool              `json:"break_glass"`
	Severity   string            `json:"severity"`
	RequestID  string            `json:"request_id,omitempty"`
	SourceIP   string            `json:"source_ip,omitempty"`
	Method     string            `json:"http_method,omitempty"`
	Path       string            `json:"path,omitempty"`
	UserAgent  string            `json:"user_agent,omitempty"`
	Detail     map[string]string `json:"detail,omitempty"`
}

// encodeSIEM monta a mensagem no formato escolhido.
func encodeSIEM(e siemEvent, format string) (string, error) {
	e.Time = e.Time.UTC()
	if format == FormatJSON {
		b, err := json.Marshal(e)
		return string(b), err
	}
	const facilityAudit = 13
	severity := map[string]int{"critical": 2, "warning": 4}[e.Severity]
	if severity == 0 {
		severity = 6 // informativo
	}
	// 32473 é o número reservado para documentação (RFC 5612); o número real entra no Gate 5.
	var sd strings.Builder
	fmt.Fprintf(&sd, `[pmo@32473 id="%d" result="%s" actor_id="%d" break_glass="%t"`, e.ID, e.Result, e.ActorID, e.BreakGlass)
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `]`, `\]`, "\n", " ", "\r", " ")
	for _, f := range [][2]string{{"request_id", e.RequestID}, {"source_ip", e.SourceIP}, {"http_method", e.Method}, {"path", e.Path}, {"user_agent", e.UserAgent}} {
		if f[1] != "" {
			fmt.Fprintf(&sd, ` %s="%s"`, f[0], esc.Replace(f[1]))
		}
	}
	keys := make([]string, 0, len(e.Detail))
	for k := range e.Detail {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&sd, ` d_%s="%s"`, sdName(k), esc.Replace(e.Detail[k]))
	}
	sd.WriteString("]")
	msgID := e.Type
	if len(msgID) > 32 {
		msgID = msgID[:32]
	}
	return fmt.Sprintf("<%d>1 %s - pmo-si - %s %s", facilityAudit*8+severity, e.Time.Format("2006-01-02T15:04:05.000Z"), msgID, sd.String()), nil
}

// sdName limita o nome do campo ao que a RFC 5424 aceita (até 32 caracteres, contando o prefixo).
func sdName(k string) string {
	k = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' {
			return r
		}
		return '_'
	}, k)
	return k[:min(len(k), 30)]
}

const siemBatch = 500

// QueueSIEM põe na fila os eventos novos das categorias escolhidas. Espera alguns segundos antes de
// ler um evento, para não pular um id que ainda está numa transação aberta.
func (s Store) QueueSIEM(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var c SIEM
		var last int64
		if err := tx.QueryRow(ctx, `SELECT enabled, format, categories, last_event_id FROM pmo.siem_settings WHERE id FOR UPDATE`).
			Scan(&c.Enabled, &c.Format, &c.Categories, &last); err != nil || !c.Enabled {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, occurred_at, event_type, result, coalesce(actor_user_id, 0), break_glass, severity,
			coalesce(request_id, ''), coalesce(host(source_ip), ''), coalesce(http_method, ''), coalesce(path, ''), coalesce(user_agent, ''), detail
			FROM pmo.security_events WHERE id > $1 AND occurred_at < now() - interval '5 seconds' ORDER BY id LIMIT $2`, last, siemBatch)
		if err != nil {
			return err
		}
		events, err := pgx.CollectRows(rows, pgx.RowToStructByPos[siemEvent])
		if err != nil || len(events) == 0 {
			return err
		}
		for _, e := range events {
			last = e.ID
			category, _, _ := strings.Cut(e.Type, ".")
			if !c.Has(category) {
				continue
			}
			payload, err := encodeSIEM(e, c.Format)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO pmo.siem_queue (event_id, format, payload) VALUES ($1, $2, $3)
				ON CONFLICT (event_id) DO NOTHING`, e.ID, c.Format, payload); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE pmo.siem_settings SET last_event_id = $1 WHERE id`, last)
		return err
	})
}

// SIEMMessage é uma linha da fila.
type SIEMMessage struct {
	ID      int64
	Payload string
	At      time.Time
}

// SIEMQueue lista as mensagens mais recentes da fila.
func (s Store) SIEMQueue(ctx context.Context, limit int) ([]SIEMMessage, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, payload, created_at FROM pmo.siem_queue ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[SIEMMessage])
}
