package auth

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PgUsers implementa UserStore no PostgreSQL. SQL sempre parametrizado.
type PgUsers struct{ Pool *pgxpool.Pool }

const userCols = `id, subject, display_name, email, coalesce(password_hash, ''), is_break_glass, active, locked_until, must_change_password`

func scanUser(row pgx.Row) (UserRecord, bool, error) {
	var u UserRecord
	err := row.Scan(&u.ID, &u.Subject, &u.DisplayName, &u.Email, &u.PasswordHash, &u.BreakGlass, &u.Active, &u.LockedUntil, &u.MustChange)
	if errors.Is(err, pgx.ErrNoRows) {
		return UserRecord{}, false, nil
	}
	return u, err == nil, err
}

// ByEmail busca pelo e-mail, sem diferenciar maiúsculas.
func (s PgUsers) ByEmail(ctx context.Context, email string) (UserRecord, bool, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM pmo.users WHERE lower(email) = lower($1)`, email))
}

// ByID busca pelo id interno.
func (s PgUsers) ByID(ctx context.Context, id int64) (UserRecord, bool, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM pmo.users WHERE id = $1`, id))
}

// BySubject busca pelo identificador do provedor.
func (s PgUsers) BySubject(ctx context.Context, subject string) (UserRecord, bool, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM pmo.users WHERE subject = $1`, subject))
}

// BreakGlass busca a conta root.
func (s PgUsers) BreakGlass(ctx context.Context) (UserRecord, bool, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM pmo.users WHERE is_break_glass`))
}

// GroupNames lista os grupos do usuário.
func (s PgUsers) GroupNames(ctx context.Context, userID int64) ([]string, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT g.name FROM pmo.user_groups ug JOIN pmo.groups g ON g.id = ug.group_id
		 WHERE ug.user_id = $1 ORDER BY g.name`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// RecordFailure soma uma falha de forma atômica; na quinta, bloqueia e zera o contador.
func (s PgUsers) RecordFailure(ctx context.Context, userID int64, now time.Time) (FailureResult, error) {
	var locked bool
	err := s.Pool.QueryRow(ctx,
		`UPDATE pmo.users SET
		   failed_logins = CASE WHEN failed_logins + 1 >= $2 THEN 0 ELSE failed_logins + 1 END,
		   locked_until  = CASE WHEN failed_logins + 1 >= $2 THEN $3 ELSE locked_until END,
		   updated_at    = now()
		 WHERE id = $1
		 RETURNING failed_logins = 0 AND locked_until = $3`,
		userID, MaxFailures, LockUntil(now)).Scan(&locked)
	return FailureResult{JustLocked: locked}, err
}

// ResetFailures zera o contador depois de um login certo.
func (s PgUsers) ResetFailures(ctx context.Context, userID int64) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE pmo.users SET failed_logins = 0, locked_until = NULL, updated_at = now()
		 WHERE id = $1 AND (failed_logins <> 0 OR locked_until IS NOT NULL)`, userID)
	return err
}

