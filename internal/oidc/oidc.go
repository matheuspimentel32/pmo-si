// Package oidc faz o login pelo Microsoft Entra ID (funcionalidade 5.1).
//
// O pacote só prova quem é a pessoa. Quem pode entrar e o que pode fazer continua vindo do
// PMO SI: usuário, grupo, papel. Nenhum erro daqui leva token, código, e-mail ou oid.
package oidc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	authority    = "https://login.microsoftonline.com/"
	callTimeout  = 10 * time.Second // cada chamada ao Entra ID
	totalTimeout = 20 * time.Second // a troca inteira; menor que o WriteTimeout do servidor
	maxResponse  = 1 << 20
	clockSkew    = 2 * time.Minute // S7
)

// Motivos de falha, gravados nos eventos de segurança.
const (
	ReasonUnavailable = "provider_unavailable"
	ReasonExchange    = "code_refused"
	ReasonToken       = "token_invalid"
	ReasonExpired     = "token_expired"
	ReasonNonce       = "nonce_mismatch"
	ReasonTenant      = "wrong_tenant"
	ReasonSubject     = "subject_invalid"
	ReasonMFA         = "mfa_missing"
	ReasonStale       = "login_not_recent"
)

// Error traz só o motivo e, quando existe, o código curto devolvido pelo provedor.
type Error struct{ Reason, Code string }

func (e *Error) Error() string { return "login pelo Entra ID: " + e.Reason }

func fail(reason string) error { return &Error{Reason: reason} }

var guidRe = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// ValidGUID aceita só GUID em minúsculas.
func ValidGUID(s string) bool { return guidRe.MatchString(s) }

var codeRe = regexp.MustCompile(`^[a-z_]{1,40}$`)

// SafeCode devolve o código de erro do provedor, ou vazio se tiver formato inesperado.
func SafeCode(s string) string {
	if codeRe.MatchString(s) {
		return s
	}
	return ""
}

// Config é o registro do aplicativo no Entra ID.
type Config struct {
	PublicURL    string // endereço do PMO SI, sem barra no fim
	TenantID     string
	ClientID     string
	ClientSecret string // gerado no Entra ID (D7 = B); nunca vai para log, banco ou tela
}

// RedirectURL é o endereço de retorno. Sai da configuração, nunca do cabeçalho Host.
func (c Config) RedirectURL() string { return c.PublicURL + "/sso/microsoft/callback" }

// ValidPublicURL exige https e só o endereço, sem caminho. http vale apenas para localhost, em teste.
func ValidPublicURL(raw string, test bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || raw != u.Scheme+"://"+u.Host {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && test && u.Hostname() == "localhost")
}

// Client conversa com o Entra ID. Os dados do provedor só são buscados no primeiro uso:
// com o Entra ID fora do ar, o servidor sobe e a conta de emergência entra.
type Client struct {
	cfg    Config
	issuer string
	http   *http.Client
	now    func() time.Time

	mu       sync.Mutex
	provider *gooidc.Provider
}

// New monta o cliente, sem acessar a rede.
func New(cfg Config) *Client {
	return newClient(cfg, authority+cfg.TenantID+"/v2.0", http.DefaultTransport, time.Now)
}

// NewAt aponta para outro provedor. Só para testes com provedor falso; nenhuma configuração chega aqui.
func NewAt(cfg Config, issuer string) *Client {
	return newClient(cfg, issuer, http.DefaultTransport, time.Now)
}

