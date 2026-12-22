package web

import (
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Idiomas suportados (baseline 7.1).
const (
	LangPT = "pt-BR"
	LangEN = "en-US"
)

const langCookie = "pmo_lang"

//go:embed i18n/*.json
var dictFS embed.FS

// Dicts guarda os dois dicionários. Texto de tela só existe aqui.
type Dicts map[string]map[string]string

// LoadDicts lê os dicionários embutidos.
func LoadDicts() (Dicts, error) {
	d := Dicts{}
	for _, lang := range []string{LangPT, LangEN} {
		b, err := dictFS.ReadFile("i18n/" + lang + ".json")
		if err != nil {
			return nil, err
		}
		m := map[string]string{}
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, fmt.Errorf("dicionário %s: %w", lang, err)
		}
		d[lang] = m
	}
	return d, nil
}

// T traduz. Chave ausente aparece como a própria chave (o teste impede isso).
func (d Dicts) T(lang, key string) string {
	if v, ok := d[lang][key]; ok {
		return v
	}
	return key
}

// PickLang usa o cookie e, sem ele, o Accept-Language. Padrão: pt-BR.
func PickLang(r *http.Request) string {
	if c, err := r.Cookie(langCookie); err == nil && validLang(c.Value) {
		return c.Value
	}
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Accept-Language")), "en") {
		return LangEN
	}
	return LangPT
}

func validLang(l string) bool { return l == LangPT || l == LangEN }
