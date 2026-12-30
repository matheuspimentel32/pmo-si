package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/identity"
	"pmo-si/internal/mfa"
	"pmo-si/internal/notify"
	"pmo-si/internal/overview"
	"pmo-si/internal/project"
	"pmo-si/internal/qr"
	"pmo-si/internal/rbac"
	"pmo-si/internal/settings"
)

// --- armazenamento em memória -------------------------------------------

type memUsers struct {
	mu    sync.Mutex
	users map[int64]*auth.UserRecord
	perms map[int64][]string
	mfa   map[int64]*memMFA
	sess  *memSessions
}

func (m *memUsers) find(f func(auth.UserRecord) bool) (auth.UserRecord, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, u := range m.users {
		if f(*u) {
			return *u, true, nil
		}
	}
	return auth.UserRecord{}, false, nil
}
func (m *memUsers) ByEmail(_ context.Context, e string) (auth.UserRecord, bool, error) {
	return m.find(func(u auth.UserRecord) bool { return u.Email == e })
}
func (m *memUsers) ByID(_ context.Context, id int64) (auth.UserRecord, bool, error) {
	return m.find(func(u auth.UserRecord) bool { return u.ID == id })
}
func (m *memUsers) BySubject(_ context.Context, s string) (auth.UserRecord, bool, error) {
	return m.find(func(u auth.UserRecord) bool { return u.Subject == s })
}
func (m *memUsers) BreakGlass(context.Context) (auth.UserRecord, bool, error) {
	return m.find(func(u auth.UserRecord) bool { return u.BreakGlass })
}
func (m *memUsers) GroupNames(context.Context, int64) ([]string, error) { return nil, nil }
func (m *memUsers) RecordFailure(context.Context, int64, time.Time) (auth.FailureResult, error) {
	return auth.FailureResult{}, nil
}
func (m *memUsers) ResetFailures(context.Context, int64) error { return nil }

func (m *memUsers) ReplacePassword(_ context.Context, id int64, oldHash, newHash string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.users[id]
	if !(u.BreakGlass || u.Local) || u.PasswordHash != oldHash {
		return false, nil
	}
	u.PasswordHash, u.MustChange, u.ExpiresAt = newHash, false, nil
	m.sess.deleteUser(id)
	return true, nil
}

func (m *memUsers) Permissions(_ context.Context, id int64, bg bool) (rbac.Set, error) {
	if bg {
		return rbac.BreakGlassSet(), nil
	}
	return rbac.FromCodes(m.perms[id]), nil
}
func (m *memUsers) UserGroupRoles(context.Context, int64) ([]rbac.GroupRoles, error) {
	return []rbac.GroupRoles{{Group: "Equipe SI", Roles: []string{"member", "project_owner"}}}, nil
}
func (m *memUsers) AllGroupRoles(context.Context) ([]rbac.GroupRoles, error) {
	return []rbac.GroupRoles{{Group: "Administração", Roles: []string{"admin"}}}, nil
}

type memSessions struct {
	mu sync.Mutex
	m  map[string]auth.Session
}

func (m *memSessions) Create(_ context.Context, s auth.Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.m[string(s.IDHash)] = s
	return nil
}
func (m *memSessions) Get(_ context.Context, h []byte) (auth.Session, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.m[string(h)]
	return s, ok, nil
}
func (m *memSessions) Touch(_ context.Context, h []byte, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.m[string(h)]
	s.LastSeenAt = now
	m.m[string(h)] = s
	return nil
}
func (m *memSessions) MarkReauth(_ context.Context, h []byte, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.m[string(h)]
	s.ReauthAt = &now
	if s.TVOnly {
		s.TVOnly, s.LastSeenAt, s.ExpiresAt = false, now, now.Add(auth.AbsoluteLimit)
	}
	m.m[string(h)] = s
	return nil
}
func (m *memSessions) EnterTV(_ context.Context, h []byte, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.m[string(h)]
	s.TVOnly, s.ReauthAt, s.ExpiresAt = true, nil, now.Add(auth.TVLimit)
	m.m[string(h)] = s
	return nil
}

