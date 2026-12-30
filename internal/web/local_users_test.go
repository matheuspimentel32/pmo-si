package web

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/identity"
	"pmo-si/internal/mfa"
	"pmo-si/internal/qr"
)

type memMFA struct {
	enc       []byte
	confirmed bool
	last      int64
}

func (m *memSessions) deleteUser(id int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, s := range m.m {
		if s.UserID == id {
			delete(m.m, k)
		}
	}
}

func (m *memUsers) PendingMFA(_ context.Context, id int64) ([]byte, error) {
	if f := m.mfa[id]; f != nil && !f.confirmed {
		return f.enc, nil
	}
	return nil, nil
}
func (m *memUsers) PutMFA(_ context.Context, id int64, old, enc []byte) error {
	if m.mfa == nil {
		m.mfa = map[int64]*memMFA{}
	}
	if f := m.mfa[id]; (f == nil && old == nil) || (f != nil && !f.confirmed && bytes.Equal(f.enc, old)) {
		m.mfa[id] = &memMFA{enc: enc}
	}
	return nil
}
func (m *memUsers) ConfirmMFA(_ context.Context, id int64, enc []byte, step int64) (bool, error) {
	f := m.mfa[id]
	if f == nil || f.confirmed || !bytes.Equal(f.enc, enc) {
		return false, nil
	}
	f.confirmed, f.last, m.users[id].MFA = true, step, true
	m.sess.deleteUser(id)
	return true, nil
}
func (m *memUsers) CheckCode(_ context.Context, id int64, _ time.Time, match auth.CodeMatch) (auth.CodeResult, error) {
	f := m.mfa[id]
	if f == nil || !f.confirmed {
		return auth.CodeResult{}, nil
	}
	step, ok := match(f.enc, f.last)
	if ok {
		f.last = step
	}
	return auth.CodeResult{OK: ok}, nil
}

const (
	liaEmail = "lia.campos@example.com"
	liaPW    = "Senha-Local-Sintetica-1"
)

// addLocal põe a Lia (administradora local, com senha provisória) no ambiente com o SSO desligado.
func addLocal(t *testing.T) (*env, *fakeSSO) {
	t.Helper()
	e, f := newSSOEnv(t)
	f.st.Enabled = false
	exp := e.now.Add(auth.ProvisionalTTL)
	e.users.users[7] = &auth.UserRecord{ID: 7, Subject: "local-1", DisplayName: "Lia Campos", Email: liaEmail, PasswordHash: testHash,
		Active: true, Local: true, MustChange: true, ExpiresAt: &exp}
	e.users.perms[7] = e.users.perms[6]
	return e, f
}

func signIn(t *testing.T, e *env, c *http.Client, pw string) *http.Response {
	t.Helper()
	_, body := get(t, c, e.srv.URL+"/login")
	resp, _ := post(t, c, e.srv.URL+"/login", url.Values{"csrf": {csrfFrom(t, body)}, "email": {liaEmail}, "password": {pw}})
	return resp
}

func submit(t *testing.T, e *env, c *http.Client, path string, form url.Values) (*http.Response, string) {
	t.Helper()
	_, page := get(t, c, e.srv.URL+path)
	form.Set("csrf", csrfFrom(t, page))
	return post(t, c, e.srv.URL+path, form)
}

var keyRe = regexp.MustCompile(`<code class="mfa-key">([A-Z2-7 ]+)</code>`)

// finishAccess faz o primeiro acesso inteiro e devolve o segredo do aplicativo.
func finishAccess(t *testing.T, e *env, c *http.Client) []byte {
	t.Helper()
	if resp := signIn(t, e, c, testPW); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("senha provisória: %d", resp.StatusCode)
	}
	if resp, _ := submit(t, e, c, passwordPath, url.Values{"password": {liaPW}, "confirm": {liaPW}}); resp.Header.Get("Location") != "/" {
		t.Fatalf("troca: %d", resp.StatusCode)
	}
	if loc := location(t, c, e.srv.URL+"/"); loc != enrollPath {
		t.Fatalf("depois da senha: %q", loc)
	}
	_, page := get(t, c, e.srv.URL+enrollPath)
	secret, err := e.box(t).Open(7, e.users.mfa[7].enc)
	if err != nil {
		t.Fatal(err)
	}
	m := keyRe.FindStringSubmatch(page)
	if m == nil || m[1] != mfa.Key(secret) || !strings.Contains(page, `class="qr"`) || strings.Contains(page, `id="sidebar"`) {
		t.Fatal("a tela deveria ter o QR code e a chave, sem o menu")
	}
	if resp, body := submit(t, e, c, enrollPath, url.Values{"code": {"000000"}}); resp.StatusCode != http.StatusUnauthorized || !strings.Contains(body, m[1]) {
		t.Fatalf("código errado no cadastro: %d", resp.StatusCode)
	}
	if resp, _ := submit(t, e, c, enrollPath, url.Values{"code": {mfa.Code(secret, *e.now)}}); resp.Header.Get("Location") != "/" {
		t.Fatalf("cadastro: %d", resp.StatusCode)
	}
	*e.now = e.now.Add(time.Minute)
	return secret
}

