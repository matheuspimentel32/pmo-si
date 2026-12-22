// Package sso junta a configuração do login pelo Entra ID (banco), o client secret (arquivo do
// servidor) e o protocolo (internal/oidc). Funcionalidade 5.1.
package sso

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"pmo-si/internal/oidc"
	"pmo-si/internal/settings"
)

const (
	maxSecret     = 500
	maxURL        = 300
	expiryWarning = 30 * 24 * time.Hour
)

// ReasonOff indica login pelo Entra ID desligado ou incompleto.
const ReasonOff = "not_configured"

// Store é a parte da configuração que fica no banco.
type Store interface {
	GetSSO(ctx context.Context) (settings.SSO, error)
	SaveSSO(ctx context.Context, a settings.Actor, in settings.SSO, secretSetAt *time.Time) error
	MarkSSOTested(ctx context.Context, a settings.Actor, version int64) error
	SetSSOEnabled(ctx context.Context, a settings.Actor, on bool) error
}

// Manager é o login pelo Entra ID como a web o enxerga.
type Manager struct {
	store  Store
	dir    string
	test   bool // PMO_ENV=test: aceita http://localhost
	logger *slog.Logger
	// NewClient monta o cliente do protocolo. Só os testes trocam.
	NewClient func(oidc.Config) *oidc.Client

	saving sync.Mutex // uma gravação por vez, por causa dos arquivos

	mu     sync.Mutex
	client *oidc.Client // guarda os dados do provedor entre logins
	key    int64        // versão da configuração do client
}

// New monta o gerenciador. dir já deve ter passado por CheckDir.
func New(store Store, dir string, test bool, logger *slog.Logger) *Manager {
	return &Manager{store: store, dir: dir, test: test, logger: logger, NewClient: oidc.New}
}

// Status é o que as telas mostram. Nunca leva o segredo.
type Status struct {
	settings.SSO
	HasSecret   bool
	RedirectURL string
	Expiring    bool // vence em até 30 dias, ou já venceu
}

// Ready diz se há dados suficientes para testar.
func (s Status) Ready() bool {
	return s.HasSecret && s.TenantID != "" && s.ClientID != "" && s.PublicURL != ""
}

// Active diz se as pessoas podem entrar pela Microsoft.
func (s Status) Active() bool { return s.Enabled && s.Ready() }

// Status lê a situação atual.
func (m *Manager) Status(ctx context.Context) (Status, error) {
	st, _, err := m.load(ctx)
	return st, err
}

func (m *Manager) load(ctx context.Context) (Status, string, error) {
	c, err := m.store.GetSSO(ctx)
	if err != nil {
		return Status{}, "", err
	}
	secret, err := readSecret(m.dir, c.SecretSetAt)
	if err != nil {
		return Status{}, "", err
	}
	st := Status{SSO: c, HasSecret: secret != ""}
	if c.PublicURL != "" {
		st.RedirectURL = oidc.Config{PublicURL: c.PublicURL}.RedirectURL()
	}
	st.Expiring = st.HasSecret && c.ExpiresOn != nil && time.Until(*c.ExpiresOn) < expiryWarning
	return st, secret, nil
}

