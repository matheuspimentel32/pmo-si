package project

import (
	"strings"
	"testing"
)

func TestReference(t *testing.T) {
	for in, want := range map[string]string{" SEC-123 ": "SEC-123", "": "", "Chamado INC0012345 no ServiceNow": "Chamado INC0012345 no ServiceNow", strings.Repeat("é", 200): strings.Repeat("é", 200)} {
		if got, ok := CleanReference(in); !ok || got != want {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
	for _, in := range []string{strings.Repeat("a", 201), "duas\nlinhas", "a\x00b", "\xff"} {
		if _, ok := CleanReference(in); ok {
			t.Errorf("%q deveria ser recusada", in)
		}
	}
	for in, want := range map[string]string{"https://jira.example.com/browse/SEC-1": "https://jira.example.com/browse/SEC-1", "https://x.example.com/a?id=1#b": "https://x.example.com/a?id=1#b",
		"SEC-1": "", "http://x.example.com": "", "javascript:alert(1)": "", "https://": "", "https://u:p@x.example.com": "", "ver https://x.example.com": "", "https://x.example.com e mais": "", "": ""} {
		if got := ReferenceLink(in); got != want {
			t.Errorf("link de %q: %q, esperado %q", in, got, want)
		}
	}
}