func (e *env) box(t *testing.T) *mfa.Box {
	t.Helper()
	return e.srv.Config.Handler.(*Server).d.Auth.Box
}

func TestLocalUserFullAccess(t *testing.T) {
	e, _ := addLocal(t)
	c := e.client(t)
	_, page := get(t, c, e.srv.URL+"/login")
	wantLoginLayout(t, page)
	if strings.Contains(page, "conta de emergência") {
		t.Fatal("com o SSO desligado, o login é o formulário comum")
	}
	secret := finishAccess(t, e, c)
	if code, _ := get(t, c, e.srv.URL+mePath); code != http.StatusOK {
		t.Fatalf("depois do cadastro: %d", code)
	}
	if loc := location(t, c, e.srv.URL+enrollPath); loc != "/" {
		t.Fatalf("a chave não pode ser vista de novo: %q", loc)
	}

	other := e.client(t)
	signIn(t, e, other, liaPW)
	if loc := location(t, other, e.srv.URL+mePath); loc != codePath {
		t.Fatalf("sem o código: %q", loc)
	}
	u, _ := url.Parse(e.srv.URL)
	before := sessionValue(other, u)
	if resp, body := submit(t, e, other, codePath, url.Values{"code": {"000000"}}); resp.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "Código inválido") {
		t.Fatalf("código errado: %d", resp.StatusCode)
	}
	code := mfa.Code(secret, *e.now)
	if resp, _ := submit(t, e, other, codePath, url.Values{"code": {code}}); resp.Header.Get("Location") != "/" {
		t.Fatalf("código certo: %d", resp.StatusCode)
	}
	if after := sessionValue(other, u); after == "" || after == before {
		t.Error("o código certo deveria criar sessão nova")
	}
	third := e.client(t)
	signIn(t, e, third, liaPW)
	if resp, _ := submit(t, e, third, codePath, url.Values{"code": {code}}); resp.StatusCode != http.StatusUnauthorized {
		t.Fatal("código repetido aceito")
	}
}

func sessionValue(c *http.Client, u *url.URL) string {
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name == sessionCookie {
			return ck.Value
		}
	}
	return ""
}

// Nenhuma rota abre antes de concluir o acesso, em nenhuma das duas etapas do segundo fator.
func TestPendingSessionBlocksEveryRoute(t *testing.T) {
	e, _ := addLocal(t)
	c := e.client(t)
	finishAccess(t, e, c)
	pending := e.client(t)
	signIn(t, e, pending, liaPW)
	checkOnly(t, e, pending, codePath)
	e.users.users[7].MFA, e.users.mfa = false, nil
	checkOnly(t, e, pending, enrollPath)
}

func checkOnly(t *testing.T, e *env, c *http.Client, step string) {
	t.Helper()
	public := map[string]bool{"/static/": true, "/favicon.svg": true, "/login": true, "/lang": true,
		"/sso/microsoft": true, "/sso/microsoft/callback": true, "/logout": true, step: true}
	_, page := get(t, c, e.srv.URL+step)
	tok := csrfFrom(t, page)
	mux := e.srv.Config.Handler.(*Server).mux
	checked := 0
	for _, route := range allRoutes(t) {
		method, path, _ := strings.Cut(route, " ")
		path = regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(strings.ReplaceAll(path, "{$}", ""), "1")
		req, _ := http.NewRequest(method, e.srv.URL+path, nil)
		if _, pattern := mux.Handler(req); public[path] || pattern == "/" || pattern == "" {
			continue
		}
		var loc string
		if method == http.MethodPost {
			resp, _ := post(t, c, e.srv.URL+path, url.Values{"csrf": {tok}})
			loc = resp.Header.Get("Location")
		} else {
			loc = location(t, c, e.srv.URL+path)
		}
		if loc != step {
			t.Errorf("%s %s aberta antes de %s (Location %q)", method, path, step, loc)
		}
		checked++
	}
	if checked < 40 {
		t.Fatalf("só %d rotas conferidas", checked)
	}
	t.Logf("%s: %d rotas conferidas", step, checked)
}

