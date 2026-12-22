// Package settings guarda os parâmetros do sistema que o administrador ajusta.
// Toda mudança grava um evento de segurança na mesma transação, com o antes e o depois.
package settings

import (
	"context"
	"errors"
	"log/slog"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"pmo-si/internal/audit"
)

// Erros devolvidos às telas.
var (
	ErrInvalid  = errors.New("settings: valor inválido")
	ErrNoChange = errors.New("settings: nada mudou")
)

// EvHealth é o evento da mudança dos limites da saúde.
const EvHealth = "params.health.update"

// Actor é quem muda o parâmetro.
type Actor struct {
	ID         int64
	BreakGlass bool
}

// Store grava no PostgreSQL. SQL sempre parametrizado.
type Store struct {
	Pool   *pgxpool.Pool
	Logger *slog.Logger
}

// change roda a mudança e grava o evento na mesma transação. fn devolve o detalhe do evento.
func (s Store) change(ctx context.Context, a Actor, event string, fn func(pgx.Tx) (map[string]string, error)) error {
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		d, err := fn(tx)
		if err != nil {
			return err
		}
		detail, err := audit.Validate(audit.Event{Type: event, Result: audit.Success, Detail: d})
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO pmo.security_events (actor_user_id, break_glass, event_type, result, detail)
			VALUES ($1, $2, $3, 'success', $4)`, a.ID, a.BreakGlass, event, detail)
		return err
	})
	if err == nil && s.Logger != nil {
		s.Logger.Info("security_event", "type", event, "result", audit.Success, "actor_id", a.ID, "break_glass", a.BreakGlass)
	}
	return err
}

// diff anota no detalhe só o que mudou.
type diff map[string]string

func (d diff) num(key string, from, to int) {
	if from != to {
		d["from_"+key], d["to_"+key] = strconv.Itoa(from), strconv.Itoa(to)
	}
}

// Health são os limites da saúde automática.
type Health struct {
	StalledDays int // dias sem atualização para ser "parado"
	Tolerance   int // pontos percentuais abaixo do planejado
	SoonDays    int // dias para vencer sem ter começado
}

// Valid repete os limites do CHECK da migração 0005.
func (h Health) Valid() bool {
	return h.StalledDays >= 1 && h.StalledDays <= 90 && h.Tolerance >= 0 && h.Tolerance <= 100 &&
		h.SoonDays >= 0 && h.SoonDays <= 30
}

// GetHealth lê os limites atuais.
func (s Store) GetHealth(ctx context.Context) (Health, error) {
	var h Health
	err := s.Pool.QueryRow(ctx, `SELECT stalled_days, tolerance, soon_days FROM pmo.health_settings WHERE id`).
		Scan(&h.StalledDays, &h.Tolerance, &h.SoonDays)
	return h, err
}

// SetHealth muda os limites.
func (s Store) SetHealth(ctx context.Context, a Actor, h Health) error {
	if !h.Valid() {
		return ErrInvalid
	}
	return s.change(ctx, a, EvHealth, func(tx pgx.Tx) (map[string]string, error) {
		var cur Health
		if err := tx.QueryRow(ctx, `SELECT stalled_days, tolerance, soon_days FROM pmo.health_settings WHERE id FOR UPDATE`).
			Scan(&cur.StalledDays, &cur.Tolerance, &cur.SoonDays); err != nil {
			return nil, err
		}
		d := diff{}
		d.num("stalled_days", cur.StalledDays, h.StalledDays)
		d.num("tolerance", cur.Tolerance, h.Tolerance)
		d.num("soon_days", cur.SoonDays, h.SoonDays)
		if len(d) == 0 {
			return nil, ErrNoChange
		}
		_, err := tx.Exec(ctx, `UPDATE pmo.health_settings SET stalled_days = $1, tolerance = $2, soon_days = $3,
			updated_at = now(), updated_by = $4 WHERE id`, h.StalledDays, h.Tolerance, h.SoonDays, a.ID)
		return d, err
	})
}

// EvTeams é o evento de ligar ou desligar o canal da equipe.
const EvTeams = "params.teams.update"

// GetTeams diz se o canal da equipe recebe mensagens.
func (s Store) GetTeams(ctx context.Context) (bool, error) {
	var on bool
	err := s.Pool.QueryRow(ctx, `SELECT enabled FROM pmo.teams_settings WHERE id`).Scan(&on)
	return on, err
}

// SetTeams liga ou desliga o canal da equipe.
func (s Store) SetTeams(ctx context.Context, a Actor, on bool) error {
	return s.change(ctx, a, EvTeams, func(tx pgx.Tx) (map[string]string, error) {
		tag, err := tx.Exec(ctx, `UPDATE pmo.teams_settings SET enabled = $1, updated_at = now(), updated_by = $2
			WHERE id AND enabled <> $1`, on, a.ID)
		if err == nil && tag.RowsAffected() == 0 {
			err = ErrNoChange
		}
		return map[string]string{"to": strconv.FormatBool(on)}, err
	})
}
