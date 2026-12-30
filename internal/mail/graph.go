package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	loginURL    = "https://login.microsoftonline.com/"
	graphURL    = "https://graph.microsoft.com/v1.0"
	graphScope  = "https://graph.microsoft.com/.default"
	callTimeout = 10 * time.Second
	maxResponse = 64 << 10
	maxWait     = time.Hour // teto para o Retry-After
)

// Motivos de falha, mostrados na tela e gravados no banco. Nenhum leva endereço, token ou segredo.
const (
	ReasonUnavailable = "unavailable"
	ReasonCredentials = "credentials" // tenant, aplicativo ou segredo recusado
	ReasonPermission  = "permission"  // falta Mail.Send, o consentimento ou o acesso à caixa
	ReasonSender      = "sender"      // a caixa remetente não existe
	ReasonThrottled   = "throttled"
	ReasonRejected    = "rejected" // mensagem ou destinatário recusado: não adianta repetir
)

// Error traz só o motivo. Wait é o tempo pedido pela Microsoft antes de tentar de novo.
type Error struct {
	Reason string
	Wait   time.Duration
}

func (e *Error) Error() string { return "envio de e-mail: " + e.Reason }

// Permanent diz se repetir o mesmo e-mail não adianta.
func (e *Error) Permanent() bool { return e.Reason == ReasonRejected }

// Message é um e-mail pronto.
type Message struct{ To, Subject, HTML string }

// Config são os dados do aplicativo no Entra ID e a caixa remetente.
type Config struct{ TenantID, ClientID, Secret, Sender string }

// Client envia pelo Microsoft Graph. O token fica só na memória e é pedido no primeiro envio.
type Client struct {
	cfg          Config
	login, graph string
	http         *http.Client
	token        string
}

// NewClient monta o cliente, sem acessar a rede.
func NewClient(cfg Config) *Client { return NewClientAt(cfg, loginURL, graphURL) }

// NewClientAt aponta para outros endereços. Só para testes; nenhuma configuração chega aqui.
func NewClientAt(cfg Config, login, graph string) *Client {
	return &Client{cfg: cfg, login: login, graph: graph, http: &http.Client{Timeout: callTimeout,
		// Seguir um desvio levaria o segredo ou o token a outro endereço.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Send envia uma mensagem. Sem erro quer dizer que a Microsoft aceitou, não que ela já chegou.
func (c *Client) Send(ctx context.Context, m Message) error {
	if c.token == "" {
		if err := c.authenticate(ctx); err != nil {
			return err
		}
	}
	type address struct {
		Address string `json:"address"`
	}
	type recipient struct {
		EmailAddress address `json:"emailAddress"`
	}
	body, err := json.Marshal(map[string]any{
		"message": map[string]any{"subject": m.Subject,
			"body":         map[string]string{"contentType": "HTML", "content": m.HTML},
			"toRecipients": []recipient{{address{m.To}}}},
		"saveToSentItems": false})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.graph+"/users/"+url.PathEscape(c.cfg.Sender)+"/sendMail", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	status, header, _, err := c.do(req)
	if err != nil {
		return err
	}
	return sendError(status, header)
}

func sendError(status int, h http.Header) error {
	switch {
	case status == http.StatusAccepted:
		return nil
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &Error{Reason: ReasonPermission}
	case status == http.StatusNotFound:
		return &Error{Reason: ReasonSender}
	case status == http.StatusTooManyRequests:
		return &Error{Reason: ReasonThrottled, Wait: retryAfter(h)}
	case status >= 400 && status < 500 && status != http.StatusRequestTimeout:
		return &Error{Reason: ReasonRejected}
	}
	return &Error{Reason: ReasonUnavailable, Wait: retryAfter(h)}
}

// retryAfter lê o cabeçalho em segundos, com teto.
func retryAfter(h http.Header) time.Duration {
	n, err := strconv.Atoi(h.Get("Retry-After"))
	if err != nil || n < 0 {
		return 0
	}
	return time.Duration(min(n, int(maxWait/time.Second))) * time.Second
}

// authenticate troca o segredo por um token do aplicativo (client_credentials).
func (c *Client) authenticate(ctx context.Context) error {
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {c.cfg.ClientID},
		"client_secret": {c.cfg.Secret}, "scope": {graphScope}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.login+url.PathEscape(c.cfg.TenantID)+"/oauth2/v2.0/token", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	status, header, body, err := c.do(req)
	switch {
	case err != nil:
		return err
	case status == http.StatusTooManyRequests:
		return &Error{Reason: ReasonThrottled, Wait: retryAfter(header)}
	case status >= 400 && status < 500:
		return &Error{Reason: ReasonCredentials}
	case status != http.StatusOK:
		return &Error{Reason: ReasonUnavailable}
	}
	var out struct {
		Token string `json:"access_token"`
	}
	if json.Unmarshal(body, &out) != nil || out.Token == "" {
		return &Error{Reason: ReasonUnavailable}
	}
	c.token = out.Token
	return nil
}

// do faz a chamada. O erro de rede vira só o motivo: o original pode trazer o endereço da caixa.
func (c *Client) do(req *http.Request) (int, http.Header, []byte, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, &Error{Reason: ReasonUnavailable}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return 0, nil, nil, &Error{Reason: ReasonUnavailable}
	}
	return resp.StatusCode, resp.Header, body, nil
}
