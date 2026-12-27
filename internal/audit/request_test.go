package audit

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestClientIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	for name, c := range map[string]struct {
		remote, forwarded string
		trusted           []netip.Prefix
		want              string
	}{
		"direto":                         {"192.0.2.7:5000", "", nil, "192.0.2.7"},
		"cabeçalho sem proxy confiável":  {"192.0.2.7:5000", "198.51.100.1", nil, "192.0.2.7"},
		"cabeçalho de quem não é proxy":  {"192.0.2.7:5000", "198.51.100.1", trusted, "192.0.2.7"},
		"atrás do proxy":                 {"10.0.0.5:5000", "198.51.100.1", trusted, "198.51.100.1"},
		"endereço falso à esquerda":      {"10.0.0.5:5000", "203.0.113.99, 198.51.100.1", trusted, "198.51.100.1"},
		"dois proxies":                   {"10.0.0.5:5000", "198.51.100.1, 10.0.0.6", trusted, "198.51.100.1"},
		"lixo no cabeçalho":              {"10.0.0.5:5000", "<script>", trusted, "10.0.0.5"},
		"IPv6 com IPv4 embutido":         {"[::ffff:192.0.2.7]:5000", "", nil, "192.0.2.7"},
		"IPv6 com zona":                  {"[fe80::1%eth0]:5000", "", nil, "fe80::1"},
		"sem porta: origem desconhecida": {"pipe", "", nil, "invalid IP"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-For", c.forwarded)
		}
		if got := ClientIP(r, c.trusted).String(); got != c.want {
			t.Errorf("%s: %s, esperado %s", name, got, c.want)
		}
	}
}

func TestNewRequestIsSafeToStore(t *testing.T) {
	r := httptest.NewRequest("GET", "/busca?q=segredo", nil)
	r.Method = "GET\r\nX"
	r.URL.Path = "/a\nb" + strings.Repeat("é", 300)
	r.Header = http.Header{"User-Agent": {"Mozilla\r\nevento forjado\x00\xff"}}
	got := NewRequest(r, nil)
	if strings.ContainsAny(got.Path+got.UserAgent+got.Method, "\r\n\x00") || got.Method != "OTHER" {
		t.Errorf("quebra de linha permitiria forjar registro: %+v", got)
	}
	if strings.Contains(got.Path, "segredo") || len([]rune(got.Path)) != 200 {
		t.Errorf("rota: %q", got.Path)
	}
	if len(got.ID) != 32 || got.ID == NewRequest(r, nil).ID {
		t.Errorf("identificador: %q", got.ID)
	}
}
