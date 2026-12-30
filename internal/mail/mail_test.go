package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/notify"
	"pmo-si/internal/settings"
)

const (
	guid   = "11111111-1111-1111-1111-111111111111"
	secret = "segredo~sintetico"
)

// fakeMicrosoft responde ao token e ao sendMail. Zero em um código quer dizer sucesso.
type fakeMicrosoft struct {
	tokenStatus, sendStatus int
	retry                   string
	tokens                  int
	sent                    []map[string]any
	path, auth, form        string
}

func (f *fakeMicrosoft) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token") {
		f.tokens++
		_ = r.ParseForm()
		f.form = r.PostForm.Encode()
		if f.tokenStatus != 0 {
			w.WriteHeader(f.tokenStatus)
			return
		}
		_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3599,"access_token":"tok-1"}`))
		return
	}
	f.path, f.auth = r.URL.Path, r.Header.Get("Authorization")
	if f.sendStatus != 0 {
		w.Header().Set("Retry-After", f.retry)
		w.Header().Set("Location", "/outro")
		w.WriteHeader(f.sendStatus)
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.sent = append(f.sent, body)
	w.WriteHeader(http.StatusAccepted)
}

func fake(t *testing.T) (*fakeMicrosoft, func(Config) *Client) {
	t.Helper()
	f := &fakeMicrosoft{}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, func(c Config) *Client { return NewClientAt(c, srv.URL+"/", srv.URL+"/v1.0") }
}

func TestSend(t *testing.T) {
	f, client := fake(t)
	c := client(Config{TenantID: guid, ClientID: guid, Secret: secret, Sender: "pmo@example.com"})
	for range 2 {
		if err := c.Send(context.Background(), Message{To: "ana@example.com", Subject: "Assunto", HTML: "<p>Oi</p>"}); err != nil {
			t.Fatal(err)
		}
	}
	if f.tokens != 1 {
		t.Errorf("um token por rodada: %d", f.tokens)
	}
	if f.path != "/v1.0/users/pmo@example.com/sendMail" || f.auth != "Bearer tok-1" {
		t.Errorf("chamada: %q %q", f.path, f.auth)
	}
	if f.form != "client_id="+guid+"&client_secret=segredo~sintetico&grant_type=client_credentials&scope=https%3A%2F%2Fgraph.microsoft.com%2F.default" {
		t.Errorf("token: %q", f.form)
	}
	got, _ := json.Marshal(f.sent[0])
	want := `{"message":{"body":{"content":"\u003cp\u003eOi\u003c/p\u003e","contentType":"HTML"},"subject":"Assunto","toRecipients":[{"emailAddress":{"address":"ana@example.com"}}]},"saveToSentItems":false}`
	if string(got) != want {
		t.Errorf("corpo: %s", got)
	}
}

func TestSendErrors(t *testing.T) {
	for name, c := range map[string]struct {
		token, send int
		retry       string
		want        Error
	}{
		"segredo recusado":    {token: 401, want: Error{Reason: ReasonCredentials}},
		"login fora do ar":    {token: 503, want: Error{Reason: ReasonUnavailable}},
		"sem permissão":       {send: 403, want: Error{Reason: ReasonPermission}},
		"caixa inexistente":   {send: 404, want: Error{Reason: ReasonSender}},
		"destinatário":        {send: 400, want: Error{Reason: ReasonRejected}},
		"limite":              {send: 429, retry: "90", want: Error{Reason: ReasonThrottled, Wait: 90 * time.Second}},
		"espera absurda":      {send: 429, retry: "999999999", want: Error{Reason: ReasonThrottled, Wait: time.Hour}},
		"Graph fora do ar":    {send: 503, want: Error{Reason: ReasonUnavailable}},
		"desvio não seguido":  {send: 302, want: Error{Reason: ReasonUnavailable}},
		"200 não é aceitação": {send: 200, want: Error{Reason: ReasonUnavailable}},
	} {
		f, client := fake(t)
		f.tokenStatus, f.sendStatus, f.retry = c.token, c.send, c.retry
		err := client(Config{TenantID: guid, ClientID: guid, Secret: secret, Sender: "pmo@example.com"}).Send(context.Background(), Message{To: "ana@example.com"})
		var got *Error
		if !errors.As(err, &got) || *got != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Erro de rede não leva o endereço da caixa nem o segredo para o log.
	err := NewClientAt(Config{TenantID: guid, Secret: secret, Sender: "pmo@example.com"}, "http://127.0.0.1:1/", "http://127.0.0.1:1").Send(context.Background(), Message{})
	if err == nil || err.Error() != "envio de e-mail: unavailable" {
		t.Errorf("erro de rede: %v", err)
	}
}

type memStore struct {
	c    settings.Mail
	fail error
}

func (m *memStore) GetMail(context.Context) (settings.Mail, error) { return m.c, nil }
func (m *memStore) SaveMail(_ context.Context, _ settings.Actor, in settings.Mail, at *time.Time) error {
	if m.fail != nil {
		return m.fail
	}
	if at == nil {
		at = m.c.SecretSetAt
	}
	in.SecretSetAt, in.Version = at, m.c.Version+1
	m.c = in
	return nil
}
func (m *memStore) MarkMailTested(_ context.Context, _ settings.Actor, v int64) error {
	if v != m.c.Version {
		return settings.ErrInvalid
	}
	now := time.Now()
	m.c.TestedAt = &now
	return nil
}
func (m *memStore) SetMailEnabled(_ context.Context, _ settings.Actor, on bool) error {
	m.c.Enabled = on
	return nil
}

type finished struct {
	id             int64
	status, reason string
	wait           time.Duration
}

type memQueue struct {
	items []notify.Outgoing
	done  []finished
}

func (q *memQueue) Claim(context.Context) (notify.Outgoing, bool, error) {
	if len(q.items) == 0 {
		return notify.Outgoing{}, false, nil
	}
	o := q.items[0]
	q.items = q.items[1:]
	return o, true, nil
}
func (q *memQueue) Finish(ctx context.Context, id int64, status, reason string, wait time.Duration) error {
	q.done = append(q.done, finished{id, status, reason, wait})
	return ctx.Err()
}

func input() Input {
	return Input{PublicURL: " https://pmo.example.com/ ", TenantID: strings.ToUpper(guid), ClientID: guid, Sender: " pmo@example.com ",
		Secret: secret, ExpiresOn: time.Now().AddDate(1, 0, 0).Format(time.DateOnly)}
}

func setup(t *testing.T) (*Manager, *memStore, *memQueue, *fakeMicrosoft, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	st, q := &memStore{}, &memQueue{}
	render := func(m notify.Message, u string) (string, string, error) { return m.Kind, u, nil }
	m := New(st, q, render, dir, false, slog.New(slog.NewTextHandler(&log, nil)))
	f, client := fake(t)
	m.NewClient = client
	return m, st, q, f, &log
}

func save(t *testing.T, m *Manager, in Input) {
	t.Helper()
	if errs, err := m.Save(context.Background(), settings.Actor{}, in); err != nil || len(errs) > 0 {
		t.Fatal(errs, err)
	}
}

func TestSaveKeepsSecretInPrivateFile(t *testing.T) {
	m, st, _, _, _ := setup(t)
	other := filepath.Join(m.dir, "entra-secret-1")
	if err := os.WriteFile(other, []byte("login"), 0o600); err != nil {
		t.Fatal(err)
	}
	save(t, m, input())
	time.Sleep(2 * time.Microsecond)
	in := input()
	in.Secret = "segundo"
	save(t, m, in)
	files, _ := filepath.Glob(filepath.Join(m.dir, secretPrefix+"*"))
	if len(files) != 1 {
		t.Fatalf("o segredo antigo deveria sair: %v", files)
	}
	if fi, _ := os.Stat(files[0]); fi.Mode().Perm() != 0o600 {
		t.Errorf("permissão %v", fi.Mode())
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("o segredo do login não pode ser apagado")
	}
	if st.c.TenantID != guid || st.c.PublicURL != "https://pmo.example.com" || st.c.Sender != "pmo@example.com" {
		t.Errorf("dados: %+v", st.c)
	}
	in.Secret = ""
	save(t, m, in)
	if s, err := m.Status(context.Background()); err != nil || !s.Ready() || s.Active() {
		t.Errorf("segredo mantido: %+v %v", s, err)
	}
	st.fail = errors.New("banco")
	if _, err := m.Save(context.Background(), settings.Actor{}, input()); err == nil {
		t.Fatal("deveria falhar")
	}
	if now, _ := filepath.Glob(filepath.Join(m.dir, secretPrefix+"*")); len(now) != 1 || now[0] != files[0] {
		t.Errorf("falha do banco não troca o segredo: %v", now)
	}
	if err := os.Chmod(files[0], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Status(context.Background()); err == nil {
		t.Error("segredo aberto a outros usuários deveria ser recusado")
	}
}

func TestSaveValidates(t *testing.T) {
	m, st, _, _, _ := setup(t)
	errs, err := m.Save(context.Background(), settings.Actor{}, Input{PublicURL: "http://pmo.example.com", TenantID: "common", ClientID: "x", Sender: "pmo", Secret: "com espaço"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"public_url", "tenant_id", "client_id", "sender", "client_secret", "expires_on"} {
		if errs[f] == "" {
			t.Errorf("sem erro em %s", f)
		}
	}
	in := input()
	in.Secret = guid
	if errs, _ := m.Save(context.Background(), settings.Actor{}, in); errs["client_secret"] != "ssocfg.err.secret_id" {
		t.Errorf("ID no lugar do valor: %v", errs)
	}
	if st.c.Version != 0 {
		t.Error("nada deveria ser salvo")
	}
}

func TestTestMessage(t *testing.T) {
	m, st, _, f, _ := setup(t)
	ctx := context.Background()
	if err := m.Test(ctx, settings.Actor{}, Message{}); !errors.Is(err, ErrNotReady) {
		t.Fatalf("sem dados: %v", err)
	}
	save(t, m, input())
	f.sendStatus = 403
	if err := m.Test(ctx, settings.Actor{}, Message{To: "a@example.com"}); err == nil || st.c.TestedAt != nil {
		t.Fatal("teste recusado não pode valer")
	}
	f.sendStatus = 0
	if err := m.Test(ctx, settings.Actor{}, Message{To: "a@example.com"}); err != nil || st.c.TestedAt == nil {
		t.Fatalf("teste aceito: %v", err)
	}
}

func alert(id int64, to string, attempts int, age time.Duration) notify.Outgoing {
	return notify.Outgoing{Message: notify.Message{ID: id, Kind: notify.KindDaily, At: time.Now().Add(-age)}, Email: to, Attempts: attempts}
}

func TestDeliver(t *testing.T) {
	ctx := context.Background()
	m, st, q, f, log := setup(t)
	save(t, m, input())
	run := func(items ...notify.Outgoing) []finished {
		t.Helper()
		q.items, q.done = items, nil
		if err := m.Deliver(ctx); err != nil {
			t.Fatal(err)
		}
		return q.done
	}
	if run(alert(1, "a@example.com", 1, 0)) != nil || len(q.items) != 1 {
		t.Fatal("desligado não envia nem reserva")
	}
	st.c.Enabled = true
	if got := run(alert(1, "a@example.com", 1, 0), alert(2, "", 1, 0), alert(3, "c@example.com", 1, 0)); len(got) != 3 ||
		got[0].status != notify.Sent || got[1] != (finished{2, notify.Skipped, "inactive", 0}) || got[2].status != notify.Sent || len(f.sent) != 2 {
		t.Errorf("envio: %+v", got)
	}
	f.sendStatus = 400
	if got := run(alert(4, "ruim@example.com", 1, 0), alert(5, "ruim@example.com", 1, 0)); len(got) != 2 || got[0] != (finished{4, notify.Failed, ReasonRejected, 0}) {
		t.Errorf("destinatário recusado não para a fila nem repete: %+v", got)
	}
	f.sendStatus = 503
	if got := run(alert(6, "a@example.com", 3, time.Hour), alert(7, "a@example.com", 1, 0)); len(got) != 1 || got[0] != (finished{6, notify.Retry, ReasonUnavailable, 15 * time.Minute}) {
		t.Errorf("falha geral para a rodada: %+v", got)
	}
	if got := run(alert(8, "a@example.com", 1, 48*time.Hour)); got[0].status != notify.Retry {
		t.Errorf("alerta antigo ainda não tentado ganha outra chance: %+v", got)
	}
	if got := run(alert(9, "a@example.com", 9, 25*time.Hour)); got[0].status != notify.Failed {
		t.Errorf("desiste depois de 24 horas: %+v", got)
	}
	f.sendStatus, f.retry = 429, "1800"
	if got := run(alert(10, "a@example.com", 1, 0)); got[0].wait != 30*time.Minute {
		t.Errorf("respeita o Retry-After: %+v", got)
	}
	f.sendStatus = 0
	many := make([]notify.Outgoing, batch+5)
	for i := range many {
		many[i] = alert(int64(100+i), "a@example.com", 1, 0)
	}
	if got := run(many...); len(got) != batch {
		t.Errorf("limite por rodada: %d", len(got))
	}
	if s := log.String(); strings.Contains(s, "example.com") || strings.Contains(s, secret) || !strings.Contains(s, "reason=unavailable") {
		t.Errorf("log: %s", s)
	}
}

// Com o servidor parando, o resultado ainda é gravado: senão, o e-mail sairia de novo.
func TestDeliverRecordsWhileStopping(t *testing.T) {
	m, st, q, _, _ := setup(t)
	save(t, m, input())
	st.c.Enabled = true
	q.items = []notify.Outgoing{alert(1, "a@example.com", 1, 0)}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := m.Deliver(ctx); err != nil || len(q.done) != 1 || q.done[0].status != notify.Retry {
		t.Fatalf("%v %+v", err, q.done)
	}
}
