// Package mail envia os alertas por e-mail pelo Microsoft Graph (F15). Junta a configuração (banco), o
// client secret (arquivo do servidor), a fila (internal/notify) e o envio.
package mail

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"pmo-si/internal/identity"
	"pmo-si/internal/notify"
	"pmo-si/internal/oidc"
	"pmo-si/internal/settings"
)

const (
	maxSecret     = 500
	maxURL        = 300
	expiryWarning = 30 * 24 * time.Hour
	batch         = 25 // por minuto; o Exchange Online aceita 30 por caixa
	firstWait     = 5 * time.Minute
	giveUpAfter   = 24 * time.Hour
	markTimeout   = 5 * time.Second
)

// ErrNotReady indica dados incompletos para testar.
var ErrNotReady = errors.New("envio de e-mail: configuração incompleta")

// Store é a parte da configuração que fica no banco.
type Store interface {
	GetMail(ctx context.Context) (settings.Mail, error)
	SaveMail(ctx context.Context, a settings.Actor, in settings.Mail, secretSetAt *time.Time) error
	MarkMailTested(ctx context.Context, a settings.Actor, version int64) error
	SetMailEnabled(ctx context.Context, a settings.Actor, on bool) error
}

// Queue é a caixa de saída dos alertas.
type Queue interface {
	Claim(ctx context.Context) (notify.Outgoing, bool, error)
	Finish(ctx context.Context, id int64, status, reason string, wait time.Duration) error
}

// Render escreve o alerta no idioma de quem recebe. publicURL é o começo dos links.
type Render func(m notify.Message, publicURL string) (subject, html string, err error)

// Manager é o envio de e-mail como a web e o servidor o enxergam.
type Manager struct {
	store  Store
	queue  Queue
	render Render
	dir    string
	test   bool // PMO_ENV=test: aceita http://localhost
	logger *slog.Logger
	// NewClient monta o cliente do Graph. Só os testes trocam.
	NewClient func(Config) *Client
	saving    sync.Mutex // uma gravação por vez, por causa dos arquivos
}

// New monta o gerenciador. dir já deve ter passado por sso.CheckDir.
func New(store Store, queue Queue, render Render, dir string, test bool, logger *slog.Logger) *Manager {
	return &Manager{store: store, queue: queue, render: render, dir: dir, test: test, logger: logger, NewClient: NewClient}
}

// Status é o que as telas mostram. Nunca leva o segredo.
type Status struct {
	settings.Mail
	HasSecret bool
	Expiring  bool // vence em até 30 dias, ou já venceu
}

// Ready diz se há dados suficientes para testar.
func (s Status) Ready() bool {
	return s.HasSecret && s.TenantID != "" && s.ClientID != "" && s.Sender != "" && s.PublicURL != ""
}

// Active diz se os alertas saem por e-mail.
func (s Status) Active() bool { return s.Enabled && s.Ready() }

// Status lê a situação atual.
func (m *Manager) Status(ctx context.Context) (Status, error) {
	st, _, err := m.load(ctx)
	return st, err
}

func (m *Manager) load(ctx context.Context) (Status, Config, error) {
	c, err := m.store.GetMail(ctx)
	if err != nil {
		return Status{}, Config{}, err
	}
	secret, err := readSecret(m.dir, c.SecretSetAt)
	if err != nil {
		return Status{}, Config{}, err
	}
	st := Status{Mail: c, HasSecret: secret != ""}
	st.Expiring = st.HasSecret && c.ExpiresOn != nil && time.Until(*c.ExpiresOn) < expiryWarning
	return st, Config{TenantID: c.TenantID, ClientID: c.ClientID, Secret: secret, Sender: c.Sender}, nil
}

// Input é o formulário. Secret vazio mantém o atual.
type Input struct {
	PublicURL, TenantID, ClientID, Sender, Secret, ExpiresOn string
}

// Clean tira espaços e a barra final, e põe os GUIDs em minúsculas.
func (in Input) Clean() Input {
	return Input{PublicURL: strings.TrimSuffix(strings.TrimSpace(in.PublicURL), "/"),
		TenantID: strings.ToLower(strings.TrimSpace(in.TenantID)), ClientID: strings.ToLower(strings.TrimSpace(in.ClientID)),
		Sender: strings.TrimSpace(in.Sender), Secret: strings.TrimSpace(in.Secret), ExpiresOn: strings.TrimSpace(in.ExpiresOn)}
}