func newClient(cfg Config, issuer string, rt http.RoundTripper, now func() time.Time) *Client {
	return &Client{cfg: cfg, issuer: issuer, now: now, http: &http.Client{
		Timeout: callTimeout, Transport: limitedTransport{rt},
		// O provedor nunca redireciona estas chamadas; seguir levaria a credencial a outro endereço.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// limitedTransport corta respostas enormes.
type limitedTransport struct{ next http.RoundTripper }

func (t limitedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(r)
	if err == nil {
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.LimitReader(resp.Body, maxResponse), resp.Body}
	}
	return resp, err
}

// load busca os dados do provedor uma vez. A busca fica fora da trava, para um provedor lento
// não enfileirar as outras pessoas. Falha não fica guardada.
func (c *Client) load(ctx context.Context) (*gooidc.Provider, error) {
	c.mu.Lock()
	p := c.provider
	c.mu.Unlock()
	if p != nil {
		return p, nil
	}
	p, err := gooidc.NewProvider(ctx, c.issuer)
	if err != nil {
		return nil, fail(ReasonUnavailable)
	}
	c.mu.Lock()
	c.provider = p
	c.mu.Unlock()
	return p, nil
}

func (c *Client) oauth(p *gooidc.Provider) *oauth2.Config {
	ep := p.Endpoint()
	ep.AuthStyle = oauth2.AuthStyleInParams
	// profile é exigido pela Microsoft para o ID token trazer o oid.
	return &oauth2.Config{ClientID: c.cfg.ClientID, ClientSecret: c.cfg.ClientSecret, Endpoint: ep,
		RedirectURL: c.cfg.RedirectURL(),
		Scopes:      []string{gooidc.ScopeOpenID, "profile"}}
}

// AuthURL devolve o endereço do Entra ID para onde a pessoa vai.
func (c *Client) AuthURL(ctx context.Context, a Attempt) (string, error) {
	p, err := c.load(gooidc.ClientContext(ctx, c.http))
	if err != nil {
		return "", err
	}
	opts := []oauth2.AuthCodeOption{gooidc.Nonce(a.Nonce), oauth2.S256ChallengeOption(a.Verifier)}
	if a.Reauth {
		opts = append(opts, oauth2.SetAuthURLParam("prompt", "login"))
	}
	return c.oauth(p).AuthCodeURL(a.State, opts...), nil
}

// Finish troca o código pelo ID token e o valida. Devolve o oid, em minúsculas.
func (c *Client) Finish(ctx context.Context, code string, a Attempt) (string, error) {
	ctx, cancel := context.WithTimeout(gooidc.ClientContext(ctx, c.http), totalTimeout)
	defer cancel()
	p, err := c.load(ctx)
	if err != nil {
		return "", err
	}
	raw, err := c.exchange(ctx, p, code, a)
	if err != nil {
		return "", err
	}
	return c.verify(ctx, p, raw, a)
}

func (c *Client) exchange(ctx context.Context, p *gooidc.Provider, code string, a Attempt) (string, error) {
	tok, err := c.oauth(p).Exchange(ctx, code, oauth2.VerifierOption(a.Verifier))
	var refused *oauth2.RetrieveError
	if errors.As(err, &refused) {
		if refused.Response != nil && refused.Response.StatusCode >= http.StatusInternalServerError {
			return "", fail(ReasonUnavailable)
		}
		return "", &Error{Reason: ReasonExchange, Code: SafeCode(refused.ErrorCode)}
	}
	if err != nil {
		return "", fail(ReasonUnavailable)
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return "", fail(ReasonToken)
	}
	return raw, nil
}

type claims struct {
	OID      string      `json:"oid"`
	TID      string      `json:"tid"`
	AMR      []string    `json:"amr"`
	AuthTime json.Number `json:"auth_time"`
}

// verify confere assinatura (só RS256), emissor, público, validade, nonce, tenant, MFA e,
// na ação crítica, se o login é recente.
func (c *Client) verify(ctx context.Context, p *gooidc.Provider, raw string, a Attempt) (string, error) {
	tok, err := p.Verifier(&gooidc.Config{ClientID: c.cfg.ClientID,
		SupportedSigningAlgs: []string{gooidc.RS256}, Now: c.now}).Verify(ctx, raw)
	var expired *gooidc.TokenExpiredError
	if errors.As(err, &expired) {
		return "", fail(ReasonExpired)
	}
	// A biblioteca aceita o token se formos um dos públicos; aqui precisamos ser o único.
	if err != nil || len(tok.Audience) != 1 {
		return "", fail(ReasonToken)
	}
	var cl claims
	if err := tok.Claims(&cl); err != nil {
		return "", fail(ReasonToken)
	}
	oid := strings.ToLower(cl.OID)
	switch {
	case a.Nonce == "" || tok.Nonce != a.Nonce:
		return "", fail(ReasonNonce)
	case !strings.EqualFold(cl.TID, c.cfg.TenantID):
		return "", fail(ReasonTenant)
	case !ValidGUID(oid):
		return "", fail(ReasonSubject)
	case !slices.Contains(cl.AMR, "mfa"):
		return "", fail(ReasonMFA)
	case a.Reauth && !recent(cl.AuthTime, a.Started, c.now()):
		return "", fail(ReasonStale)
	}
	return oid, nil
}

// recent exige que a pessoa tenha se autenticado depois de iniciar a ação crítica,
// com tolerância para relógios diferentes. Sem auth_time, recusa.
func recent(authTime json.Number, started, now time.Time) bool {
	sec, err := authTime.Int64()
	if err != nil {
		return false
	}
	at := time.Unix(sec, 0)
	return !at.Before(started.Add(-clockSkew)) && !at.After(now.Add(clockSkew))
}
