package identity

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"pmo-si/internal/auth"
	"pmo-si/internal/oidc"
)

// Usuários locais (F9): para empresa sem SSO. Entram com senha do sistema e código do aplicativo autenticador.

// Provisional é a senha gerada pelo sistema, mostrada uma única vez a quem cadastrou.
type Provisional struct {
	Password  string
	ExpiresAt time.Time
}

// newProvisional sorteia a senha e calcula o hash antes da transação, porque o cálculo é lento de propósito.
func newProvisional() (Provisional, string, error) {
	pw, err := auth.RandomProvisional()
	if err != nil {
		return Provisional{}, "", err
	}
	hash, err := auth.HashPassword(pw)
	return Provisional{pw, time.Now().UTC().Add(auth.ProvisionalTTL)}, hash, err
}

// localSubject cria o identificador interno, que a pessoa não usa. Nunca tem o formato do Object ID.
func localSubject() (string, error) {
	b := make([]byte, 16)
	_, err := rand.Read(b)
	return "local-" + hex.EncodeToString(b), err
}

// CreateLocalUser cria a pessoa com senha provisória. Ela só vê algo depois de entrar num grupo.
func (s Store) CreateLocalUser(ctx context.Context, a Actor, in UserInput) (int64, Provisional, Result, error) {
	in = in.Clean()
	if len(ValidateUser(in, false)) > 0 {
		return 0, Provisional{}, Result{}, ErrInvalid
	}
	pw, hash, err := newProvisional()
	if err != nil {
		return 0, Provisional{}, Result{}, err
	}
	subject, err := localSubject()
	if err != nil {
		return 0, Provisional{}, Result{}, err
	}
	var id int64
	d := map[string]string{"provider": "local"}
	res, err := s.write(ctx, a, EvUserCreate, d, func(tx pgx.Tx) ([]int64, error) {
		err := tx.QueryRow(ctx, `INSERT INTO pmo.users (subject, display_name, email, password_hash, local_login, must_change_password, password_expires_at)
			VALUES ($1, $2, $3, $4, true, true, $5) RETURNING id`, subject, in.DisplayName, in.Email, hash, pw.ExpiresAt).Scan(&id)
		d["user_id"] = strconv.FormatInt(id, 10)
		return nil, err
	})
	if err != nil {
		return 0, Provisional{}, Result{}, err
	}
	return id, pw, res, nil
}

// ResetAccess gera outra senha provisória, apaga o MFA e encerra as sessões, tudo junto: ninguém cadastra
// outro celular com a senha antiga.
func (s Store) ResetAccess(ctx context.Context, a Actor, id int64) (Provisional, Result, error) {
	pw, hash, err := newProvisional()
	if err != nil {
		return Provisional{}, Result{}, err
	}
	d := map[string]string{"user_id": strconv.FormatInt(id, 10)}
	res, err := s.write(ctx, a, EvUserReset, d, func(tx pgx.Tx) ([]int64, error) {
		if err := editableUser(ctx, tx, id); err != nil {
			return nil, err
		}
		tag, err := tx.Exec(ctx, `UPDATE pmo.users SET password_hash = $2, must_change_password = true, password_expires_at = $3,
			failed_logins = 0, locked_until = NULL, updated_at = now() WHERE id = $1 AND local_login`, id, hash, pw.ExpiresAt)
		if err := rowsOr(tag, err, ErrNotLocal); err != nil {
			return nil, err
		}
		return nil, dropLocalAccess(ctx, tx, id)
	})
	if err != nil {
		return Provisional{}, Result{}, err
	}
	return pw, res, nil
}

// LinkMicrosoft troca o acesso local pelo da Microsoft, sem volta (S2). Grupos, projetos e registros continuam.
func (s Store) LinkMicrosoft(ctx context.Context, a Actor, id int64, objectID string) (Result, error) {
	if !oidc.ValidGUID(objectID) {
		return Result{}, ErrInvalid
	}
	d := map[string]string{"user_id": strconv.FormatInt(id, 10), "provider": "microsoft"}
	return s.write(ctx, a, EvUserLink, d, func(tx pgx.Tx) ([]int64, error) {
		if err := editableUser(ctx, tx, id); err != nil {
			return nil, err
		}
		tag, err := tx.Exec(ctx, `UPDATE pmo.users SET subject = $2, local_login = false, password_hash = NULL, must_change_password = false,
			password_expires_at = NULL, failed_logins = 0, locked_until = NULL, updated_at = now() WHERE id = $1 AND local_login`, id, objectID)
		if err := rowsOr(tag, err, ErrNotLocal); err != nil {
			return nil, err
		}
		return nil, dropLocalAccess(ctx, tx, id)
	})
}

// dropLocalAccess apaga o MFA e as sessões da pessoa.
func dropLocalAccess(ctx context.Context, tx pgx.Tx, id int64) error {
	if _, err := tx.Exec(ctx, `DELETE FROM pmo.user_mfa WHERE user_id = $1`, id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM pmo.sessions WHERE user_id = $1`, id)
	return err
}