// validate liga cada campo errado à chave de mensagem.
func (m *Manager) validate(in Input, hasSecret bool, now time.Time) (map[string]string, time.Time) {
	errs := map[string]string{}
	if len(in.PublicURL) > maxURL || !oidc.ValidPublicURL(in.PublicURL, m.test) {
		errs["public_url"] = "ssocfg.err.public_url"
	}
	if !oidc.ValidGUID(in.TenantID) {
		errs["tenant_id"] = "ssocfg.err.guid"
	}
	if !oidc.ValidGUID(in.ClientID) {
		errs["client_id"] = "ssocfg.err.guid"
	}
	if !identity.ValidEmail(in.Sender) {
		errs["sender"] = "mailcfg.err.sender"
	}
	switch {
	case in.Secret == "" && !hasSecret:
		errs["client_secret"] = "ssocfg.err.secret_missing"
	case oidc.ValidGUID(strings.ToLower(in.Secret)): // engano comum: copiar a coluna errada
		errs["client_secret"] = "ssocfg.err.secret_id"
	case len(in.Secret) >= maxSecret || strings.ContainsFunc(in.Secret, func(r rune) bool { return r <= ' ' || r > '~' }):
		errs["client_secret"] = "ssocfg.err.secret"
	}
	exp, err := time.Parse(time.DateOnly, in.ExpiresOn)
	if err != nil || (in.Secret != "" && !exp.After(now)) {
		errs["expires_on"] = "ssocfg.err.expires"
	}
	return errs, exp
}

// Save valida e grava. Devolve os campos com erro, se houver.
func (m *Manager) Save(ctx context.Context, a settings.Actor, in Input) (map[string]string, error) {
	m.saving.Lock()
	defer m.saving.Unlock()
	st, _, err := m.load(ctx)
	if err != nil {
		return nil, err
	}
	in = in.Clean()
	now := time.Now().UTC().Truncate(time.Microsecond)
	errs, exp := m.validate(in, st.HasSecret, now)
	if len(errs) > 0 {
		return errs, nil
	}
	cfg := settings.Mail{PublicURL: in.PublicURL, TenantID: in.TenantID, ClientID: in.ClientID, Sender: in.Sender, ExpiresOn: &exp}
	if in.Secret == "" {
		return nil, m.store.SaveMail(ctx, a, cfg, nil)
	}
	if err := writeSecret(m.dir, now, in.Secret); err != nil {
		return nil, err
	}
	if err := m.store.SaveMail(ctx, a, cfg, &now); err != nil {
		_ = os.Remove(secretPath(m.dir, now))
		return nil, err
	}
	if err := removeOldSecrets(m.dir, now); err != nil && m.logger != nil {
		m.logger.Warn("mail_old_secret_not_removed", "error", err.Error())
	}
	return nil, nil
}

// SetEnabled liga ou desliga o envio.
func (m *Manager) SetEnabled(ctx context.Context, a settings.Actor, on bool) error {
	return m.store.SetMailEnabled(ctx, a, on)
}

// Test envia uma mensagem com os dados salvos, mesmo com o envio desligado, e registra o sucesso.
func (m *Manager) Test(ctx context.Context, a settings.Actor, msg Message) error {
	st, cfg, err := m.load(ctx)
	if err != nil {
		return err
	}
	if !st.Ready() {
		return ErrNotReady
	}
	if err := m.NewClient(cfg).Send(ctx, msg); err != nil {
		return err
	}
	return m.store.MarkMailTested(ctx, a, st.Version)
}

// Deliver envia os alertas que esperam na fila. Falha que atinge todos os envios para a rodada;
// a próxima, um minuto depois, tenta o alerta seguinte.
func (m *Manager) Deliver(ctx context.Context) error {
	st, cfg, err := m.load(ctx)
	if err != nil || !st.Active() {
		return err
	}
	client := m.NewClient(cfg)
	for range batch {
		out, ok, err := m.queue.Claim(ctx)
		if err != nil || !ok {
			return err
		}
		stop, err := m.deliver(ctx, client, out, st.PublicURL)
		if err != nil || stop {
			return err
		}
	}
	return nil
}

func (m *Manager) deliver(ctx context.Context, client *Client, out notify.Outgoing, publicURL string) (stop bool, err error) {
	status, reason, wait := notify.Sent, "", time.Duration(0)
	if out.Email == "" { // desativada ou excluída depois do alerta
		status, reason = notify.Skipped, "inactive"
	} else {
		subject, html, err := m.render(out.Message, publicURL)
		if err != nil {
			return true, err // o alerta volta para a fila sozinho, depois do prazo de interrupção
		}
		if err := client.Send(ctx, Message{To: out.Email, Subject: subject, HTML: html}); err != nil {
			status, reason, wait, stop = outcome(err, out)
			if m.logger != nil {
				m.logger.Error("mail_not_sent", "outbox_id", out.ID, "reason", reason, "status", status)
			}
		}
	}
	// O resultado é gravado mesmo com o servidor parando: sem ele, o e-mail sairia de novo.
	mark, cancel := context.WithTimeout(context.WithoutCancel(ctx), markTimeout)
	defer cancel()
	return stop, m.queue.Finish(mark, out.ID, status, reason, wait)
}

// outcome decide o que fazer com um envio que falhou.
func outcome(err error, out notify.Outgoing) (status, reason string, wait time.Duration, stop bool) {
	e := &Error{Reason: ReasonUnavailable}
	errors.As(err, &e)
	if e.Permanent() {
		return notify.Failed, e.Reason, 0, false
	}
	if out.Attempts > 1 && time.Since(out.At) > giveUpAfter {
		return notify.Failed, e.Reason, 0, true
	}
	wait = min(time.Duration(out.Attempts)*firstWait, time.Hour)
	return notify.Retry, e.Reason, max(wait, e.Wait), true
}
