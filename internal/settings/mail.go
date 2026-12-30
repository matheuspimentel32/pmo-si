package settings

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Eventos do envio de e-mail (F15). O detalhe leva só nomes de campos.
const (
	EvMailUpdate = "params.mail.update"
	EvMailTest   = "params.mail.test"
	EvMailSwitch = "params.mail.switch"
)

// Mail é a configuração do envio pelo Microsoft Graph. O client secret fica em arquivo.
type Mail struct {
	PublicURL   string // começo dos links do e-mail
	TenantID    string
	ClientID    string
	Sender      string     // caixa remetente
	SecretSetAt *time.Time // também identifica o arquivo do segredo
	ExpiresOn   *time.Time
	TestedAt    *time.Time
	Enabled     bool
	Version     int64 // muda a cada gravação; liga o teste aos dados testados
}

const mailSelect = `SELECT coalesce(public_url, ''), coalesce(tenant_id::text, ''), coalesce(client_id::text, ''), coalesce(sender, ''),
	secret_set_at, secret_expires_on, tested_at, enabled, (extract(epoch FROM updated_at) * 1000000)::bigint
	FROM pmo.mail_settings WHERE id`

func scanMail(row pgx.Row) (Mail, error) {
	var c Mail
	err := row.Scan(&c.PublicURL, &c.TenantID, &c.ClientID, &c.Sender, &c.SecretSetAt, &c.ExpiresOn, &c.TestedAt, &c.Enabled, &c.Version)
	return c, err
}

// GetMail lê a configuração.
func (s Store) GetMail(ctx context.Context) (Mail, error) {
	return scanMail(s.Pool.QueryRow(ctx, mailSelect))
}

// SaveMail grava os dados. secretSetAt nil mantém o segredo atual. Mudar tenant, aplicativo, remetente ou
// segredo desliga o envio até novo teste (gatilho da 0027). Quem chama valida os dados.
func (s Store) SaveMail(ctx context.Context, a Actor, in Mail, secretSetAt *time.Time) error {
	return s.change(ctx, a, EvMailUpdate, func(tx pgx.Tx) (map[string]string, error) {
		cur, err := scanMail(tx.QueryRow(ctx, mailSelect+` FOR UPDATE`))
		if err != nil {
			return nil, err
		}
		var fields []string
		for _, f := range []struct {
			name    string
			changed bool
		}{{"public_url", cur.PublicURL != in.PublicURL}, {"tenant_id", cur.TenantID != in.TenantID}, {"client_id", cur.ClientID != in.ClientID},
			{"sender", cur.Sender != in.Sender}, {"client_secret", secretSetAt != nil}, {"secret_expires_on", !sameDay(cur.ExpiresOn, in.ExpiresOn)}} {
			if f.changed {
				fields = append(fields, f.name)
			}
		}
		if len(fields) == 0 {
			return nil, ErrNoChange
		}
		_, err = tx.Exec(ctx, `UPDATE pmo.mail_settings SET public_url = $1, tenant_id = $2::text::uuid, client_id = $3::text::uuid, sender = $4,
			secret_set_at = coalesce($5, secret_set_at), secret_expires_on = $6, updated_at = clock_timestamp(), updated_by = $7
			WHERE id`, in.PublicURL, in.TenantID, in.ClientID, in.Sender, secretSetAt, in.ExpiresOn, a.ID)
		return map[string]string{"fields": strings.Join(fields, ",")}, err
	})
}

// MarkMailTested registra o teste aceito, só se os dados ainda são os testados.
func (s Store) MarkMailTested(ctx context.Context, a Actor, version int64) error {
	return s.change(ctx, a, EvMailTest, func(tx pgx.Tx) (map[string]string, error) {
		cur, err := scanMail(tx.QueryRow(ctx, mailSelect+` FOR UPDATE`))
		if err != nil {
			return nil, err
		}
		if cur.Version != version {
			return nil, ErrInvalid
		}
		_, err = tx.Exec(ctx, `UPDATE pmo.mail_settings SET tested_at = now() WHERE id`)
		return nil, err
	})
}

// SetMailEnabled liga ou desliga. Ligar exige teste com os dados atuais, e só saem os alertas dali em diante.
func (s Store) SetMailEnabled(ctx context.Context, a Actor, on bool) error {
	return s.change(ctx, a, EvMailSwitch, func(tx pgx.Tx) (map[string]string, error) {
		cur, err := scanMail(tx.QueryRow(ctx, mailSelect+` FOR UPDATE`))
		if err != nil {
			return nil, err
		}
		if cur.Enabled == on {
			return nil, ErrNoChange
		}
		if on && cur.TestedAt == nil {
			return nil, ErrInvalid
		}
		_, err = tx.Exec(ctx, `UPDATE pmo.mail_settings SET enabled = $1,
			after_id = CASE WHEN $1 THEN (SELECT coalesce(max(id), 0) FROM pmo.outbox) ELSE after_id END WHERE id`, on)
		return map[string]string{"to": strconv.FormatBool(on)}, err
	})
}
