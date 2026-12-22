package auth

import (
	"crypto/subtle"
	"encoding/base64"
)

// EncodeCSRF prepara o token para o campo oculto do formulário.
func EncodeCSRF(token []byte) string { return base64.RawURLEncoding.EncodeToString(token) }

// CheckCSRF compara o valor enviado com o esperado, em tempo constante.
func CheckCSRF(expected []byte, submitted string) bool {
	if len(expected) != tokenBytes {
		return false
	}
	got, err := base64.RawURLEncoding.DecodeString(submitted)
	if err != nil || len(got) != tokenBytes {
		return false
	}
	return subtle.ConstantTimeCompare(expected, got) == 1
}

// NewCSRFToken gera token para formulários antes do login (cookie + campo).
func NewCSRFToken() ([]byte, error) { return randomBytes(tokenBytes) }
