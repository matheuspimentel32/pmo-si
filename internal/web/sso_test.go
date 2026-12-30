package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/oidc"
	"pmo-si/internal/settings"
	"pmo-si/internal/sso"
)

const (
	carlaOID = "33333333-3333-3333-3333-333333333333"
	fabioOID = "66666666-6666-6666-6666-666666666666"
)

// fakeSSO devolve o que o teste mandar. A validação do token é testada em internal/oidc.
type fakeSSO struct {
	oid      string
	urlErr   error
	finErr   error
	finished int
	st       sso.Status
	saved    sso.Input
	saveErrs map[string]string
	attempt  oidc.Attempt
	stErr    error
}

func (f *fakeSSO) Status(context.Context) (sso.Status, error) { return f.st, nil }
func (f *fakeSSO) Save(_ context.Context, _ settings.Actor, in sso.Input) (map[string]string, error) {
	f.saved = in
	return f.saveErrs, nil
}
func (f *fakeSSO) MarkTested(_ context.Context, _ settings.Actor, v int64) error {
	if v != f.st.Version {
		return settings.ErrInvalid
	}
	now := time.Now()
	f.st.TestedAt = &now
	return nil
}
func (f *fakeSSO) SetEnabled(_ context.Context, _ settings.Actor, on bool) error {
	if on && f.st.TestedAt == nil {
		return settings.ErrInvalid
	}
	f.st.Enabled = on
	return nil
}

func (f *fakeSSO) AuthURL(_ context.Context, a oidc.Attempt) (string, error) {
	f.attempt = a
	return "https://login.example.com/authorize?state=" + a.State, f.urlErr
}
func (f *fakeSSO) Finish(_ context.Context, _ string, _ oidc.Attempt) (string, error) {
	f.finished++
	return f.oid, f.finErr
}

func newSSOEnv(t *testing.T) (*env, *fakeSSO) {
	t.Helper()
	e := newEnv(t)
	e.users.users[3].Subject, e.users.users[6].Subject = carlaOID, fabioOID
	exp := time.Now().Add(365 * 24 * time.Hour)
	f := &fakeSSO{oid: carlaOID, st: sso.Status{HasSecret: true, RedirectURL: "https://pmo.example.com/sso/microsoft/callback",
		SSO: settings.SSO{PublicURL: "https://pmo.example.com", TenantID: carlaOID, ClientID: fabioOID, ExpiresOn: &exp, Enabled: true, Version: 7}}}
	d := e.srv.Config.Handler.(*Server).d
	d.SSO, d.Auth.LocalOnly = f, true
	d.Auth.LocalLogin = func(context.Context) (bool, error) { return !f.st.Enabled, f.stErr }
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.Config.Handler = s
	return e, f
}

func location(t *testing.T, c *http.Client, u string) string {
	t.Helper()
	resp, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.Header.Get("Location")
}

// start inicia o fluxo e devolve o endereço do finish com o state certo.
func start(t *testing.T, e *env, c *http.Client, path string) string {
	t.Helper()
	loc := location(t, c, e.srv.URL+path)
	_, state, ok := strings.Cut(loc, "state=")
	if !ok {
		t.Fatalf("não foi para a Microsoft: %q", loc)
	}
	return e.srv.URL + ssoFinish + "?code=abc&state=" + state
}

func ssoLogin(t *testing.T, e *env, c *http.Client) string {
	t.Helper()
	if loc := location(t, c, start(t, e, c, "/sso/microsoft")); loc != "/" {
		t.Fatalf("login pela Microsoft falhou: %q", loc)
	}
	_, home := get(t, c, e.srv.URL+"/")
	return csrfFrom(t, home)
}

func (m *memAudit) reason(ty string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.events) - 1; i >= 0; i-- {
		if e := m.events[i]; e.Type == ty && e.Result == audit.Failure {
			return e.Detail["reason"]
		}
	}
	return ""
}

func TestSSOLogin(t *testing.T) {
	e, f := newSSOEnv(t)
	c := e.client(t)
	resp, err := c.Get(e.srv.URL + "/sso/microsoft")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	ck := resp.Cookies()[0]
	if ck.Name != ssoCookie || !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteStrictMode || ck.MaxAge != 600 {
		t.Fatalf("cookie da tentativa fraco: %+v", ck)
	}
	fin := start(t, e, c, "/sso/microsoft")
	if loc := location(t, c, fin); loc != "/" || !e.audit.has(audit.LoginSuccess) {
		t.Fatalf("login falhou: %q", loc)
	}
	if code, _ := get(t, c, e.srv.URL+"/meu-acesso"); code != http.StatusOK {
		t.Fatalf("sessão não vale: %d", code)
	}
	if loc := location(t, c, fin); loc != "/login?m=sso_failed" || f.finished != 1 {
		t.Fatal("a mesma tentativa valeu duas vezes")
	}
}

