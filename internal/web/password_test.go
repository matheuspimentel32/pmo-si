package web

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
)

const newRootPW = "Senha-Sintetica-123"

// loginProvisional entra com o root de senha provisória e devolve o CSRF da tela de troca.
func loginProvisional(t *testing.T, e *env, c *http.Client) string {
	t.Helper()
	e.users.users[9].MustChange = true
	_, body := get(t, c, e.srv.URL+"/login")
	resp, _ := post(t, c, e.srv.URL+"/login", url.Values{"csrf": {csrfFrom(t, body)}, "email": {auth.BreakGlassEmail}, "password": {testPW}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login do root: %d", resp.StatusCode)
	}
	_, page := get(t, c, e.srv.URL+passwordPath)
	return csrfFrom(t, page)
}

// allRoutes lê do código as rotas escritas por extenso e soma as montadas com constantes.
func allRoutes(t *testing.T) []string {
	t.Helper()
	files, _ := filepath.Glob("*.go")
	routes := []string{"GET " + paramsPath, "POST " + paramsPath + "/health", "GET " + templatesPath, "POST " + templatesPath,
		"GET " + ssoReauth, "GET " + ssoConfigPath}
	re := regexp.MustCompile(`"((?:GET|POST) /[^"]+|/(?:admin|projetos)[^"]*)"`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			if r := m[1]; strings.HasPrefix(r, "/") {
				routes = append(routes, "GET "+r, "POST "+r)
			} else {
				routes = append(routes, r)
			}
		}
	}
	return routes
}

func TestProvisionalPasswordBlocksEveryRoute(t *testing.T) {
	e, _ := newSSOEnv(t)
	c := e.client(t)
	tok := loginProvisional(t, e, c)
	public := map[string]bool{"/static/": true, "/favicon.svg": true, "/login": true, "/lang": true,
		"/sso/microsoft": true, "/sso/microsoft/callback": true, "/logout": true}
	mux := e.srv.Config.Handler.(*Server).mux
	checked := 0
	for _, route := range allRoutes(t) {
		method, path, _ := strings.Cut(route, " ")
		path = strings.ReplaceAll(path, "{$}", "")
		path = regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(path, "1")
		if public[path] {
			continue
		}
		req, _ := http.NewRequest(method, e.srv.URL+path, nil)
		if _, pattern := mux.Handler(req); pattern == "/" || pattern == "" {
			continue // texto parecido com rota, mas sem rota registrada
		}
		var loc string
		if method == http.MethodPost {
			resp, _ := post(t, c, e.srv.URL+path, url.Values{"csrf": {tok}})
			loc = resp.Header.Get("Location")
		} else {
			loc = location(t, c, e.srv.URL+path)
		}
		if loc != passwordPath {
			t.Errorf("%s %s aberta antes da troca (Location %q)", method, path, loc)
		}
		checked++
	}
	if checked < 40 {
		t.Fatalf("só %d rotas conferidas: a leitura das rotas quebrou", checked)
	}
	t.Logf("%d rotas conferidas", checked)
}

func TestProvisionalPasswordChange(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := loginProvisional(t, e, c)
	_, page := get(t, c, e.srv.URL+passwordPath)
	if strings.Contains(page, "id=\"sidebar\"") || !strings.Contains(page, `action="/logout"`) {
		t.Fatal("a tela deveria ter só a troca e o sair")
	}
	change := func(pw, confirm, csrf string) (*http.Response, string) {
		t.Helper()
		return post(t, c, e.srv.URL+passwordPath, url.Values{"csrf": {csrf}, "password": {pw}, "confirm": {confirm}})
	}
	if resp, _ := change(newRootPW, newRootPW, "x"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("troca sem CSRF: %d", resp.StatusCode)
	}
	for _, tc := range []struct{ pw, confirm, msg string }{
		{newRootPW, newRootPW + "x", "não são iguais"},
		{auth.InitialRootPassword, auth.InitialRootPassword, "não cumpre a regra"},
	} {
		resp, body := change(tc.pw, tc.confirm, tok)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, tc.msg) {
			t.Errorf("%q: %d", tc.msg, resp.StatusCode)
		}
	}
	old, _ := url.Parse(e.srv.URL)
	before := c.Jar.Cookies(old)
	resp, _ := change(newRootPW, newRootPW, tok)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("troca válida: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	for _, b := range before {
		for _, a := range c.Jar.Cookies(old) {
			if b.Name == sessionCookie && a.Name == sessionCookie && a.Value == b.Value {
				t.Error("a troca deveria criar sessão nova")
			}
		}
	}
	if code, _ := get(t, c, e.srv.URL+"/"); code != http.StatusOK {
		t.Fatalf("início depois da troca: %d", code)
	}
	if !e.audit.has(audit.RootPassword) {
		t.Fatal("faltou o evento da troca")
	}
	if loc := location(t, c, e.srv.URL+passwordPath); loc != "/" {
		t.Fatalf("tela de troca sem pendência: %q", loc)
	}
}

func TestPasswordChangeOnlyForProvisionalRoot(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	resp, _ := post(t, c, e.srv.URL+passwordPath, url.Values{"csrf": {tok}, "password": {newRootPW}, "confirm": {newRootPW}})
	if resp.Header.Get("Location") != "/" || e.users.users[3].PasswordHash != testHash {
		t.Fatal("usuário comum não troca senha por esta tela")
	}
}
