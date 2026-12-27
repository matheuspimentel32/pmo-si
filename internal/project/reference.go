package project

import (
	"net/url"
	"strings"
)

// Referência (8.5, plano F8): texto livre no projeto e na atividade, para o número de um chamado ou um endereço.

const maxReference = 200 // igual ao CHECK da 0021

// CleanReference tira espaços das pontas. ok = false se passar do limite ou tiver quebra de linha ("" é aceito).
func CleanReference(s string) (string, bool) {
	s = strings.TrimSpace(s)
	return s, s == "" || validText(s, 1, maxReference, false)
}

// ReferenceLink devolve o endereço quando a referência inteira é um endereço https sem usuário; senão, "".
func ReferenceLink(ref string) string {
	u, err := url.Parse(ref)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(ref, " \t") {
		return ""
	}
	return u.String()
}