func TestSSOCallbackOnlyForwards(t *testing.T) {
	e, f := newSSOEnv(t)
	resp, err := e.client(t).Get(e.srv.URL + "/sso/microsoft/callback?state=s%22%3E&code=a%0D%0Ab&session_state=x&error_description=y")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	want := "0; url=/sso/microsoft/finish?code=a%0D%0Ab&state=s%22%3E"
	if got := resp.Header.Get("Refresh"); got != want || f.finished != 0 {
		t.Fatalf("callback: %q", got)
	}
}

func TestSSORefusals(t *testing.T) {
	cases := []struct {
		name, event, reason, notice string
		prep                        func(*env, *fakeSSO)
	}{
		{"não cadastrado", audit.LoginFailure, "not_registered", "sso_failed", func(_ *env, f *fakeSSO) { f.oid = "99999999-9999-9999-9999-999999999999" }},
		{"inativo", audit.LoginFailure, "inactive", "sso_failed", func(e *env, _ *fakeSSO) { e.users.users[3].Active = false }},
		{"root", audit.LoginFailure, "break_glass", "sso_failed", func(_ *env, f *fakeSSO) { f.oid = "root" }},
		{"sem MFA", audit.SSOAttempt, oidc.ReasonMFA, "sso_failed", func(_ *env, f *fakeSSO) { f.finErr = &oidc.Error{Reason: oidc.ReasonMFA} }},
		{"Microsoft fora do ar", audit.SSOAttempt, oidc.ReasonUnavailable, "sso_down", func(_ *env, f *fakeSSO) { f.finErr = &oidc.Error{Reason: oidc.ReasonUnavailable} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, f := newSSOEnv(t)
			tc.prep(e, f)
			c := e.client(t)
			loc := location(t, c, start(t, e, c, "/sso/microsoft"))
			if loc != "/login?m="+tc.notice || e.audit.reason(tc.event) != tc.reason || e.sessions.count() != 0 {
				t.Fatalf("destino %q, motivo %q, sessões %d", loc, e.audit.reason(tc.event), e.sessions.count())
			}
		})
	}
}

func TestSSOAttemptChecks(t *testing.T) {
	e, f := newSSOEnv(t)
	c := e.client(t)
	if loc := location(t, c, e.srv.URL+ssoFinish+"?code=a&state=b"); loc != "/login?m=sso_failed" {
		t.Fatalf("sem tentativa: %q", loc)
	}
	fin := start(t, e, c, "/sso/microsoft")
	if location(t, c, fin+"x"); e.audit.reason(audit.SSOAttempt) != "state_mismatch" {
		t.Fatal("state trocado aceito")
	}
	*e.now = e.now.Add(oidc.AttemptTTL)
	if location(t, c, fin); e.audit.reason(audit.SSOAttempt) != "attempt_missing_or_expired" {
		t.Fatal("tentativa vencida aceita")
	}
	if f.finished != 0 {
		t.Fatal("o código não deveria ter sido trocado")
	}
	fin = start(t, e, c, "/sso/microsoft")
	refused := strings.Replace(fin, "code=abc", "error=access_denied", 1)
	if location(t, c, refused); e.audit.reason(audit.SSOAttempt) != "provider_refused" || f.finished != 0 {
		t.Fatal("recusa da Microsoft mal tratada")
	}
	f.urlErr = &oidc.Error{Reason: oidc.ReasonUnavailable}
	if loc := location(t, c, e.srv.URL+"/sso/microsoft"); loc != "/login?m=sso_down" {
		t.Fatalf("provedor fora do ar: %q", loc)
	}
}

func TestSSOPasswordOnlyForRoot(t *testing.T) {
	e, _ := newSSOEnv(t)
	c := e.client(t)
	_, body := get(t, c, e.srv.URL+"/login")
	wantLoginLayout(t, body)
	form := url.Values{"csrf": {csrfFrom(t, body)}, "email": {"carla.nunes@example.com"}, "password": {testPW}}
	resp, page := post(t, c, e.srv.URL+"/login", form)
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(page, "Usuário ou senha inválidos.") {
		t.Fatalf("senha de não root aceita: %d", resp.StatusCode)
	}
	tok := e.login(t, c, auth.BreakGlassEmail)
	_, page = get(t, c, e.srv.URL+"/reauth?next=/admin")
	if !strings.Contains(page, `name="password"`) {
		t.Fatal("root deveria confirmar com a senha local")
	}
	resp, _ = post(t, c, e.srv.URL+"/reauth", url.Values{"csrf": {tok}, "password": {testPW}, "next": {"/admin"}})
	if resp.Header.Get("Location") != "/admin" {
		t.Fatal("reautenticação do root falhou")
	}
}