// ReplaceRootPassword implementa a troca obrigatória. A condição sobre o hash antigo impede que duas
// trocas ao mesmo tempo, ou um "break-glass reset" no meio, sejam sobrescritos.
func (s PgUsers) ReplaceRootPassword(ctx context.Context, userID int64, oldHash, newHash string) (bool, error) {
	changed := false
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE pmo.users SET password_hash = $3, must_change_password = false,
			   failed_logins = 0, locked_until = NULL, updated_at = now()
			 WHERE id = $1 AND is_break_glass AND must_change_password AND password_hash = $2`, userID, oldHash, newHash)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		changed = true
		_, err = tx.Exec(ctx, `DELETE FROM pmo.sessions WHERE user_id = $1`, userID)
		return err
	})
	return changed && err == nil, err
}

// SetProvisionalRootPassword cria o root ou troca a senha dele, exige nova troca no próximo acesso e
// encerra as sessões do root. Quem chama tem acesso ao servidor; nenhuma rota web usa esta função.
func SetProvisionalRootPassword(ctx context.Context, tx pgx.Tx, password string) (int64, error) {
	hash, err := HashPassword(password)
	if err != nil {
		return 0, err
	}
	var id int64
	err = tx.QueryRow(ctx,
		`UPDATE pmo.users SET password_hash = $1, must_change_password = true,
		   failed_logins = 0, locked_until = NULL, updated_at = now()
		 WHERE is_break_glass RETURNING id`, hash).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx,
			`INSERT INTO pmo.users (subject, display_name, email, password_hash, is_break_glass, must_change_password)
			 VALUES ('root', 'root (emergência)', $1, $2, true, true) RETURNING id`,
			BreakGlassEmail, hash).Scan(&id)
	}
	if err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, `DELETE FROM pmo.sessions WHERE user_id = $1`, id)
	return id, err
}

// PgSessions guarda sessões no PostgreSQL.
type PgSessions struct{ Pool *pgxpool.Pool }

// Create grava a sessão nova.
func (s PgSessions) Create(ctx context.Context, sess Session) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO pmo.sessions (id_hash, user_id, csrf_token, created_at, last_seen_at, expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		sess.IDHash, sess.UserID, sess.CSRF, sess.CreatedAt, sess.LastSeenAt, sess.ExpiresAt)
	return err
}

// Get busca a sessão pelo hash do ID.
func (s PgSessions) Get(ctx context.Context, idHash []byte) (Session, bool, error) {
	var sess Session
	err := s.Pool.QueryRow(ctx,
		`SELECT id_hash, user_id, csrf_token, created_at, last_seen_at, expires_at, reauth_at, tv_only
		 FROM pmo.sessions WHERE id_hash = $1`, idHash).
		Scan(&sess.IDHash, &sess.UserID, &sess.CSRF, &sess.CreatedAt, &sess.LastSeenAt, &sess.ExpiresAt, &sess.ReauthAt, &sess.TVOnly)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, false, nil
	}
	return sess, err == nil, err
}

// Touch renova a inatividade.
func (s PgSessions) Touch(ctx context.Context, idHash []byte, now time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE pmo.sessions SET last_seen_at = $2 WHERE id_hash = $1`, idHash, now)
	return err
}

// EnterTV trava a sessão no modo TV.
func (s PgSessions) EnterTV(ctx context.Context, idHash []byte, now time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE pmo.sessions SET tv_only = true, reauth_at = NULL, expires_at = $2 WHERE id_hash = $1`,
		idHash, now.Add(TVLimit))
	return err
}

// MarkReauth registra a reautenticação. Se a sessão estava no modo TV, destrava e volta ao teto normal,
// contado da senha digitada agora.
func (s PgSessions) MarkReauth(ctx context.Context, idHash []byte, now time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE pmo.sessions SET reauth_at = $2::timestamptz, tv_only = false,
		last_seen_at = CASE WHEN tv_only THEN $2::timestamptz ELSE last_seen_at END,
		expires_at = CASE WHEN tv_only THEN $3::timestamptz ELSE expires_at END WHERE id_hash = $1`, idHash, now, now.Add(AbsoluteLimit))
	return err
}

// Delete apaga a sessão (logout ou expiração).
func (s PgSessions) Delete(ctx context.Context, idHash []byte) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM pmo.sessions WHERE id_hash = $1`, idHash)
	return err
}

// DeleteForUser apaga todas as sessões do usuário (ex.: troca da senha do root).
func (s PgSessions) DeleteForUser(ctx context.Context, userID int64) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM pmo.sessions WHERE user_id = $1`, userID)
	return err
}

// DeleteExpired limpa sessões vencidas pelo teto ou pela inatividade.
func (s PgSessions) DeleteExpired(ctx context.Context, now time.Time) error {
	_, err := s.Pool.Exec(ctx,
		`DELETE FROM pmo.sessions WHERE expires_at <= $1 OR (last_seen_at <= $2 AND NOT tv_only)`,
		now, now.Add(-IdleTimeout))
	return err
}
