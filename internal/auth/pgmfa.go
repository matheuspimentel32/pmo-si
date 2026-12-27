package auth

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// PendingMFA implementa MFAStore.
func (s PgUsers) PendingMFA(ctx context.Context, userID int64) ([]byte, error) {
	var enc []byte
	err := s.Pool.QueryRow(ctx, `SELECT secret_enc FROM pmo.user_mfa WHERE user_id = $1 AND confirmed_at IS NULL`, userID).Scan(&enc)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return enc, err
}

// PutMFA implementa MFAStore. Se outra tela gravou primeiro, nada muda, e quem chama lê o que ficou.
func (s PgUsers) PutMFA(ctx context.Context, userID int64, old, enc []byte) error {
	if old == nil {
		_, err := s.Pool.Exec(ctx, `INSERT INTO pmo.user_mfa (user_id, secret_enc) VALUES ($1, $2) ON CONFLICT (user_id) DO NOTHING`, userID, enc)
		return err
	}
	_, err := s.Pool.Exec(ctx, `UPDATE pmo.user_mfa SET secret_enc = $3, created_at = now()
		WHERE user_id = $1 AND secret_enc = $2 AND confirmed_at IS NULL`, userID, old, enc)
	return err
}

// ConfirmMFA implementa MFAStore.
func (s PgUsers) ConfirmMFA(ctx context.Context, userID int64, enc []byte, step int64) (bool, error) {
	done := false
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE pmo.user_mfa SET confirmed_at = now(), last_step = $3
			WHERE user_id = $1 AND secret_enc = $2 AND confirmed_at IS NULL`, userID, enc, step)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		done = true
		_, err = tx.Exec(ctx, `DELETE FROM pmo.sessions WHERE user_id = $1`, userID)
		return err
	})
	return done && err == nil, err
}

// CheckCode implementa MFAStore. A linha travada põe as tentativas em fila: mandar muitos códigos ao mesmo tempo
// não passa do limite de falhas nem usa o mesmo código duas vezes.
func (s PgUsers) CheckCode(ctx context.Context, userID int64, now time.Time, match CodeMatch) (CodeResult, error) {
	var res CodeResult
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var enc []byte
		var last int64
		var locked *time.Time
		err := tx.QueryRow(ctx, `SELECT m.secret_enc, m.last_step, u.locked_until
			FROM pmo.users u JOIN pmo.user_mfa m ON m.user_id = u.id
			WHERE u.id = $1 AND u.local_login AND u.active AND m.confirmed_at IS NOT NULL FOR UPDATE`, userID).Scan(&enc, &last, &locked)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // acesso redefinido no meio: recusado
		}
		if err != nil {
			return err
		}
		if IsLocked(locked, now) {
			res.Locked = true
			return nil
		}
		step, ok := match(enc, last)
		if !ok {
			f, err := recordFailure(ctx, tx, userID, now)
			res.JustLocked = f.JustLocked
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.user_mfa SET last_step = $2 WHERE user_id = $1`, userID, step); err != nil {
			return err
		}
		res.OK = true
		return resetFailures(ctx, tx, userID)
	})
	if err != nil {
		return CodeResult{}, err
	}
	return res, nil
}