func TestSSOReauth(t *testing.T) {
	e, f := newSSOEnv(t)
	f.oid = fabioOID
	c := e.client(t)
	tok := ssoLogin(t, e, c)
	_, page := get(t, c, e.srv.URL+"/reauth?next=/admin/usuarios")
	if strings.Contains(page, `name="password"`) || !strings.Contains(page, "/sso/microsoft/reauth?next=") {
		t.Fatal("a ação crítica deveria pedir a Microsoft")
	}
	resp, _ := post(t, c, e.srv.URL+"/reauth", url.Values{"csrf": {tok}, "password": {testPW}, "next": {"/admin"}})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatal("senha local confirmou ação crítica (S5)")
	}
	f.oid = carlaOID
	loc := location(t, c, start(t, e, c, ssoReauth+"?next=/admin/usuarios"))
	if !strings.HasSuffix(loc, "m=sso_failed") || e.audit.reason(audit.ReauthEvent) != "other_person" {
		t.Fatalf("outra pessoa confirmou a ação: %q", loc)
	}
	f.oid = fabioOID
	f.finErr = &oidc.Error{Reason: oidc.ReasonStale}
	if loc = location(t, c, start(t, e, c, ssoReauth+"?next=/admin/usuarios")); !strings.HasSuffix(loc, "m=sso_failed") {
		t.Fatalf("login antigo confirmou a ação: %q", loc)
	}
	f.finErr = nil
	if loc = location(t, c, e.srv.URL+"/admin/usuarios"); !strings.HasPrefix(loc, "/reauth") {
		t.Fatal("falhas não deveriam liberar a ação")
	}
	if loc = location(t, c, start(t, e, c, ssoReauth+"?next=//evil.example")); loc != "/" {
		t.Fatalf("redirecionamento aberto: %q", loc)
	}
	if code, _ := get(t, c, e.srv.URL+"/admin/usuarios"); code != http.StatusOK {
		t.Fatalf("ação crítica não liberada: %d", code)
	}
}

func TestSSOReauthLeavesTV(t *testing.T) {
	e, _ := newSSOEnv(t)
	c := e.client(t)
	ssoLogin(t, e, c)
	for k, s := range e.sessions.m {
		s.TVOnly, s.ExpiresAt = true, e.now.Add(24*time.Hour)
		e.sessions.m[k] = s
	}
	if loc := location(t, c, start(t, e, c, ssoReauth+"?next=/painel")); loc != "/painel" {
		t.Fatalf("saída do modo TV: %q", loc)
	}
	if code, _ := get(t, c, e.srv.URL+"/meu-acesso"); code != http.StatusOK {
		t.Fatal("a sessão continuou travada")
	}
}

func TestSSOUserNeedsObjectID(t *testing.T) {
	e, f := newSSOEnv(t)
	f.oid = fabioOID
	c := e.client(t)
	tok := ssoLogin(t, e, c)
	location(t, c, start(t, e, c, ssoReauth+"?next=/admin"))
	form := url.Values{"csrf": {tok}, "subject": {"ana"}, "display_name": {"Ana"}, "email": {"ana@example.com"}}
	resp, page := post(t, c, e.srv.URL+"/admin/usuarios/novo", form)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(page, "Informe o Object ID") {
		t.Fatalf("identificador fora do formato aceito: %d", resp.StatusCode)
	}
	form.Set("subject", "ABCDEF00-0000-0000-0000-000000000001")
	if resp, _ = post(t, c, e.srv.URL+"/admin/usuarios/novo", form); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("Object ID válido recusado: %d", resp.StatusCode)
	}
}

// rootReady entra como root e confirma a senha, para abrir a tela de configuração.
func rootReady(t *testing.T, e *env, c *http.Client) string {
	t.Helper()
	tok := e.login(t, c, auth.BreakGlassEmail)
	post(t, c, e.srv.URL+"/reauth", url.Values{"csrf": {tok}, "password": {testPW}, "next": {"/admin"}})
	return tok
}