func TestSSOTurnedOnDropsLocalSession(t *testing.T) {
	e, f := addLocal(t)
	c := e.client(t)
	finishAccess(t, e, c)
	f.stErr = errors.New("banco fora do ar")
	if code, _ := get(t, c, e.srv.URL+mePath); code != http.StatusInternalServerError {
		t.Fatalf("estado do SSO ilegível: %d", code)
	}
	f.stErr, f.st.Enabled = nil, true
	if loc := location(t, c, e.srv.URL+mePath); loc != "/login?m=expired" || e.sessions.count() != 0 {
		t.Fatalf("a sessão deveria cair: %q", loc)
	}
	if resp := signIn(t, e, c, liaPW); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("login com o SSO ligado: %d", resp.StatusCode)
	}
	f.st.Enabled = false
	if resp := signIn(t, e, c, liaPW); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("SSO desligado de novo: %d", resp.StatusCode)
	}
}

func TestProvisionalExpiresDuringSession(t *testing.T) {
	e, _ := addLocal(t)
	c := e.client(t)
	signIn(t, e, c, testPW)
	soon := e.now.Add(time.Minute)
	e.users.users[7].ExpiresAt = &soon
	*e.now = soon
	if loc := location(t, c, e.srv.URL+passwordPath); loc != "/login?m=expired" {
		t.Fatalf("senha provisória vencida com a sessão aberta: %q", loc)
	}
}

func TestMicrosoftLoginRefusesLocalAccount(t *testing.T) {
	e, f := addLocal(t)
	f.st.Enabled, f.oid = true, "local-1"
	c := e.client(t)
	if loc := location(t, c, start(t, e, c, "/sso/microsoft")); loc != "/login?m=sso_failed" || e.audit.reason(audit.LoginFailure) != "local_account" {
		t.Fatalf("conta local entrou pela Microsoft: %q", loc)
	}
}

func TestLocalReauthAndOwnPassword(t *testing.T) {
	e, _ := addLocal(t)
	c := e.client(t)
	secret := finishAccess(t, e, c)
	_, page := get(t, c, e.srv.URL+"/reauth?next=/admin/usuarios")
	wantAll(t, page, `name="password"`, `name="code"`)
	tok := csrfFrom(t, page)
	form := url.Values{"csrf": {tok}, "password": {liaPW}, "next": {"/admin/usuarios"}}
	if resp, body := post(t, c, e.srv.URL+"/reauth", form); resp.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "Senha ou código inválidos") {
		t.Fatalf("confirmação sem código: %d", resp.StatusCode)
	}
	form.Set("code", mfa.Code(secret, *e.now))
	if resp, _ := post(t, c, e.srv.URL+"/reauth", form); resp.Header.Get("Location") != "/admin/usuarios" {
		t.Fatalf("confirmação: %d", resp.StatusCode)
	}
	*e.now = e.now.Add(time.Minute)
	_, me := get(t, c, e.srv.URL+mePath)
	wantAll(t, me, `href="/trocar-senha"`, "aplicativo autenticador")
	const other = "Outra-Senha-Forte-9"
	change := url.Values{"current": {liaPW}, "password": {other}, "confirm": {other}}
	if resp, _ := submit(t, e, c, passwordPath, change); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("troca sem código: %d", resp.StatusCode)
	}
	change.Set("code", mfa.Code(secret, *e.now))
	if resp, _ := submit(t, e, c, passwordPath, change); resp.Header.Get("Location") != mePath+"?m=password" {
		t.Fatalf("troca: %d", resp.StatusCode)
	}
	if code, body := get(t, c, e.srv.URL+mePath+"?m=password"); code != http.StatusOK || !strings.Contains(body, "Senha alterada") {
		t.Fatalf("a sessão nova já deveria estar completa: %d", code)
	}
}

// adminTok entra como administrador, com a identidade confirmada.
func adminTok(t *testing.T, e *env, c *http.Client) string {
	t.Helper()
	tok := e.login(t, c, "fabio.lins@example.com")
	post(t, c, e.srv.URL+"/reauth", url.Values{"csrf": {tok}, "password": {testPW}, "next": {"/admin"}})
	return tok
}

