package web

import (
	"encoding/csv"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/project"
	"pmo-si/internal/settings"
)

func TestEventFilter(t *testing.T) {
	req := strings.Repeat("a1", 16)
	f, ok := eventFilter(url.Values{"category": {"access"}, "result": {"denied"}, "severity": {"critical"}, "actor": {"3"},
		"from": {"2026-12-01"}, "to": {"2026-12-01"}, "ip": {" 10.0.0.9 "}, "request": {req}, "root": {"1"}})
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, project.Zone)
	want := settings.EventFilter{Category: "access", Result: "denied", Severity: "critical", ActorID: 3, From: start, Until: start.AddDate(0, 0, 1),
		IP: netip.MustParseAddr("10.0.0.9"), RequestID: req, RootOnly: true}
	if !ok || f != want {
		t.Errorf("filtro: %+v %v", f, ok)
	}
	for _, bad := range []url.Values{{"category": {"x"}}, {"severity": {"x"}}, {"actor": {"x"}}, {"actor": {"-1"}}, {"from": {"01/12/2026"}},
		{"from": {"2026-12-02"}, "to": {"2026-12-01"}}, {"ip": {"10.0.0"}}, {"request": {"' OR 1=1"}}, {"before": {"x"}}, {"root": {"x"}}} {
		if _, ok := eventFilter(bad); ok {
			t.Errorf("aceitou %v", bad)
		}
	}
}

func TestEventsCSV(t *testing.T) {
	e, c, _ := adminEnv(t)
	code, body := get(t, c, e.srv.URL+"/admin/eventos.csv?category=auth")
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(body, "\ufeff")))
	r.Comma = ';'
	rows, err := r.ReadAll()
	if code != http.StatusOK || err != nil || len(rows) != auditCSVRows+2 || rows[1][4] != "Login realizado" || rows[1][8] != "10.0.0.9" {
		t.Fatalf("CSV: %d %v %d linhas", code, err, len(rows))
	}
	last := e.audit.events[len(e.audit.events)-1]
	if last.Type != audit.AuditExport || last.Detail["filters"] != "category=auth" || last.Detail["rows"] != "10000" {
		t.Errorf("a exportação fica registrada: %+v", last)
	}
	if code, _ := get(t, c, e.srv.URL+"/admin/eventos.csv?ip=x"); code != http.StatusBadRequest {
		t.Errorf("filtro inválido: %d", code)
	}
	e.login(t, c, "carla.nunes@example.com")
	if code, _ := get(t, c, e.srv.URL+"/admin/eventos.csv"); code != http.StatusForbidden {
		t.Errorf("sem permissão: %d", code)
	}
}

// Formulário sem token e dados impossíveis pela tela ficam registrados.
func TestRefusedRequestsAreRecorded(t *testing.T) {
	e, c, tok := adminEnv(t)
	post(t, c, e.srv.URL+"/alertas", url.Values{"csrf": {"errado"}})
	if last := e.audit.events[len(e.audit.events)-1]; last.Type != audit.CSRFFailure || last.ActorID == nil || *last.ActorID != 6 {
		t.Errorf("CSRF: %+v", last)
	}
	_, body := post(t, c, e.srv.URL+"/alertas", url.Values{"csrf": {tok}, "lang": {"xx"}})
	if last := e.audit.events[len(e.audit.events)-1]; last.Type != audit.InvalidInput {
		t.Errorf("entrada inválida: %+v", last)
	}
	if !regexp.MustCompile(`<code>[0-9a-f]{32}</code>`).MatchString(body) {
		t.Error("a tela de erro mostra o código da ocorrência")
	}
}

// Todo tipo de evento do código tem descrição nos dois idiomas.
func TestEveryEventTypeHasDescription(t *testing.T) {
	files, _ := filepath.Glob("../*/*.go")
	re := regexp.MustCompile(`(?m)^\s*(?:const )?\w+\s+= "((?:auth|breakglass|access|identity|project|params|report|admin|system)\.[a-z_.]+)"`)
	d, err := LoadDicts()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || strings.Contains(f, "/web/") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(src), -1) {
			if strings.Contains(m[1], ".err.") {
				continue // chave de mensagem, não evento
			}
			n++
			for _, lang := range []string{LangPT, LangEN} {
				if _, ok := d[lang]["event."+m[1]]; !ok {
					t.Errorf("%s: falta event.%s em %s", f, m[1], lang)
				}
			}
		}
	}
	if n < 50 {
		t.Errorf("a varredura achou só %d tipos", n)
	}
}
