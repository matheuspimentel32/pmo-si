package auth

import (
	"bytes"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func TestNewSessionRotatesIDAndHashesIt(t *testing.T) {
	tok1, s1, err := NewSession(1, t0)
	if err != nil {
		t.Fatal(err)
	}
	tok2, s2, _ := NewSession(1, t0)
	if tok1 == tok2 || bytes.Equal(s1.IDHash, s2.IDHash) {
		t.Fatal("ID de sessão repetido")
	}
	if bytes.Equal(s1.IDHash, []byte(tok1)) || !bytes.Equal(s1.IDHash, HashToken(tok1)) {
		t.Fatal("o banco deve guardar só o hash do ID")
	}
	if !ValidTokenFormat(tok1) || ValidTokenFormat("abc") {
		t.Fatal("validação de formato do token errada")
	}
}

func TestIdleTimeout(t *testing.T) {
	_, s, _ := NewSession(1, t0)
	if err := s.Check(t0.Add(29 * time.Minute)); err != nil {
		t.Fatal("expirou antes de 30 min")
	}
	if err := s.Check(t0.Add(30 * time.Minute)); err == nil {
		t.Fatal("não expirou com 30 min parado")
	}
}

func TestAbsoluteLimit(t *testing.T) {
	_, s, _ := NewSession(1, t0)
	s.LastSeenAt = t0.Add(8*time.Hour - time.Minute)
	if err := s.Check(t0.Add(8 * time.Hour)); err == nil {
		t.Fatal("não respeitou o teto de 8 h")
	}
}

func TestReauthWindow(t *testing.T) {
	_, s, _ := NewSession(1, t0)
	if s.ReauthValid(t0) {
		t.Fatal("sem reautenticação não pode valer")
	}
	at := t0
	s.ReauthAt = &at
	if !s.ReauthValid(t0.Add(4 * time.Minute)) {
		t.Fatal("reautenticação deveria valer por 5 min")
	}
	if s.ReauthValid(t0.Add(5 * time.Minute)) {
		t.Fatal("reautenticação não deveria valer após 5 min")
	}
}

func TestCSRF(t *testing.T) {
	tok, _ := NewCSRFToken()
	other, _ := NewCSRFToken()
	if !CheckCSRF(tok, EncodeCSRF(tok)) {
		t.Fatal("token correto recusado")
	}
	for _, bad := range []string{"", "xyz", EncodeCSRF(other)} {
		if CheckCSRF(tok, bad) {
			t.Fatalf("token errado aceito: %q", bad)
		}
	}
	if CheckCSRF(nil, "") {
		t.Fatal("esperado vazio não pode aceitar")
	}
}

func TestIsLocked(t *testing.T) {
	until := LockUntil(t0)
	if !IsLocked(&until, t0.Add(14*time.Minute)) {
		t.Fatal("deveria estar bloqueado")
	}
	if IsLocked(&until, t0.Add(15*time.Minute)) || IsLocked(nil, t0) {
		t.Fatal("não deveria estar bloqueado")
	}
}
