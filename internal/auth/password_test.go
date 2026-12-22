package auth

import (
	"strings"
	"testing"
)

func TestHashAndCheck(t *testing.T) {
	h, err := HashPassword("correta-123")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "pbkdf2-sha256$600000$") {
		t.Fatalf("formato inesperado: %s", h)
	}
	if !CheckPassword(h, "correta-123") {
		t.Fatal("senha correta recusada")
	}
	if CheckPassword(h, "errada") {
		t.Fatal("senha errada aceita")
	}
}

func TestSaltIsRandom(t *testing.T) {
	a, _ := hashWith("x", 1000)
	b, _ := hashWith("x", 1000)
	if a == b {
		t.Fatal("dois hashes iguais para a mesma senha")
	}
}

func TestWeakOrMalformedHashRefused(t *testing.T) {
	weak, _ := hashWith("x", 1000) // abaixo do mínimo de produção
	cases := []string{weak, "", "pbkdf2-sha256$600000$xx", "md5$1$a$b", "pbkdf2-sha256$abc$a$b"}
	for _, h := range cases {
		if CheckPassword(h, "x") {
			t.Fatalf("hash inválido aceito: %q", h)
		}
	}
}

func TestRandomPassword(t *testing.T) {
	p, err := RandomPassword(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(p) != 24 {
		t.Fatalf("tamanho mínimo não respeitado: %d", len(p))
	}
	q, _ := RandomPassword(24)
	if p == q {
		t.Fatal("duas senhas iguais")
	}
}

func TestCheckRootPassword(t *testing.T) {
	cases := map[string]bool{
		"Abcdefghijk1#x": true, // 14 caracteres, os quatro tipos
		"Abcdefghijk1#":  false,
		"abcdefghijk1#x": false,
		"ABCDEFGHIJK1#X": false,
		"Abcdefghijkl#x": false,
		"Abcdefghijk12x": false,
		"Abcdefghijk1 x": false, // espaço não conta como especial
		"Ábcdéfghijk1#":  false, // 13 caracteres, mesmo com 15 bytes
		"":               false,
	}
	for pw, want := range cases {
		if got := CheckRootPassword(pw) == nil; got != want {
			t.Errorf("CheckRootPassword(%q) = %v, esperado %v", pw, got, want)
		}
	}
}

func TestRandomRootPasswordFollowsRule(t *testing.T) {
	for range 2000 {
		pw, err := RandomRootPassword()
		if err != nil {
			t.Fatal(err)
		}
		if len(pw) != rootPasswordLen || CheckRootPassword(pw) != nil {
			t.Fatal("senha gerada fora da regra do root")
		}
	}
}
