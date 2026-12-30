package notify

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"pmo-si/internal/project"
)

// Envio dos alertas por e-mail (F15). A caixa de saída não muda; a situação fica em pmo.mail_deliveries.

// Situações gravadas ao terminar um envio.
const (
	Sent    = "sent"
	Retry   = "retry"
	Failed  = "failed"
	Skipped = "skipped"
)

// claimFor é quanto tempo um envio pode levar. Depois disso, é dado como interrompido e volta para a fila.
const claimFor = 10 * time.Minute

// Outgoing é um alerta reservado para envio. Email vazio = a pessoa não recebe mais.
type Outgoing struct {
	Message
	UserID   int64
	Email    string
	Attempts int
}

// Claim reserva o próximo alerta. Com duas cópias do servidor, só uma fica com ele; a outra tenta depois.
func (s Store) Claim(ctx context.Context) (Outgoing, bool, error) {
	var o Outgoing
	err := s.Pool.QueryRow(ctx, `INSERT INTO pmo.mail_deliveries AS d (outbox_id, status, next_attempt_at)
		SELECT o.id, 'sending', now() + $1::interval
		FROM pmo.outbox o JOIN pmo.mail_settings ms ON ms.enabled AND o.id > ms.after_id
		LEFT JOIN pmo.mail_deliveries c ON c.outbox_id = o.id
		WHERE o.channel = 'email' AND (c.outbox_id IS NULL OR (c.status IN ('sending', 'retry') AND c.next_attempt_at <= now()))
		ORDER BY o.id LIMIT 1
		ON CONFLICT (outbox_id) DO UPDATE SET status = 'sending', attempts = d.attempts + 1, next_attempt_at = EXCLUDED.next_attempt_at, updated_at = now()
			WHERE d.status IN ('sending', 'retry') AND d.next_attempt_at <= now()
		RETURNING d.outbox_id, d.attempts`, claimFor).Scan(&o.ID, &o.Attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, false, nil
	}
	if err != nil {
		return o, false, err
	}
	err = s.Pool.QueryRow(ctx, `SELECT o.channel, o.kind, o.lang, o.items, o.created_at, u.id,
		CASE WHEN u.active AND u.deleted_at IS NULL AND NOT u.is_break_glass THEN u.email ELSE '' END
		FROM pmo.outbox o JOIN pmo.users u ON u.id = o.user_id WHERE o.id = $1`, o.ID).
		Scan(&o.Channel, &o.Kind, &o.Lang, &o.Items, &o.At, &o.UserID, &o.Email)
	if err != nil {
		return o, false, err
	}
	// Só entram os títulos que a pessoa pode abrir agora.
	return o, true, s.fillTitles(ctx, project.Actor{ID: o.UserID}, []Message{o.Message})
}

// Finish grava o resultado. wait só vale para Retry.
func (s Store) Finish(ctx context.Context, id int64, status, reason string, wait time.Duration) error {
	_, err := s.Pool.Exec(ctx, `UPDATE pmo.mail_deliveries SET status = $2, reason = nullif($3, ''),
		next_attempt_at = now() + $4::interval, updated_at = now() WHERE outbox_id = $1 AND status = 'sending'`, id, status, reason, wait)
	return err
}