func TestSSOFirstAccess(t *testing.T) {
	e, f := newSSOEnv(t)
	f.st = sso.Status{}
	c := e.client(t)
	_, page := get(t, c, e.srv.URL+"/login")
	wantLoginLayout(t, page)
	if strings.Contains(page, "conta de emergência") {
		t.Fatal("sem SSO ligado, a senha vale para todos")
	}
	f.urlErr = &oidc.Error{Reason: sso.ReasonOff}
	if loc := location(t, c, e.srv.URL+"/sso/microsoft"); loc != "/login?m=sso_off" {
		t.Fatalf("Microsoft desligada: %q", loc)
	}
	_, page = get(t, c, e.srv.URL+"/login?m=sso_off")
	wantAll(t, page, "O login da Microsoft está desligado. Use usuário e senha.")
	f.urlErr = nil
	if n := loginNotices["sso_off"]; n.Key != "sso.off" {
		t.Fatal("a confirmação de identidade usa o aviso original")
	}
	f.st.Enabled = true // ligado, mas sem o client secret (banco restaurado): só a conta de emergência
	if _, page = get(t, c, e.srv.URL+"/login"); !strings.Contains(page, "Entre com a conta de emergência para corrigi-lo") {
		t.Fatal("SSO incompleto deveria pedir a conta de emergência")
	}
	if _, off := get(t, c, e.srv.URL+"/login?m=sso_off"); strings.Contains(off, "Use usuário e senha") {
		t.Fatal("com o SSO incompleto, a senha não vale para todos")
	}
	wantLoginLayout(t, page)
	f.st.Enabled = false
	rootReady(t, e, c)
	if code, page := get(t, c, e.srv.URL+ssoConfigPath); code != http.StatusOK || strings.Contains(page, "/testar") {
		t.Fatalf("tela vazia: %d, ou botão de teste sem dados", code)
	}
	if _, page = get(t, c, e.srv.URL+"/admin"); !strings.Contains(page, ssoConfigPath) {
		t.Fatal("atalho ausente na Administração")
	}
}

func TestSSOConfigAccess(t *testing.T) {
	e, f := newSSOEnv(t)
	carla := e.client(t)
	ssoLogin(t, e, carla)
	if code, _ := get(t, carla, e.srv.URL+ssoConfigPath); code != http.StatusForbidden {
		t.Fatalf("quem não administra abriu a tela: %d", code)
	}
	f.oid = fabioOID
	fabio := e.client(t)
	tok := ssoLogin(t, e, fabio)
	if loc := location(t, fabio, e.srv.URL+ssoConfigPath); loc != "/reauth?next="+ssoConfigPath {
		t.Fatalf("a tela deveria pedir confirmação: %q", loc)
	}
	resp, _ := post(t, fabio, e.srv.URL+ssoConfigPath+"/ligar", url.Values{"csrf": {tok}, "enabled": {"0"}})
	if resp.Header.Get("Location") != "/reauth?next="+ssoConfigPath || !f.st.Enabled {
		t.Fatal("desligou sem confirmar a identidade")
	}
	location(t, fabio, start(t, e, fabio, ssoReauth+"?next="+ssoConfigPath))
	if code, _ := get(t, fabio, e.srv.URL+ssoConfigPath); code != http.StatusOK {
		t.Fatalf("administrador não abriu a tela (D8): %d", code)
	}
}

func TestSSOConfigSaveNeverShowsSecret(t *testing.T) {
	e, f := newSSOEnv(t)
	c := e.client(t)
	tok := rootReady(t, e, c)
	f.saveErrs = map[string]string{"tenant_id": "ssocfg.err.guid"}
	form := url.Values{"csrf": {tok}, "public_url": {"https://novo.example.com"}, "tenant_id": {"common"}, "client_id": {fabioOID},
		"client_secret": {"segredo-colado"}, "expires_on": {"2027-12-01"}}
	resp, page := post(t, c, e.srv.URL+ssoConfigPath, form)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(page, "https://novo.example.com") || !strings.Contains(page, "field-error") {
		t.Fatalf("erro de campo mal mostrado: %d", resp.StatusCode)
	}
	if strings.Contains(page, "segredo-colado") || f.saved.Secret != "segredo-colado" {
		t.Fatal("o segredo voltou para a tela ou não chegou")
	}
	f.saveErrs = nil
	if resp, _ = post(t, c, e.srv.URL+ssoConfigPath, form); resp.Header.Get("Location") != ssoConfigPath+"?m=saved" {
		t.Fatal("gravação válida falhou")
	}
	for _, ev := range e.audit.events {
		for _, v := range ev.Detail {
			if strings.Contains(v, "segredo-colado") {
				t.Fatal("o segredo foi para o log")
			}
		}
	}
}

