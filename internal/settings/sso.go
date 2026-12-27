package settings

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"pmo-si/internal/audit"
	"pmo-si/internal/identity"
)

// Eventos da configuração do login pelo Entra ID (5.1). O detalhe leva só nomes de campos.
const (
	EvSSOUpdate = "identity.sso.update"
	EvSSOTest   = "identity.sso.test"
	EvSSOSwitch = "identity.sso.switch"
	// Efeito do SSO nos usuários locais (F9): só ids e quantidade.
	EvLocalBlock   = "identity.local_users.block"
	EvLocalRelease = "identity.local_users.release"
)

// SSO é a configuração do login pelo Entra ID. O client secret não passa por aqui: fica em arquivo.
type SSO struct {
	PublicURL   string
	TenantID    string
	ClientID    string
	SecretSetAt *time.Time // também identifica o arquivo do segredo
	ExpiresOn   *time.Time // vencimento informado por quem colou o segredo
	TestedAt    *time.Time
	Enabled     bool
	Version     int64 // muda a cada gravação; liga o teste aos dados testados
	LocalUsers  int   // usuários locais ativos: param de entrar ao ligar e voltam ao desligar (F9)
}

const ssoSelect = `SELECT coalesce(public_url, ''), coalesce(tenant_id::text, ''), coalesce(client_id::text, ''),
	secret_set_at, secret_expires_on, tested_at, enabled, (extract(epoch FROM updated_at) * 1000000)::bigint,
	(SELECT count(*) FROM pmo.users WHERE local_login AND active)
	FROM pmo.sso_settings WHERE id`

func scanSSO(row pgx.Row) (SSO, error) {
	var c SSO
	err := row.Scan(&c.PublicURL, &c.TenantID, &c.ClientID, &c.SecretSetAt, &c.ExpiresOn, &c.TestedAt, &c.Enabled, &c.Version, &c.LocalUsers)
	return c, err
}

// GetSSO lê a configuração.
func (s Store) GetSSO(ctx context.Context) (SSO, error) {
	return scanSSO(s.Pool.QueryRow(ctx, ssoSelect))
}

// SaveSSO grava os dados da conexão. secretSetAt nil mantém o segredo atual.
// Mudar endereço, tenant, aplicativo ou segredo desliga o login até novo teste (gatilho da 0013).
// Quem chama valida os dados.
func (s Store) SaveSSO(ctx context.Context, a Actor, in SSO, secretSetAt *time.Time) error {
	return s.change(ctx, a, EvSSOUpdate, func(tx pgx.Tx) (map[string]string, error) {
		cur, err := scanSSO(tx.QueryRow(ctx, ssoSelect+` FOR UPDATE`))
		if err != nil {
			return nil, err
		}
		var fields []string
		add := func(name string, changed bool) {
			if changed {
				fields = append(fields, name)
			}
		}
		add("public_url", cur.PublicURL != in.PublicURL)
		add("tenant_id", cur.TenantID != in.TenantID)
		add("client_id", cur.ClientID != in.ClientID)
		add("client_secret", secretSetAt != nil)
		add("secret_expires_on", !sameDay(cur.ExpiresOn, in.ExpiresOn))
		if len(fields) == 0 {
			return nil, ErrNoChange
		}
		var on bool
		err = tx.QueryRow(ctx, `UPDATE pmo.sso_settings SET public_url = $1, tenant_id = $2::text::uuid, client_id = $3::text::uuid,
			secret_set_at = coalesce($4, secret_set_at), secret_expires_on = $5, updated_at = clock_timestamp(), updated_by = $6
			WHERE id RETURNING enabled`, in.PublicURL, in.TenantID, in.ClientID, secretSetAt, in.ExpiresOn, a.ID).Scan(&on)
		if err == nil && cur.Enabled && !on { // o gatilho desligou o login
			err = switchLocalUsers(ctx, tx, a, false)
		}
		return map[string]string{"fields": strings.Join(fields, ",")}, err
	})
}

func sameDay(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Format(time.DateOnly) == b.Format(time.DateOnly)
}

// MarkSSOTested registra o teste com sucesso, só se os dados ainda são os testados.
func (s Store) MarkSSOTested(ctx context.Context, a Actor, version int64) error {
	return s.change(ctx, a, EvSSOTest, func(tx pgx.Tx) (map[string]string, error) {
		cur, err := scanSSO(tx.QueryRow(ctx, ssoSelect+` FOR UPDATE`))
		if err != nil {
			return nil, err
		}
		if cur.Version != version {
			return nil, ErrInvalid
		}
		_, err = tx.Exec(ctx, `UPDATE pmo.sso_settings SET tested_at = now() WHERE id`)
		return nil, err
	})
}

// SetSSOEnabled liga ou desliga. Ligar exige teste com os dados atuais.
func (s Store) SetSSOEnabled(ctx context.Context, a Actor, on bool) error {
	return s.change(ctx, a, EvSSOSwitch, func(tx pgx.Tx) (map[string]string, error) {
		cur, err := scanSSO(tx.QueryRow(ctx, ssoSelect+` FOR UPDATE`))
		if err != nil {
			return nil, err
		}
		if cur.Enabled == on {
			return nil, ErrNoChange
		}
		if on && cur.TestedAt == nil {
			return nil, ErrInvalid
		}
		if _, err = tx.Exec(ctx, `UPDATE pmo.sso_settings SET enabled = $1 WHERE id`, on); err == nil {
			err = switchLocalUsers(ctx, tx, a, on)
		}
		return map[string]string{"to": strconv.FormatBool(on)}, err
	})
}

// switchLocalUsers acompanha a mudança do SSO, na mesma transação: ao ligar, encerra as sessões dos usuários
// locais; nos dois sentidos, registra quem foi afetado. A recusa do login é conferida em auth.LocalAllowed.
func switchLocalUsers(ctx context.Context, tx pgx.Tx, a Actor, block bool) error {
	event := EvLocalRelease
	if block {
		event = EvLocalBlock
		if _, err := tx.Exec(ctx, `DELETE FROM pmo.sessions s USING pmo.users u WHERE u.id = s.user_id AND u.local_login`); err != nil {
			return err
		}
	}
	rows, err := tx.Query(ctx, `SELECT id FROM pmo.users WHERE local_login AND active ORDER BY id`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil || len(ids) == 0 {
		return err
	}
	return audit.Insert(ctx, tx, audit.Event{ActorID: audit.ID(a.ID), BreakGlass: a.BreakGlass, Type: event, Result: audit.Success,
		Detail: map[string]string{"count": strconv.Itoa(len(ids)), "user_ids": identity.JoinIDs(ids)}})
}

// LocalLogin diz se os usuários locais podem entrar: só com o SSO desligado. Falha da Microsoft ou segredo
// ausente não os libera, e erro de leitura vira recusa em quem chama.
func (s Store) LocalLogin(ctx context.Context) (bool, error) {
	var on bool
	err := s.Pool.QueryRow(ctx, `SELECT enabled FROM pmo.sso_settings WHERE id`).Scan(&on)
	return err == nil && !on, err
}
