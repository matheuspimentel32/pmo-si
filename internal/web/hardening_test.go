package web

import (
	"net/http"
	"net/url"
	"testing"
)

// Falhas achadas no teste OWASP de 2026-12-25 (docs/governance/owasp-web.md).

func TestSafeNextRefusesOtherSites(t *testing.T) {
	for _, bad := range []string{"", "x", "//evil.com", "https://evil.com", `/\evil.com`, "/\t/evil.com", "/\n/evil.com", "/\x00/evil.com", "/\x7f/evil.com", "/\u0085/evil.com"} {
		if got := safeNext(bad); got != "/" {
			t.Errorf("safeNext(%q) = %q", bad, got)
		}
	}
	for _, ok := range []string{"/", "/projetos?q=a%09b", "/projetos/5#etapas"} {
		if safeNext(ok) != ok {
			t.Errorf("safeNext(%q) deveria aceitar", ok)
		}
	}
	e := newEnv(t)
	resp, err := e.client(t).Get(e.srv.URL + "/lang?to=pt-BR&next=" + url.QueryEscape("/\t/evil.com"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if l := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || l != "/" {
		t.Errorf("destino: %d %q", resp.StatusCode, l)
	}
}

func TestStaticWithoutListing(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	for path, want := range map[string]int{"/static/": 404, "/static/css/": 404, "/static/flags/": 404, "/static/css/app.css": 200, "/static/flags/br.svg": 200, "/favicon.svg": 200} {
		if code, _ := get(t, c, e.srv.URL+path); code != want {
			t.Errorf("%s: %d, esperado %d", path, code, want)
		}
	}
	if code, _ := get(t, c, e.srv.URL+"/static/css"); code == 200 {
		t.Error("/static/css não pode listar a pasta")
	}
}

func TestHSTS(t *testing.T) {
	e := newEnv(t)
	resp, err := e.client(t).Get(e.srv.URL + "/login")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Strict-Transport-Security") == "" {
		t.Error("falta Strict-Transport-Security")
	}
}