func TestSSOConfigTestAndSwitch(t *testing.T) {
	e, f := newSSOEnv(t)
	f.st.Enabled = false
	c := e.client(t)
	tok := rootReady(t, e, c)
	on := url.Values{"csrf": {tok}, "enabled": {"1"}}
	if resp, _ := post(t, c, e.srv.URL+ssoConfigPath+"/ligar", on); resp.Header.Get("Location") != ssoConfigPath+"?m=untested" {
		t.Fatal("ligou sem teste")
	}
	f.finErr = &oidc.Error{Reason: oidc.ReasonMFA}
	if loc := location(t, c, start(t, e, c, ssoConfigPath+"/testar")); loc != ssoConfigPath+"?m=t_mfa" || e.audit.reason(settings.EvSSOTest) != oidc.ReasonMFA {
		t.Fatalf("teste sem MFA: %q", loc)
	}
	f.finErr, f.oid = nil, "99999999-9999-9999-9999-999999999999"
	if loc := location(t, c, start(t, e, c, ssoConfigPath+"/testar")); loc != ssoConfigPath+"?m=t_person" {
		t.Fatalf("teste com pessoa não cadastrada: %q", loc)
	}
	f.oid = carlaOID
	fin := start(t, e, c, ssoConfigPath+"/testar")
	if !f.attempt.Test || f.attempt.Version != 7 {
		t.Fatal("tentativa de teste sem versão")
	}
	f.st.Version = 8
	if loc := location(t, c, fin); loc != ssoConfigPath+"?m=t_changed" || f.st.TestedAt != nil {
		t.Fatalf("teste de dados antigos valeu: %q", loc)
	}
	sessions := e.sessions.count()
	if loc := location(t, c, start(t, e, c, ssoConfigPath+"/testar")); loc != ssoConfigPath+"?m=tested" {
		t.Fatalf("teste válido falhou: %q", loc)
	}
	if _, page := get(t, c, e.srv.URL+ssoConfigPath); e.sessions.count() != sessions || !strings.Contains(page, "conta de emergência") {
		t.Fatal("o teste não deveria trocar a sessão")
	}
	if resp, _ := post(t, c, e.srv.URL+ssoConfigPath+"/ligar", on); resp.Header.Get("Location") != ssoConfigPath+"?m=on" || !f.st.Enabled {
		t.Fatal("não ligou depois do teste")
	}
}

// Quem perdeu a permissão ou não a tem não conclui um teste.
func TestSSOTestNeedsPermission(t *testing.T) {
	e, f := newSSOEnv(t)
	f.oid = fabioOID
	c := e.client(t)
	ssoLogin(t, e, c)
	location(t, c, start(t, e, c, ssoReauth+"?next=/admin"))
	fin := start(t, e, c, ssoConfigPath+"/testar")
	e.users.perms[6] = []string{"project.view"}
	if code, _ := get(t, c, fin); code != http.StatusForbidden || f.st.TestedAt != nil {
		t.Fatalf("teste concluído sem permissão: %d", code)
	}
}

func sampleSSOConfig() ssoConfigData {
	exp := time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)
	return ssoConfigData{Notice: &notice{"error", "ssocfg.err.form"}, Errors: map[string]string{"tenant_id": "ssocfg.err.guid"},
		Status: sso.Status{HasSecret: true, Expiring: true, RedirectURL: "https://pmo.example.com/sso/microsoft/callback",
			SSO: settings.SSO{PublicURL: "https://pmo.example.com", TenantID: carlaOID, ClientID: fabioOID, SecretSetAt: &exp, ExpiresOn: &exp, TestedAt: &exp, Enabled: true}}}
}

// Segredo perdido com o login ligado (backup restaurado): os usuários locais continuam bloqueados, e a
// tela precisa dizer isso e permitir desligar.
func TestSSOConfigSecretLostStillShowsOn(t *testing.T) {
	d, _ := LoadDicts()
	r, err := NewRenderer(d)
	if err != nil {
		t.Fatal(err)
	}
	c := sampleSSOConfig()
	c.Status.HasSecret, c.Status.LocalUsers = false, 3
	for _, lang := range []string{LangPT, LangEN} {
		w := httptest.NewRecorder()
		r.Render(w, 200, "admin_sso", Page{Lang: lang, Data: c})
		body := w.Body.String()
		for _, want := range []string{d[lang]["ssocfg.is_broken"], d[lang]["ssocfg.locals_return"], `name="enabled" value="0"`, "<strong>3</strong>"} {
			if want == "" || !strings.Contains(body, want) {
				t.Errorf("%s: faltou %q", lang, want)
			}
		}
		if strings.Contains(body, ">"+d[lang]["ssocfg.is_off"]+"<") || strings.Contains(body, "login-microsoft/testar") {
			t.Errorf("%s: a tela não pode dizer que está desligado nem oferecer o teste", lang)
		}
	}
}