// clientFor devolve o cliente da configuração atual. O teste roda com o login ainda desligado,
// e só vale para a versão dos dados em que começou.
func (m *Manager) clientFor(ctx context.Context, a oidc.Attempt) (*oidc.Client, error) {
	st, secret, err := m.load(ctx)
	if err != nil {
		return nil, err
	}
	if !st.Ready() || (!a.Test && !st.Enabled) || (a.Test && a.Version != st.Version) {
		return nil, &oidc.Error{Reason: ReasonOff}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.client == nil || m.key != st.Version {
		m.key = st.Version
		m.client = m.NewClient(oidc.Config{PublicURL: st.PublicURL, TenantID: st.TenantID, ClientID: st.ClientID, ClientSecret: secret})
	}
	return m.client, nil
}

// AuthURL devolve o endereço da Microsoft para esta tentativa.
func (m *Manager) AuthURL(ctx context.Context, a oidc.Attempt) (string, error) {
	c, err := m.clientFor(ctx, a)
	if err != nil {
		return "", err
	}
	return c.AuthURL(ctx, a)
}

// Finish valida a volta da Microsoft e devolve o oid.
func (m *Manager) Finish(ctx context.Context, code string, a oidc.Attempt) (string, error) {
	c, err := m.clientFor(ctx, a)
	if err != nil {
		return "", err
	}
	return c.Finish(ctx, code, a)
}

// Input é o formulário. Secret vazio mantém o atual.
type Input struct {
	PublicURL, TenantID, ClientID, Secret, ExpiresOn string
}

// Clean tira espaços e a barra final, e põe os GUIDs em minúsculas.
func (in Input) Clean() Input {
	return Input{PublicURL: strings.TrimSuffix(strings.TrimSpace(in.PublicURL), "/"),
		TenantID: strings.ToLower(strings.TrimSpace(in.TenantID)), ClientID: strings.ToLower(strings.TrimSpace(in.ClientID)),
		Secret: strings.TrimSpace(in.Secret), ExpiresOn: strings.TrimSpace(in.ExpiresOn)}
}

// validate liga cada campo errado à chave de mensagem.
func (m *Manager) validate(in Input, hasSecret bool, now time.Time) (map[string]string, time.Time) {
	errs := map[string]string{}
	if len(in.PublicURL) > maxURL || !oidc.ValidPublicURL(in.PublicURL, m.test) {
		errs["public_url"] = "ssocfg.err.public_url"
	}
	if !oidc.ValidGUID(in.TenantID) { // recusa também "common" e "organizations"
		errs["tenant_id"] = "ssocfg.err.guid"
	}
	if !oidc.ValidGUID(in.ClientID) {
		errs["client_id"] = "ssocfg.err.guid"
	}
	switch {
	case in.Secret == "" && !hasSecret:
		errs["client_secret"] = "ssocfg.err.secret_missing"
	case oidc.ValidGUID(strings.ToLower(in.Secret)): // engano comum: copiar a coluna errada
		errs["client_secret"] = "ssocfg.err.secret_id"
	case !validSecret(in.Secret):
		errs["client_secret"] = "ssocfg.err.secret"
	}
	exp, err := time.Parse(time.DateOnly, in.ExpiresOn)
	if err != nil || (in.Secret != "" && !exp.After(now)) {
		errs["expires_on"] = "ssocfg.err.expires"
	}
	return errs, exp
}

func validSecret(s string) bool {
	return len(s) < maxSecret && !strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' })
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
	cfg := settings.SSO{PublicURL: in.PublicURL, TenantID: in.TenantID, ClientID: in.ClientID, ExpiresOn: &exp}
	if in.Secret == "" {
		return nil, m.store.SaveSSO(ctx, a, cfg, nil)
	}
	if err := writeSecret(m.dir, now, in.Secret); err != nil {
		return nil, err
	}
	if err := m.store.SaveSSO(ctx, a, cfg, &now); err != nil {
		_ = os.Remove(secretPath(m.dir, now))
		return nil, err
	}
	if err := removeOldSecrets(m.dir, now); err != nil && m.logger != nil {
		m.logger.Warn("sso_old_secret_not_removed", "error", err.Error())
	}
	return nil, nil
}

// MarkTested registra o teste com sucesso da versão indicada.
func (m *Manager) MarkTested(ctx context.Context, a settings.Actor, version int64) error {
	return m.store.MarkSSOTested(ctx, a, version)
}

// SetEnabled liga ou desliga o login.
func (m *Manager) SetEnabled(ctx context.Context, a settings.Actor, on bool) error {
	return m.store.SetSSOEnabled(ctx, a, on)
}