func (m *memSessions) Delete(_ context.Context, h []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.m, string(h))
	return nil
}
func (m *memSessions) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.m)
}

type memAudit struct {
	mu     sync.Mutex
	fail   string // tipo de evento que não grava
	events []audit.Event
}

func (m *memAudit) Record(_ context.Context, e audit.Event) error {
	if _, err := audit.Validate(e); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if e.Type == m.fail {
		return errors.New("trilha fora do ar")
	}
	m.events = append(m.events, e)
	return nil
}
func (m *memAudit) has(ty string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.events {
		if e.Type == ty {
			return true
		}
	}
	return false
}

// --- montagem -------------------------------------------------------------

const testPW = "senha-sintetica-de-teste-123"

type env struct {
	srv      *httptest.Server
	sessions *memSessions
	audit    *memAudit
	ident    *memIdentity
	proj     *memProjects
	users    *memUsers
	settings *memSettings
	alerts   *memNotify
	mail     *fakeMail
	now      *time.Time
}

var hashOnce sync.Once
var testHash string

func newEnv(t *testing.T) *env {
	t.Helper()
	hashOnce.Do(func() { testHash, _ = auth.HashPassword(testPW) })
	users := &memUsers{
		users: map[int64]*auth.UserRecord{
			3: {ID: 3, Subject: "carla", DisplayName: "Carla Nunes", Email: "carla.nunes@example.com", PasswordHash: testHash, Active: true},
			6: {ID: 6, Subject: "fabio", DisplayName: "Fábio Lins", Email: "fabio.lins@example.com", PasswordHash: testHash, Active: true},
			1: {ID: 1, Subject: "ana", DisplayName: "Ana Prado", Email: "ana.prado@example.com", PasswordHash: testHash, Active: true},
			9: {ID: 9, Subject: "root", DisplayName: "root", Email: auth.BreakGlassEmail, PasswordHash: testHash, Active: true, BreakGlass: true},
		},
		perms: map[int64][]string{
			3: {"project.view", "project.create", "project.manage", "activity.update_own", "team.dashboard.view"},
			6: {"project.view", "team.dashboard.view", "admin.access", "admin.identity.manage"},
			1: {"project.view", "project.create", "project.approve", "team.dashboard.view"},
		},
	}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	au := &memAudit{}
	clock := func() time.Time { return now }
	box, err := mfa.NewBox(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	a := &auth.Authenticator{Users: users, Audit: au, Now: clock, Box: box,
		LocalLogin: func(context.Context) (bool, error) { return true, nil }}
	sess := &memSessions{m: map[string]auth.Session{}}
	users.sess = sess
	ident := newMemIdentity()
	proj := &memProjects{}
	sets := newMemSettings()
	alerts := &memNotify{prefs: map[int64]notify.Prefs{}}
	mails := &fakeMail{}
	s, err := New(Deps{Provider: auth.PasswordProvider{A: a}, Auth: a, Users: users, Sessions: sess,
		Perms: users, Audit: au, Identity: ident, Projects: proj, Settings: sets, Overview: memOverview{}, Notify: alerts, Mail: mails, Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(s) // HTTPS para os cookies Secure/__Host-
	t.Cleanup(srv.Close)
	return &env{srv: srv, sessions: sess, audit: au, ident: ident, proj: proj, users: users, settings: sets, alerts: alerts, mail: mails, now: &now}
}

func (e *env) client(t *testing.T) *http.Client {
	jar, _ := cookiejar.New(nil)
	c := e.srv.Client()
	c.Jar = jar
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

var csrfRe = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

func get(t *testing.T, c *http.Client, u string) (int, string) {
	t.Helper()
	resp, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func post(t *testing.T, c *http.Client, u string, form url.Values) (*http.Response, string) {
	t.Helper()
	resp, err := c.PostForm(u, form)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func csrfFrom(t *testing.T, body string) string {
	t.Helper()
	m := csrfRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatal("formulário sem token CSRF")
	}
	return m[1]
}

func (e *env) login(t *testing.T, c *http.Client, email string) string {
	t.Helper()
	_, body := get(t, c, e.srv.URL+"/login")
	resp, _ := post(t, c, e.srv.URL+"/login", url.Values{"csrf": {csrfFrom(t, body)}, "email": {email}, "password": {testPW}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login falhou: %d", resp.StatusCode)
	}
	_, home := get(t, c, e.srv.URL+"/")
	return csrfFrom(t, home)
}

// --- testes ---------------------------------------------------------------

func TestUnauthenticatedRedirectsToLogin(t *testing.T) {
	e := newEnv(t)
	resp, err := e.client(t).Get(e.srv.URL + "/meu-acesso")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Fatalf("esperava redirecionar ao login, veio %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := newEnv(t)
	resp, err := e.client(t).Get(e.srv.URL + "/login")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	csp := resp.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "default-src 'none'") {
		t.Fatalf("CSP fraca: %q", csp)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("faltou nosniff")
	}
}

func TestLoginRequiresCSRF(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	get(t, c, e.srv.URL+"/login")
	resp, _ := post(t, c, e.srv.URL+"/login", url.Values{"email": {"carla.nunes@example.com"}, "password": {testPW}})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("login sem CSRF deveria dar 403, veio %d", resp.StatusCode)
	}
}

func TestLoginWrongPasswordGeneric(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	_, body := get(t, c, e.srv.URL+"/login")
	resp, page := post(t, c, e.srv.URL+"/login", url.Values{"csrf": {csrfFrom(t, body)}, "email": {"carla.nunes@example.com"}, "password": {"errada"}})
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(page, "Usuário ou senha inválidos.") {
		t.Fatalf("esperava erro genérico, veio %d", resp.StatusCode)
	}
}

func TestLoginCookieFlagsAndRotation(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	_, body := get(t, c, e.srv.URL+"/login")
	resp, _ := post(t, c, e.srv.URL+"/login", url.Values{"csrf": {csrfFrom(t, body)}, "email": {"carla.nunes@example.com"}, "password": {testPW}})
	var cookie *http.Cookie
	for _, ck := range resp.Cookies() {
		if ck.Name == sessionCookie {
			cookie = ck
		}
	}
	if cookie == nil || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" {
		t.Fatalf("cookie de sessão sem as proteções: %+v", cookie)
	}
	e.login(t, c, "carla.nunes@example.com") // segundo login na mesma sessão
	if e.sessions.count() != 1 {
		t.Fatalf("login deveria trocar a sessão, há %d", e.sessions.count())
	}
}

func TestMenuFollowsPermissions(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	_, home := get(t, c, e.srv.URL+"/")
	if strings.Contains(home, `href="/aprovacoes"`) || strings.Contains(home, `href="/admin"`) {
		t.Fatal("membro não deveria ver Aprovações nem Administração")
	}
	if !strings.Contains(home, `href="/projetos/novo"`) {
		t.Fatal("membro deveria ver Novo projeto")
	}
}

func TestHiddenRouteBlockedOnServer(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "fabio.lins@example.com")
	code, _ := get(t, c, e.srv.URL+"/aprovacoes")
	if code != http.StatusForbidden {
		t.Fatalf("admin não pode abrir Aprovações: %d", code)
	}
	if !e.audit.has(audit.AccessDenied) {
		t.Fatal("negação sem evento")
	}
	if code, _ := get(t, c, e.srv.URL+"/admin"); code != http.StatusOK {
		t.Fatalf("admin deveria abrir Administração: %d", code)
	}
}

func TestPostWithoutSessionCSRFRefused(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	resp, _ := post(t, c, e.srv.URL+"/logout", url.Values{"csrf": {"errado"}})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("logout sem CSRF certo deveria dar 403: %d", resp.StatusCode)
	}
}

func TestLogoutDeletesSession(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	resp, _ := post(t, c, e.srv.URL+"/logout", url.Values{"csrf": {tok}})
	if resp.StatusCode != http.StatusSeeOther || e.sessions.count() != 0 {
		t.Fatal("logout não apagou a sessão")
	}
	if !e.audit.has(audit.Logout) {
		t.Fatal("logout sem evento")
	}
}

func TestIdleExpiry(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	*e.now = e.now.Add(31 * time.Minute)
	resp, err := c.Get(e.srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("Location") != "/login?m=expired" || !e.audit.has(audit.SessionExpired) {
		t.Fatal("sessão parada há 31 min deveria expirar com evento")
	}
}

func TestBreakGlassViaNormalLogin(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	_, body := get(t, c, e.srv.URL+"/login")
	if strings.Contains(body, "break-glass") || strings.Contains(body, "root") {
		t.Fatal("a tela de login não deve indicar a conta de emergência")
	}
	resp, _ := post(t, c, e.srv.URL+"/login", url.Values{"csrf": {csrfFrom(t, body)}, "email": {" ROOT@pmo-si.invalid "}, "password": {testPW}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login do root pelo formulário normal falhou: %d", resp.StatusCode)
	}
	code, page := get(t, c, e.srv.URL+"/aprovacoes")
	if code != http.StatusOK {
		t.Fatalf("root deveria abrir Aprovações (D1.1): %d", code)
	}
	if !strings.Contains(page, "conta de emergência") || !e.audit.has(audit.BreakGlassLogin) || !e.audit.has(audit.BreakGlassUse) {
		t.Fatal("uso do root sem aviso na tela ou sem evento")
	}
	if code, _ := get(t, c, e.srv.URL+"/break-glass"); code != http.StatusNotFound {
		t.Fatalf("rota /break-glass deveria ter saído: %d", code)
	}
}

func TestBreakGlassWrongPasswordGeneric(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	_, body := get(t, c, e.srv.URL+"/login")
	resp, page := post(t, c, e.srv.URL+"/login", url.Values{"csrf": {csrfFrom(t, body)}, "email": {"root@pmo-si.invalid"}, "password": {"errada"}})
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(page, "Usuário ou senha inválidos.") {
		t.Fatalf("erro do root deveria ser o mesmo genérico: %d", resp.StatusCode)
	}
}

func TestSSOMicrosoftNotConfigured(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	_, body := get(t, c, e.srv.URL+"/login")
	wantLoginLayout(t, body)
	resp, err := c.Get(e.srv.URL + "/sso/microsoft")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("Location") != "/login?m=sso" || !e.audit.has(audit.SSOAttempt) {
		t.Fatal("SSO não configurado deveria voltar ao login com evento")
	}
	_, page := get(t, c, e.srv.URL+"/login?m=sso")
	wantAll(t, page, "O login da Microsoft não está configurado neste ambiente. Use usuário e senha.")
	wantLoginLayout(t, page)
}

// wantLoginLayout confere o formato da F13: usuário, senha, Entrar, "ou" e Microsoft, nesta ordem e sempre à vista.
func wantLoginLayout(t *testing.T, body string) {
	t.Helper()
	pos := 0
	for _, part := range []string{"<h1>Entrar</h1>", `<div class="card">`, "Usuário<input", `name="email"`, `name="password"`, `<button type="submit">Entrar`,
		`<p class="or"><span>ou</span>`, `href="/sso/microsoft"`, "Entrar com a Microsoft"} {
		i := strings.Index(body[pos:], part)
		if i < 0 {
			t.Fatalf("login sem %q, ou fora de ordem", part)
		}
		pos += i
	}
	for _, out := range []string{"<details", "Ambiente de teste", "só da conta de emergência"} { // retirados pelo dono (F13)
		if strings.Contains(body, out) {
			t.Errorf("login com %q", out)
		}
	}
}

func TestReauthAndRequireReauth(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	resp, _ := post(t, c, e.srv.URL+"/reauth", url.Values{"csrf": {tok}, "password": {"errada"}, "next": {"/meu-acesso"}})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("reauth com senha errada: %d", resp.StatusCode)
	}
	resp, _ = post(t, c, e.srv.URL+"/reauth", url.Values{"csrf": {tok}, "password": {testPW}, "next": {"//evil.example"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("reauth deveria voltar só para caminho local: %s", resp.Header.Get("Location"))
	}
}

func TestRequireReauthMiddleware(t *testing.T) {
	s := &Server{d: Deps{Now: func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) }}}
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	req := httptest.NewRequest("POST", "/critico", nil)
	w := httptest.NewRecorder()
	s.RequireReauth(ok).ServeHTTP(w, req)
	if w.Code != http.StatusSeeOther {
		t.Fatal("sem reautenticação deveria redirecionar")
	}
	at := s.d.Now()
	sess := &auth.Session{ReauthAt: &at}
	req = req.WithContext(context.WithValue(req.Context(), sessKey{}, sess))
	w = httptest.NewRecorder()
	s.RequireReauth(ok).ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatal("com reautenticação recente deveria passar")
	}
}

func TestLanguageSwitch(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	resp, err := c.Get(e.srv.URL + "/lang?to=en-US&next=https://evil.example")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("Location") != "/" {
		t.Fatal("next externo deveria virar /")
	}
	_, body := get(t, c, e.srv.URL+"/login")
	if !strings.Contains(body, `<html lang="en-US">`) || !strings.Contains(body, "Sign in") {
		t.Fatal("idioma não trocou para en-US")
	}
	if !strings.Contains(body, "/static/flags/br.svg") || !strings.Contains(body, "/static/flags/us.svg") {
		t.Fatal("botão de idioma sem as bandeiras")
	}
}

func TestStaticAndFavicon(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	for _, p := range []string{"/favicon.svg", "/static/css/app.css", "/static/flags/br.svg", "/static/microsoft.svg"} {
		if code, body := get(t, c, e.srv.URL+p); code != 200 || len(body) == 0 {
			t.Fatalf("%s indisponível: %d", p, code)
		}
	}
}

func sampleQR(t *testing.T) qr.Code {
	t.Helper()
	c, err := qr.Encode("otpauth://totp/PMO%20SI:lia.campos@example.com?secret=ABCDEFGH")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestEveryTemplateRendersInBothLanguages(t *testing.T) {
	d, _ := LoadDicts()
	r, err := NewRenderer(d)
	if err != nil {
		t.Fatal(err)
	}
	p := &rbac.Principal{UserID: 1, DisplayName: "Teste", Perms: rbac.BreakGlassSet(), BreakGlass: true}
	data := map[string]any{
		"login": loginData{}, "reauth": reauthData{}, "password": passwordData{Notice: &notice{"error", "password.weak"}, Current: true}, "home": sampleHome(), "my_items": sampleMine(),
		"construction": nil, "me": meData{}, "admin": newAdminData(sampleOverview(), rbac.BreakGlassSet(), true), "admin_sso_off": nil, "admin_retention": overview.Retention{Total: 3}, "admin_antivirus": antivirusData{State: "down"}, "admin_roles": sampleRoles(), "sso_callback": "/sso/microsoft/finish?code=a", "admin_sso": sampleSSOConfig(), "error": errorData{Kind: "notfound"},
		"admin_users":         usersData{Users: sampleUsers(), Statuses: userStatuses, Notice: &notice{"ok", "identity.ok.saved"}},
		"admin_user_form":     userFormData{User: sampleUsers()[0], Errors: identity.FieldErrors{"email": "identity.err.email"}},
		"mfa_code":            codeData{Notice: &notice{"error", "mfa.code.error"}},
		"mfa_enroll":          enrollData{QR: sampleQR(t), Key: "ABCD EFGH"},
		"admin_user_password": provisionalData{ID: 7, Email: "lia.campos@example.com", Password: sampleProvisional.Password, ExpiresAt: sampleProvisional.ExpiresAt, SSOOn: true},
		"admin_groups":        groupsData{Groups: []identity.Group{{ID: 1, Name: "Equipe SI", Roles: []string{"member"}}, {ID: 2, Name: "Vazio"}}},
		"admin_group_form": groupFormData{Group: sampleGroup(), Roles: roleRows([]string{"admin"}),
			Notice: &notice{"warn", "identity.warn.admin_approver"}},
		"admin_identity_config": settingsData{Settings: identity.Settings{AllowSelfAssign: true}},
		"project_form": projectFormData{New: true, In: project.Input{OwnerID: 3}, Owners: samplePeople(), Approvers: samplePeople(),
			Drafts: []project.Project{sampleProject(project.StatusDraft)}, Errors: project.FieldErrors{"due": "project.err.due"}},
		"project_edit": projectViewData{Project: sampleProject(project.StatusInProgress), In: &project.EditInput{Title: "T"}, CanDue: true,
			Ops: map[string]bool{"edit": true}, Errors: project.FieldErrors{"detail_risks": "details.err.both"}, extrasView: extrasView{CanOwner: true}, Plan: samplePlanView()},
		"project_export": exportData{Project: sampleProject(project.StatusInProgress), History: sampleEdits(), Stages: []exportStage{{Name: "E", Activities: []exportActivity{{Activity: project.Activity{Title: "A", Status: "done"}, Evidence: sampleEvidence()}}}}},
		"project_import": importData{Errors: []project.ImportError{{Line: 2, Column: "due", Key: "project.err.due"}, {Key: "import.err.empty"}}, Limit: true},
		"project_view": projectViewData{Ops: map[string]bool{"acceptance": true}, AcceptAsk: &project.Request{CanDecide: true, CanWithdraw: true}, DueAsk: &project.Request{CanDecide: true, CanWithdraw: true, RequesterRoot: true}, Decide: true, Pencil: true, Project: sampleProject(project.StatusInProgress), History: sampleHistory(), CanEdit: true, Health: sampleHealth(),
			Chart: buildChart(sampleSnapshots(), burnup), extrasView: extrasView{CanOwner: true, NewOwners: samplePeople()},
			Notice: &notice{"ok", "project.ok.submitted"}, Plan: samplePlanView()},
		"project_list": projectListData{Items: healthRows([]project.Project{sampleProject(project.StatusInProgress), sampleProject(project.StatusPaused)},
			nil, ""), Statuses: project.ListStatuses, Healths: project.HealthLevels},
		"dashboard": sampleDashboard(), "dependencies": sampleDeps(), "blocked": sampleBlocked(), "alerts": alertsData{Approver: true, Messages: sampleMessages()}, "outbox": outboxData{Messages: sampleMessages(), MailOn: true}, "admin_mail": sampleMailConfig(), "admin_templates": templatesData{Items: sampleTemplates(), Failed: sampleTemplates()[1]}, "events": sampleEvents(), "siem_queue": siemData{Categories: settings.SIEMCategories, Queue: []settings.SIEMMessage{{Payload: "<b>"}}},
		"admin_params":      paramsData{Notice: &notice{"error", "params.err.invalid"}, Section: healthParamsPath},
		"project_access":    sampleAccessData(),
		"project_duplicate": duplicateData{Notice: &notice{"error", "duplicate.err.owner"}, Project: project.Project{ID: 5, Title: "T", Restricted: true}, Owners: samplePeople(), Approvers: samplePeople(), Errors: project.FieldErrors{"title": "project.err.title", "owner_id": "project.err.owner", "approver_id": "project.err.approver", "due": "project.err.due"}},
		"project_approver":  approverData{Notice: &notice{"error", "approver.err.same"}, Project: sampleProject(project.StatusPending), Approvers: samplePeople(), Reason: "Motivo"},
		"stage_form":        stageFormData{Project: sampleProject(project.StatusInProgress), Stage: project.Stage{ID: 12, Name: "Vazia"}},
		"activity_form": activityFormData{Project: sampleProject(project.StatusInProgress), Activity: project.Activity{ID: 21},
			Errors: project.FieldErrors{"weight": "activity.err.weight"}},
		"approvals": approvalsData{Items: []project.Pending{{Project: sampleProject(project.StatusPending), AsSubstitute: true}},
			Dues:    []project.PendingRequest{{Project: sampleProject(project.StatusInProgress), Request: sampleDueAsk(), AsNamed: true}},
			Accepts: []project.PendingRequest{{Project: sampleProject(project.StatusAcceptance), Request: sampleAcceptAsk(), AsSub: true, OpenItems: []project.OpenActivity{{Title: "A", Status: "todo"}}}}},
		"admin_substitutes": substitutesData{Rows: sampleSubstitutes(), Approvers: samplePeople()},
	}
	type sample struct {
		name string
		data any
	}
	samples := []sample{ // variações do usuário local (F9)
		{"login", loginData{Incomplete: true}},
		{"reauth", reauthData{Code: true}}, {"password", passwordData{Current: true, Local: true}}, {"me", meData{SSO: true}},
		{"admin_user_form", userFormData{New: true, SSO: true, User: identity.User{Active: true, Local: true}}},
		{"admin_user_form", userFormData{SSO: true, SSOOn: true, User: sampleUsers()[2], Errors: identity.FieldErrors{"subject": "identity.err.subject"}}},
		{"admin_user_password", provisionalData{ID: 7, Reset: true}},
		{"admin_user_form", userFormData{User: lockedUser(0), Locked: true}}, {"admin_user_form", userFormData{User: lockedUser(1), Locked: true, Self: true}},
		{"admin_user_form", userFormData{User: lockedUser(3), Locked: true}}, {"admin_users", usersData{Users: []identity.User{lockedUser(0)}, Statuses: userStatuses}},
	}
	for _, name := range pages {
		samples = append(samples, sample{name, data[name]})
	}
	for _, lang := range []string{LangPT, LangEN} {
		for _, sm := range samples {
			name := sm.name
			w := httptest.NewRecorder()
			r.Render(w, 200, name, Page{Lang: lang, P: p, Menu: visibleMenu(p, "/admin/usuarios"), Data: sm.data})
			body := w.Body.String()
			if w.Code != 200 || !strings.Contains(body, `rel="icon"`) {
				t.Fatalf("%s/%s não renderizou", lang, name)
			}
			if regexp.MustCompile(`>(mfa|menu|login|password|bg|sso|home|me|admin|error|role|construction|identity|project|approvals|status|history|subst|plan|stage|activity|mine|list|health|dash|report|params|chart|deps|notify|template|reference|events|siem|teams|ssocfg|mailcfg|details|risk|comments|evidence|antivirus|export|import|access|request|approver|owner)\.[a-z_.]+<`).MatchString(body) {
				t.Fatalf("%s/%s mostra chave sem tradução", lang, name)
			}
		}
	}
}

func TestSafeNext(t *testing.T) {
	cases := map[string]string{"/meu-acesso": "/meu-acesso", "": "/", "//x.com": "/", "https://x.com": "/", "/a\\b": "/"}
	for in, want := range cases {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q)=%q, esperado %q", in, got, want)
		}
	}
}
