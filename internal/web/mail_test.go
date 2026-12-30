package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/mail"
	"pmo-si/internal/notify"
	"pmo-si/internal/settings"
)

type fakeMail struct {
	st       mail.Status
	saved    mail.Input
	saveErrs map[string]string
	testErr  error
	sent     []mail.Message
}

func (f *fakeMail) Status(context.Context) (mail.Status, error) { return f.st, nil }
func (f *fakeMail) Save(_ context.Context, _ settings.Actor, in mail.Input) (map[string]string, error) {
	f.saved = in
	return f.saveErrs, nil
}
func (f *fakeMail) Test(_ context.Context, _ settings.Actor, m mail.Message) error {
	f.sent = append(f.sent, m)
	if f.testErr == nil {
		now := time.Now()
		f.st.TestedAt = &now
	}
	return f.testErr
}
func (f *fakeMail) SetEnabled(_ context.Context, _ settings.Actor, on bool) error {
	if on && f.st.TestedAt == nil {
		return settings.ErrInvalid
	}
	f.st.Enabled = on
	return nil
}

func readyMail() mail.Status {
	exp := time.Date(2027, 12, 1, 0, 0, 0, 0, time.UTC)
	return mail.Status{HasSecret: true, Mail: settings.Mail{PublicURL: "https://pmo.example.com", TenantID: carlaOID, ClientID: fabioOID,
		Sender: "pmo@example.com", SecretSetAt: &exp, ExpiresOn: &exp}}
}

func sampleMailConfig() mailConfigData {
	st := readyMail()
	st.Expiring, st.Enabled, st.TestedAt = true, true, st.ExpiresOn
	return mailConfigData{Notice: &notice{"error", "ssocfg.err.form"}, Status: st, Errors: map[string]string{"sender": "mailcfg.err.sender"}, TestTo: "a@example.com"}
}

func TestMailConfigAccess(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "fabio.lins@example.com") // administra usuários, mas não parâmetros
	posts := []string{mailPath, mailPath + "/testar", mailPath + "/ligar"}
	if code, _ := get(t, c, e.srv.URL+mailPath); code != http.StatusForbidden {
		t.Errorf("GET sem permissão: %d", code)
	}
	for _, p := range posts {
		if resp, _ := post(t, c, e.srv.URL+p, url.Values{"csrf": {tok}, "to": {"a@example.com"}}); resp.StatusCode != http.StatusForbidden {
			t.Errorf("POST %s sem permissão: %d", p, resp.StatusCode)
		}
	}
	e.users.perms[6] = append(e.users.perms[6], "admin.params.manage")
	for _, p := range posts {
		if resp, _ := post(t, c, e.srv.URL+p, url.Values{"csrf": {tok}, "to": {"a@example.com"}}); !strings.HasPrefix(resp.Header.Get("Location"), "/reauth") {
			t.Errorf("%s deveria pedir a senha de novo: %d", p, resp.StatusCode)
		}
	}
	reauth(t, e, c, tok)
	if resp, _ := post(t, c, e.srv.URL+mailPath, url.Values{"csrf": {"x"}}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("sem CSRF: %d", resp.StatusCode)
	}
	if len(e.mail.sent) != 0 || e.mail.saved != (mail.Input{}) {
		t.Error("nada deveria ter sido gravado nem enviado")
	}
	e.mail.st = readyMail()
	if _, page := get(t, c, e.srv.URL+mailPath); !strings.Contains(page, "fabio.lins@example.com") || strings.Count(page, "<li>") < 3 {
		t.Error("o teste sugere o e-mail de quem configura")
	}
}

