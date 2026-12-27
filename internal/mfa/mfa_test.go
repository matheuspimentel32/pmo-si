package mfa

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Vetores da RFC 6238, apêndice B (SHA-1). A RFC mostra 8 dígitos; com 6, valem os últimos 6.
func TestRFC6238Vectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	for at, want := range map[int64]string{
		59: "94287082", 1111111109: "07081804", 1111111111: "14050471",
		1234567890: "89005924", 2000000000: "69279037", 20000000000: "65353130",
	} {
		if got := Code(secret, time.Unix(at, 0)); got != want[2:] {
			t.Errorf("t=%d: %s, esperado %s", at, got, want[2:])
		}
	}
}

func TestMatchWindow(t *testing.T) {
	secret, err := NewSecret()
	if err != nil || len(secret) != SecretLen {
		t.Fatal(len(secret), err)
	}
	now := time.Unix(1_800_000_000, 0)
	for off, want := range map[int]bool{-60: false, -30: true, 0: true, 30: true, 60: false} {
		at := now.Add(time.Duration(off) * time.Second)
		step, ok := Match(secret, Code(secret, at), now)
		if ok != want || (ok && step != stepAt(at)) {
			t.Errorf("%+d s: %v, intervalo %d", off, ok, step)
		}
	}
	c := Code(secret, now)
	if _, ok := Match(secret, c[:3]+" "+c[3:], now); !ok {
		t.Error("código com espaço recusado")
	}
	for _, bad := range []string{"", "12345", c + "0", "abcdef", "١٢٣٤٥٦"} {
		if _, ok := Match(secret, bad, now); ok {
			t.Errorf("aceitou %q", bad)
		}
	}
}

func TestKeyAndURI(t *testing.T) {
	secret := []byte("12345678901234567890")
	const key = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	if got := Key(secret); strings.ReplaceAll(got, " ", "") != key || len(strings.Fields(got)) != 8 {
		t.Errorf("chave: %q", got)
	}
	if got := URI("ana&x=1@example.com", secret); got != "otpauth://totp/PMO%20SI:ana&x=1@example.com?secret="+key+"&issuer=PMO%20SI" {
		t.Errorf("URI: %s", got)
	}
	if got := URI("a?secret=X#y@example.com", secret); strings.Count(got, "?") != 1 || strings.Contains(got, "#") {
		t.Errorf("e-mail muda os parâmetros: %s", got)
	}
	if got := URI(strings.Repeat("a", 240)+"@example.com", secret); len(got) > maxURI || !strings.Contains(got, key) {
		t.Errorf("e-mail longo: %d caracteres", len(got))
	}
}

func TestBox(t *testing.T) {
	dir := t.TempDir()
	b, created, err := LoadBox(dir)
	if err != nil || !created {
		t.Fatal(created, err)
	}
	secret, _ := NewSecret()
	enc, err := b.Seal(7, secret)
	if err != nil || len(enc) != 48 || bytes.Contains(enc, secret) {
		t.Fatalf("cifra: %d bytes, %v", len(enc), err)
	}
	again, created, err := LoadBox(dir)
	if err != nil || created {
		t.Fatal("a chave deveria ser a mesma", err)
	}
	if got, err := again.Open(7, enc); err != nil || !bytes.Equal(got, secret) {
		t.Fatal("não abriu com a mesma chave", err)
	}
	if _, err := b.Open(8, enc); !errors.Is(err, ErrOpen) {
		t.Error("o segredo abriu para outra pessoa")
	}
	other, _, _ := LoadBox(t.TempDir())
	if _, err := other.Open(7, enc); !errors.Is(err, ErrOpen) {
		t.Error("o segredo abriu com a chave de outro servidor")
	}
	enc[20] ^= 1
	if _, err := b.Open(7, enc); !errors.Is(err, ErrOpen) {
		t.Error("o segredo alterado abriu")
	}
	if _, err := b.Open(7, nil); !errors.Is(err, ErrOpen) {
		t.Error("vazio")
	}
}

func TestLoadBoxRefusesBadKeyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, keyFile)
	if err := os.WriteFile(path, make([]byte, 5), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadBox(dir); err == nil {
		t.Error("chave curta aceita")
	}
	if err := os.WriteFile(path, make([]byte, keyLen), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadBox(dir); err == nil {
		t.Error("chave legível por outros aceita")
	}
}
