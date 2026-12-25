package web

import (
	"net/url"
	"strings"
	"testing"

	"pmo-si/internal/project"
)

func TestProjectSearch(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "fabio.lins@example.com")
	text := `rotação "<b>`
	for path, csv := range map[string]string{"/projetos": "?q=", "/arquivados": "?archived=1&amp;q="} {
		_, body := get(t, c, e.srv.URL+path+"?q="+url.QueryEscape("  "+text+" "))
		if e.proj.lastFilter.Text != text {
			t.Errorf("%s: busca %q", path, e.proj.lastFilter.Text)
		}
		for _, want := range []string{`value="rotação &#34;&lt;b&gt;"`, `/relatorios/projetos.csv` + csv} {
			if !strings.Contains(body, want) {
				t.Errorf("%s sem %q", path, want)
			}
		}
	}
	get(t, c, e.srv.URL+"/relatorios/projetos.csv?q=cofre")
	if e.proj.lastFilter.Text != "cofre" {
		t.Error("o CSV deveria usar a mesma busca")
	}
	// Byte nulo, UTF-8 inválido e texto longo demais são ignorados.
	for _, bad := range []string{"a\x00b", "\xff", strings.Repeat("a", project.MaxSearch+1)} {
		if code, _ := get(t, c, e.srv.URL+"/projetos?q="+url.QueryEscape(bad)); code != 200 || e.proj.lastFilter.Text != "" {
			t.Errorf("busca inválida %q: %d %q", bad, code, e.proj.lastFilter.Text)
		}
	}
}
