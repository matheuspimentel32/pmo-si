package itest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"pmo-si/internal/auth"
	"pmo-si/internal/identity"
	"pmo-si/internal/mail"
	"pmo-si/internal/notify"
	"pmo-si/internal/project"
	"pmo-si/internal/settings"
	"pmo-si/internal/web"
)

// mailFlow cobre o plano F15 no banco real, com um servidor falso no lugar da Microsoft.
func mailFlow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	var mu sync.Mutex
	status, got := http.StatusAccepted, map[string][]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/token") {
			_, _ = rw.Write([]byte(`{"access_token":"t"}`))
			return
		}
		var b struct {
			Message struct {
				Subject      string
				Body         struct{ Content string }
				ToRecipients []struct{ EmailAddress struct{ Address string } }
			}
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		defer mu.Unlock()
		if status == http.StatusAccepted {
			to := b.Message.ToRecipients[0].EmailAddress.Address
			got[to] = append(got[to], b.Message.Subject+"\n"+b.Message.Body.Content)
		}
		rw.WriteHeader(status)
	}))
	defer srv.Close()
	set := settings.Store{Pool: p.app}
	alerts := notify.Store{Pool: p.app, Projects: w.st}
	render, err := web.NewMailRenderer()
	w.ok(err)
	dir := t.TempDir()
	w.ok(os.Chmod(dir, 0o700))
	m := mail.New(set, alerts, render, dir, false, nil)
	m.NewClient = func(c mail.Config) *mail.Client { return mail.NewClientAt(c, srv.URL+"/", srv.URL) }
	fab := settings.Actor{ID: w.fab}
	in := mail.Input{PublicURL: "https://pmo.example.com", TenantID: "11111111-1111-1111-1111-111111111111", ClientID: "22222222-2222-2222-2222-222222222222",
		Sender: "pmo@example.com", Secret: "segredo-sintetico", ExpiresOn: time.Now().AddDate(1, 0, 0).Format(time.DateOnly)}
	save := func() {
		t.Helper()
		errs, err := m.Save(ctx, fab, in)
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		w.ok(err)
	}
	insert := func(user int64, key string, items ...notify.Item) (id int64) {
		t.Helper()
		w.ok(p.app.QueryRow(ctx, `INSERT INTO pmo.outbox (channel, user_id, kind, lang, items, dedupe_key)
			VALUES ('email', $1, 'approval', 'en-US', $2, $3) RETURNING id`, user, items, "f15:"+key).Scan(&id))
		return id
	}
	state := func(id int64) (s string) {
		t.Helper()
		w.ok(p.app.QueryRow(ctx, `SELECT status || ':' || attempts || ':' || coalesce(reason, '') FROM pmo.mail_deliveries WHERE outbox_id = $1`, id).Scan(&s))
		return s
	}

	save()
	w.want("ligar sem teste", m.SetEnabled(ctx, fab, true), settings.ErrInvalid)
	mustFail(t, p.app, "ligar sem teste no banco", `UPDATE pmo.mail_settings SET enabled = true`)
	w.ok(m.Test(ctx, fab, mail.Message{To: "teste@example.com", Subject: "Teste"}))
	open, _ := w.project("E-mail: aberto")
	secret, err := w.st.Create(ctx, as(w.carla), project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: "E-mail: segredo", Objective: "Objetivo",
		OwnerID: w.carla, ApproverID: w.ana, Due: w.due, Restricted: true})
	w.ok(err)
	old := insert(w.diego, "antigo", notify.Item{Event: "approval", ProjectID: open})
	w.ok(m.SetEnabled(ctx, fab, true))
	w.want("já ligado", m.SetEnabled(ctx, fab, true), settings.ErrNoChange)

	// Só saem os alertas novos, no idioma da pessoa, sem o título do que ela não pode abrir.
	fresh := insert(w.diego, "novo", notify.Item{Event: "approval", ProjectID: open}, notify.Item{Event: "comment", ProjectID: secret})
	for range 2 {
		w.ok(m.Deliver(ctx))
	}
	mine := got["diego.ramos@example.com"]
	if len(mine) != 1 || !strings.HasPrefix(mine[0], "PMO SI: Approval pending\n") || !strings.Contains(mine[0], "E-mail: aberto") ||
		strings.Contains(mine[0], "segredo") || !strings.Contains(mine[0], "restricted project") {
		t.Fatalf("e-mail do Diego: %q", mine)
	}
	if state(fresh) != "sent:1:" || count(t, p.app, `SELECT count(*) FROM pmo.mail_deliveries WHERE outbox_id = $1`, old) != 0 {
		t.Error("enviado uma vez, e o alerta antigo não sai")
	}
	mustFail(t, p.app, "reenviar enviado", `UPDATE pmo.mail_deliveries SET status = 'retry' WHERE outbox_id = $1`, fresh)
	mustFail(t, p.app, "apagar envio", `DELETE FROM pmo.mail_deliveries`)
	mustFail(t, p.app, "apagar configuração", `DELETE FROM pmo.mail_settings`)

	// Falha temporária: espera antes de repetir e depois envia.
	status = http.StatusServiceUnavailable
	late := insert(w.diego, "falha", notify.Item{Event: "approval", ProjectID: open})
	for range 2 {
		w.ok(m.Deliver(ctx))
	}
	if s := state(late); s != "retry:1:unavailable" {
		t.Errorf("falha temporária: %s", s)
	}
	status = http.StatusAccepted
	due := func(id int64) {
		t.Helper()
		_, err := p.app.Exec(ctx, `UPDATE pmo.mail_deliveries SET next_attempt_at = now() - interval '1 second' WHERE outbox_id = $1`, id)
		w.ok(err)
	}
	due(late)
	w.ok(m.Deliver(ctx))
	if s := state(late); s != "sent:2:" {
		t.Errorf("nova tentativa: %s", s)
	}

	// Várias cópias do servidor: cada alerta fica com uma só.
	ids := map[int64]int{}
	for i := range 12 {
		ids[insert(w.diego, "corrida"+string(rune('a'+i)), notify.Item{Event: "approval", ProjectID: open})] = 0
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 40 {
				o, ok, err := alerts.Claim(ctx)
				if err != nil {
					t.Error(err)
				}
				if ok {
					mu.Lock()
					ids[o.ID]++
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	for id, n := range ids {
		if n != 1 {
			t.Errorf("alerta %d reservado %d vezes", id, n)
		}
		w.ok(alerts.Finish(ctx, id, notify.Sent, "", 0))
	}
	// Envio interrompido volta para a fila depois do prazo.
	stuck := insert(w.diego, "interrompido", notify.Item{Event: "approval", ProjectID: open})
	if o, ok, err := alerts.Claim(ctx); err != nil || !ok || o.ID != stuck {
		t.Fatalf("reserva: %+v %v", o, err)
	}
	if _, ok, _ := alerts.Claim(ctx); ok {
		t.Error("reservado não pode sair de novo antes do prazo")
	}
	due(stuck)
	w.ok(m.Deliver(ctx))
	if s := state(stuck); s != "sent:2:" {
		t.Errorf("interrompido: %s", s)
	}

	// Pessoa desativada não recebe.
	ident, byFab := identity.Store{Pool: p.app}, identity.Actor{ID: w.fab}
	_, err = ident.SetActive(ctx, byFab, w.diego, false)
	w.ok(err)
	gone, before := insert(w.diego, "desativado", notify.Item{Event: "approval", ProjectID: open}), len(got["diego.ramos@example.com"])
	w.ok(m.Deliver(ctx))
	if s := state(gone); s != "skipped:1:inactive" || len(got["diego.ramos@example.com"]) != before {
		t.Errorf("desativado: %s", s)
	}
	_, err = ident.SetActive(ctx, byFab, w.diego, true)
	w.ok(err)

	ms, err := alerts.Messages(ctx, as(w.fab), 0, 200)
	w.ok(err)
	shown := map[int64]string{}
	for _, x := range ms {
		shown[x.ID] = x.Delivery
	}
	if shown[old] != "screen_only" || shown[fresh] != "sent" || shown[gone] != "skipped" {
		t.Errorf("situação na tela: %v", shown)
	}

	// Trocar o remetente desliga até novo teste; o endereço dos links, não.
	in.Secret, in.PublicURL = "", "https://outro.example.com"
	save()
	if st, err := m.Status(ctx); err != nil || !st.Active() {
		t.Errorf("mudar só o endereço não desliga: %+v %v", st, err)
	}
	in.Sender = "outra@example.com"
	save()
	if st, err := m.Status(ctx); err != nil || st.Enabled || st.TestedAt != nil || !st.Ready() {
		t.Errorf("mudar o remetente desliga: %+v %v", st, err)
	}
	if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type LIKE 'params.mail.%' AND severity = 'warning' AND detail::text NOT LIKE '%@%'`); n != 5 {
		t.Errorf("eventos na trilha: %d", n)
	}
}
