// Package mfa cuida do segundo fator dos usuários locais: código de aplicativo autenticador
// (TOTP, RFC 6238) e a cifra do segredo guardado no banco (plano F9). Só biblioteca padrão.
package mfa

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" // exigido pela RFC 6238 e pelos aplicativos; o uso em HMAC continua seguro
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	period    = 30 // segundos de validade de cada código
	digits    = 6
	window    = 1 // códigos vizinhos aceitos, para relógio adiantado ou atrasado
	SecretLen = 20
	issuer    = "PMO SI"
	maxURI    = 213 // o que cabe no QR code (internal/qr)
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret sorteia o segredo compartilhado com o aplicativo.
func NewSecret() ([]byte, error) {
	b := make([]byte, SecretLen)
	_, err := rand.Read(b)
	return b, err
}

func stepAt(t time.Time) int64 { return t.Unix() / period }

// codeAt calcula o código do intervalo (RFC 4226, seção 5.3).
func codeAt(secret []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	h := hmac.New(sha1.New, secret)
	h.Write(msg[:])
	sum := h.Sum(nil)
	at := sum[len(sum)-1] & 0x0f
	n := binary.BigEndian.Uint32(sum[at:at+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", digits, n%1_000_000)
}

// Code devolve o código válido no momento.
func Code(secret []byte, now time.Time) string { return codeAt(secret, stepAt(now)) }

// Match confere o código digitado e devolve o intervalo dele. Quem chama recusa intervalo já usado.
func Match(secret []byte, code string, now time.Time) (int64, bool) {
	code = strings.ReplaceAll(code, " ", "") // os aplicativos mostram "123 456"
	if len(code) != digits {
		return 0, false
	}
	var step int64
	ok := false
	for s := stepAt(now) - window; s <= stepAt(now)+window; s++ {
		if subtle.ConstantTimeCompare([]byte(codeAt(secret, s)), []byte(code)) == 1 {
			step, ok = s, true
		}
	}
	return step, ok
}

// Key escreve o segredo para digitação no aplicativo, em grupos de quatro caracteres.
func Key(secret []byte) string {
	s := b32.EncodeToString(secret)
	var parts []string
	for ; len(s) > 4; s = s[4:] {
		parts = append(parts, s[:4])
	}
	return strings.Join(append(parts, s), " ")
}

// URI é o conteúdo do QR code. O e-mail identifica a conta no aplicativo; se não couber, fica de fora.
func URI(email string, secret []byte) string {
	name := url.PathEscape(issuer)
	query := "?secret=" + b32.EncodeToString(secret) + "&issuer=" + name
	if u := "otpauth://totp/" + name + ":" + url.PathEscape(email) + query; len(u) <= maxURI {
		return u
	}
	return "otpauth://totp/" + name + query
}
