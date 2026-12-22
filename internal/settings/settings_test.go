package settings

import (
	"strings"
	"testing"
)

func TestHealthValid(t *testing.T) {
	if !(Health{7, 10, 2}).Valid() || !(Health{1, 0, 0}).Valid() || !(Health{90, 100, 30}).Valid() {
		t.Error("limites aceitos")
	}
	for _, h := range []Health{{0, 10, 2}, {91, 10, 2}, {7, -1, 2}, {7, 101, 2}, {7, 10, -1}, {7, 10, 31}} {
		if h.Valid() {
			t.Errorf("%+v deveria ser recusado", h)
		}
	}
}

func TestJira(t *testing.T) {
	for in, want := range map[string]string{" sec-123 ": "SEC-123", "": "", "A2_B-9": "A2_B-9"} {
		if got, ok := CleanJiraKey(in); !ok || got != want {
			t.Errorf("chave %q: %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"SEC", "SEC-0", "S-1", "1SEC-1", "SEC-1/../x", "SEC-1\nX", "<b>-1"} {
		if _, ok := CleanJiraKey(in); ok {
			t.Errorf("chave %q deveria ser recusada", in)
		}
	}
	for in, want := range map[string]string{"https://jira.example.com/": "https://jira.example.com", "https://x.example.com/jira": "https://x.example.com/jira", "": ""} {
		if got, ok := CleanJiraURL(in); !ok || got != want {
			t.Errorf("endereço %q: %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"http://jira.example.com", "javascript:alert(1)", "https://", "https://u:p@x.com", "https://x.com?a=1", "https://x.com/#a", "https://" + strings.Repeat("a", 200)} {
		if _, ok := CleanJiraURL(in); ok {
			t.Errorf("endereço %q deveria ser recusado", in)
		}
	}
	if JiraLink("https://x.com", "SEC-1") != "https://x.com/browse/SEC-1" || JiraLink("", "SEC-1") != "" || JiraLink("https://x.com", "") != "" {
		t.Error("link")
	}
}

func TestTemplateValid(t *testing.T) {
	st := ParseStages(" Um \r\n\r\nDois\n")
	if len(st) != 2 || st[0] != "Um" || st[1] != "Dois" {
		t.Fatalf("etapas: %q", st)
	}
	if !(Template{Name: "M", Stages: st}).Valid() {
		t.Error("modelo válido")
	}
	for _, m := range []Template{{Name: "", Stages: st}, {Name: "M"}, {Name: "M", Stages: []string{strings.Repeat("a", 101)}}, {Name: "M", Stages: make([]string, 51)}} {
		if m.Valid() {
			t.Errorf("%+v deveria ser recusado", m)
		}
	}
}