func TestMailConfigFlow(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := rootReady(t, e, c)
	send := func(path string, v url.Values) string {
		t.Helper()
		v.Set("csrf", tok)
		resp, _ := post(t, c, e.srv.URL+path, v)
		return strings.TrimPrefix(resp.Header.Get("Location"), mailPath+"?m=")
	}
	form := url.Values{"public_url": {"https://novo.example.com"}, "client_secret": {"segredo-colado"}, "sender": {"x"}}
	e.mail.saveErrs = map[string]string{"sender": "mailcfg.err.sender"}
	form.Set("csrf", tok)
	resp, page := post(t, c, e.srv.URL+mailPath, form)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(page, "https://novo.example.com") || !strings.Contains(page, "field-error") || strings.Contains(page, "segredo-colado") {
		t.Fatalf("erro de campo mal mostrado: %d", resp.StatusCode)
	}
	e.mail.saveErrs = nil
	if m := send(mailPath, form); m != "saved" || e.mail.saved.Secret != "segredo-colado" {
		t.Fatalf("gravação: %q", m)
	}
	e.mail.st = readyMail()
	on := url.Values{"enabled": {"1"}}
	if m := send(mailPath+"/ligar", on); m != "untested" {
		t.Fatalf("ligou sem teste: %q", m)
	}
	if m := send(mailPath+"/testar", url.Values{"to": {"inválido"}}); m != "to" || len(e.mail.sent) != 0 {
		t.Fatalf("destinatário inválido: %q", m)
	}
	e.mail.testErr = &mail.Error{Reason: mail.ReasonPermission}
	if m := send(mailPath+"/testar", url.Values{"to": {"ana@example.com"}}); m != "permission" || e.audit.reason(settings.EvMailTest) != "permission" {
		t.Fatalf("teste recusado: %q", m)
	}
	if _, page := get(t, c, e.srv.URL+mailPath+"?m=permission"); !strings.Contains(page, "Mail.Send e o consentimento") {
		t.Error("a tela deveria dizer o que conferir")
	}
	e.mail.testErr = nil
	if m := send(mailPath+"/testar", url.Values{"to": {"ana@example.com"}}); m != "tested" {
		t.Fatalf("teste: %q", m)
	}
	if got := e.mail.sent[len(e.mail.sent)-1]; got.To != "ana@example.com" || got.Subject != "PMO SI: E-mail de teste" || !strings.Contains(got.HTML, "está configurado") {
		t.Errorf("mensagem de teste: %+v", got)
	}
	_, outbox := get(t, c, e.srv.URL+"/admin/alertas")
	wantAll(t, outbox, "Modo de simulação")
	if m := send(mailPath+"/ligar", on); m != "on" || !e.mail.st.Enabled {
		t.Fatalf("ligar: %q", m)
	}
	_, outbox = get(t, c, e.srv.URL+"/admin/alertas")
	wantAll(t, outbox, "Os alertas são enviados por e-mail", "Falha no envio. A Microsoft recusou a mensagem.")
	if strings.Contains(outbox, "Modo de simulação") {
		t.Error("com o envio ligado, a tela não pode dizer que é simulação")
	}
	for _, ev := range e.audit.events {
		for _, v := range ev.Detail {
			if strings.Contains(v, "segredo-colado") || strings.Contains(v, "ana@example.com") {
				t.Fatalf("segredo ou e-mail no log: %+v", ev)
			}
		}
	}
	if !e.audit.has(audit.BreakGlassUse) {
		t.Error("uso da root sem registro")
	}
}

func TestAdminWarnsAboutMailSecret(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "fabio.lins@example.com")
	e.mail.st = readyMail()
	e.mail.st.Expiring = true
	const warning = "Client secret do envio de e-mail"
	if _, page := get(t, c, e.srv.URL+"/admin"); strings.Contains(page, warning) {
		t.Error("só quem administra parâmetros vê o aviso")
	}
	e.users.perms[6] = append(e.users.perms[6], "admin.params.manage")
	if _, page := get(t, c, e.srv.URL+"/admin"); !strings.Contains(page, warning) {
		t.Error("falta o aviso do segredo a vencer")
	}
}

func TestMailText(t *testing.T) {
	render, err := NewMailRenderer()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range sampleMessages() {
		subject, html, err := render(m, "https://pmo.example.com")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(html, "notify.") || strings.Contains(html, "mail.") && !strings.Contains(html, "pmo.example.com") || strings.Contains(subject, "notify.") {
			t.Errorf("texto sem tradução: %s %s", subject, html)
		}
		if strings.Contains(html, "<i>") || !strings.Contains(html, "Proj &lt;i&gt;") {
			t.Error("título sem escape")
		}
		if strings.Contains(subject, "Proj <i>") {
			t.Error("o assunto não leva o título do projeto")
		}
	}
	m := notify.Message{Kind: notify.KindDaily, Lang: LangEN, Items: []notify.Item{
		{Event: "overdue", ProjectID: 5, ActivityID: 21, Project: "P", Activity: "A"}, {Event: "comment", ProjectID: 6}}}
	subject, html, _ := render(m, "https://pmo.example.com")
	if subject != "PMO SI: Daily summary" {
		t.Errorf("assunto: %q", subject)
	}
	wantAll(t, html, `<html lang="en-US">`, `<a href="https://pmo.example.com/projetos/5#etapas">A</a> (P)`, "New comment: restricted project", `<a href="https://pmo.example.com/alertas">`)
	if strings.Contains(html, "/projetos/6") {
		t.Error("projeto que a pessoa não pode abrir não vira link")
	}
}
