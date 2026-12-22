package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"pmo-si/internal/rbac"
)

func TestDictsHaveSameKeys(t *testing.T) {
	d, err := LoadDicts()
	if err != nil {
		t.Fatal(err)
	}
	for k := range d[LangPT] {
		if _, ok := d[LangEN][k]; !ok {
			t.Errorf("chave %q falta no en-US", k)
		}
	}
	for k := range d[LangEN] {
		if _, ok := d[LangPT][k]; !ok {
			t.Errorf("chave %q falta no pt-BR", k)
		}
	}
}

func TestPickLang(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	if PickLang(r) != LangPT {
		t.Fatal("padrão deveria ser pt-BR")
	}
	r.Header.Set("Accept-Language", "en-GB,en;q=0.9")
	if PickLang(r) != LangEN {
		t.Fatal("Accept-Language en deveria escolher en-US")
	}
	r.AddCookie(&http.Cookie{Name: langCookie, Value: "pt-BR"})
	if PickLang(r) != LangPT {
		t.Fatal("cookie deveria ter prioridade")
	}
	r2 := httptest.NewRequest("GET", "/", nil)
	r2.AddCookie(&http.Cookie{Name: langCookie, Value: "xx"})
	if PickLang(r2) != LangPT {
		t.Fatal("cookie inválido deveria ser ignorado")
	}
}

// Toda permissão do catálogo tem nome legível na tela Meu acesso.
func TestEveryPermissionHasName(t *testing.T) {
	d, err := LoadDicts()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range rbac.All {
		if _, ok := d[LangPT]["perm."+string(p)]; !ok {
			t.Errorf("falta o nome da permissão %s", p)
		}
	}
}