func TestAdminManagesLocalUsers(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := adminTok(t, e, c)
	send := func(path string, form url.Values) (*http.Response, string) {
		t.Helper()
		form.Set("csrf", tok)
		return post(t, c, e.srv.URL+path, form)
	}
	form := url.Values{"access": {"local"}, "display_name": {"Nova Pessoa"}, "email": {"invalido"}}
	if resp, body := send("/admin/usuarios/novo", form); resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `value="local" checked`) {
		t.Fatalf("e-mail inválido: %d", resp.StatusCode)
	}
	form.Set("email", "nova@example.com")
	resp, body := send("/admin/usuarios/novo", form)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, sampleProvisional.Password) || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("criação: %d", resp.StatusCode)
	}
	if call, _ := e.ident.last(); call.Op != "create_local" || call.Arg != "nova@example.com" {
		t.Fatalf("chamada: %+v", call)
	}
	if resp, _ := send("/admin/usuarios/novo", url.Values{"access": {"x"}}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("tipo desconhecido: %d", resp.StatusCode)
	}
	_, page := get(t, c, e.srv.URL+"/admin/usuarios/7")
	wantAll(t, page, "/admin/usuarios/7/redefinir", "/admin/usuarios/7/vincular", "Cadastrado")
	if strings.Contains(page, sampleProvisional.Password) || strings.Contains(page, "local-1") {
		t.Fatal("a senha só aparece uma vez, e o identificador interno não interessa à pessoa")
	}
	if _, page = get(t, c, e.srv.URL+"/admin/usuarios/3"); strings.Contains(page, "/redefinir") {
		t.Fatal("pessoa da Microsoft não tem acesso local para redefinir")
	}
	if resp, body := send("/admin/usuarios/7/redefinir", url.Values{}); resp.StatusCode != http.StatusOK || !strings.Contains(body, sampleProvisional.Password) {
		t.Fatalf("redefinição: %d", resp.StatusCode)
	}
	e.ident.nextErr = identity.ErrBreakGlass
	if resp, body := send("/admin/usuarios/9/redefinir", url.Values{}); resp.StatusCode != http.StatusForbidden || strings.Contains(body, sampleProvisional.Password) {
		t.Fatalf("senha para a root: %d", resp.StatusCode)
	}
	if resp, body := send("/admin/usuarios/7/vincular", url.Values{"object_id": {"abc"}}); resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Informe o Object ID") {
		t.Fatalf("Object ID inválido: %d", resp.StatusCode)
	}
	if resp, _ := send("/admin/usuarios/7/vincular", url.Values{"object_id": {" " + strings.ToUpper("ab"+carlaOID[2:]) + " "}}); resp.Header.Get("Location") != "/admin/usuarios/7?m=linked" {
		t.Fatalf("vínculo: %d", resp.StatusCode)
	}
	if call, _ := e.ident.last(); call.Op != "link" || call.Arg != "ab"+carlaOID[2:] {
		t.Fatalf("chamada: %+v", call)
	}
	for _, ev := range e.audit.events {
		for _, v := range ev.Detail {
			if strings.Contains(v, sampleProvisional.Password) {
				t.Fatal("a senha provisória foi para o log")
			}
		}
	}
}

func TestLocalUserAdminNeedsPermissionAndReauth(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	for _, p := range []string{"redefinir", "vincular"} {
		if resp, _ := post(t, c, e.srv.URL+"/admin/usuarios/7/"+p, url.Values{"csrf": {tok}}); resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s sem permissão: %d", p, resp.StatusCode)
		}
	}
	tok = e.login(t, c, "fabio.lins@example.com")
	for _, p := range []string{"redefinir", "vincular"} {
		if resp, _ := post(t, c, e.srv.URL+"/admin/usuarios/7/"+p, url.Values{"csrf": {tok}}); resp.Header.Get("Location") != "/reauth?next=/admin/usuarios/7" {
			t.Errorf("%s sem confirmar a identidade: %d", p, resp.StatusCode)
		}
	}
	if _, n := e.ident.last(); n != 0 {
		t.Error("nada deveria ter sido gravado")
	}
}

func TestSSOScreenWarnsAboutLocalUsers(t *testing.T) {
	e, f := newSSOEnv(t)
	f.st.Enabled, f.st.LocalUsers = false, 4
	c := e.client(t)
	rootReady(t, e, c)
	if _, page := get(t, c, e.srv.URL+ssoConfigPath); !strings.Contains(page, "deixam de entrar") || !strings.Contains(page, "<strong>4</strong>") {
		t.Error("faltou o aviso ao ligar")
	}
	f.st.Enabled = true
	if _, page := get(t, c, e.srv.URL+ssoConfigPath); !strings.Contains(page, "voltam a entrar") {
		t.Error("faltou o aviso ao desligar")
	}
}

func TestQRFitsLongEmail(t *testing.T) {
	secret, _ := mfa.NewSecret()
	for _, n := range []int{1, 100, 240} {
		if _, err := qr.Encode(mfa.URI(strings.Repeat("a", n)+"@example.com", secret)); err != nil {
			t.Errorf("e-mail de %d caracteres: %v", n, err)
		}
	}
}
