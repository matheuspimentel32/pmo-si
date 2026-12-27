package itest

import (
	"context"
	"testing"
)

// searchFlow cobre a busca da 7.1 num projeto arquivado (plano F7.1).
func searchFlow(t *testing.T, p pools, found func(string) bool, id int64) {
	t.Helper()
	if _, err := p.app.Exec(context.Background(), `UPDATE pmo.projects SET title = 'MIGRAÇÃO do Cofre 100% pronta',
		objective = 'Rotação de chaves', reference = 'SEC-987' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"", "migração", "migracao", "MIGRACA\u0303O", "cofre migra", "rotacao", "sec-987", "cofre chaves", "100%"} {
		if !found(s) {
			t.Errorf("busca %q deveria encontrar", s)
		}
	}
	// Curingas e aspas são texto comum; todas as palavras precisam aparecer.
	for _, s := range []string{"cofre inexistente", "%", "_", "cofre%pronta", "' OR 1=1 --"} {
		want := s == "%"
		if found(s) != want {
			t.Errorf("busca %q: esperado %v", s, want)
		}
	}
}
