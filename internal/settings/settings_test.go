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
