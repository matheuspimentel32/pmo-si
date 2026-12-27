package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Parâmetros do PBKDF2 aprovados no G1 (seção 4.3).
const (
	Iterations = 600_000
	saltLen    = 16
	keyLen     = 32
	hashPrefix = "pbkdf2-sha256"
)

// minIterations recusa hash fraco gravado no banco. Os testes reduzem este valor.
var minIterations = Iterations

var b64 = base64.RawStdEncoding

// HashPassword gera "pbkdf2-sha256$iter$sal$hash".
func HashPassword(password string) (string, error) {
	return hashWith(password, Iterations)
}

func hashWith(password string, iter int) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iter, keyLen)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s$%d$%s$%s", hashPrefix, iter, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// CheckPassword compara em tempo constante. Hash malformado devolve false.
func CheckPassword(encoded, password string) bool {
	iter, salt, want, err := parseHash(encoded)
	if err != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

func parseHash(encoded string) (int, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != hashPrefix {
		return 0, nil, nil, errors.New("hash malformado")
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < minIterations || iter > 10*Iterations {
		return 0, nil, nil, errors.New("iterações fora do permitido")
	}
	salt, err1 := b64.DecodeString(parts[2])
	key, err2 := b64.DecodeString(parts[3])
	if err1 != nil || err2 != nil || len(salt) < saltLen || len(key) != keyLen {
		return 0, nil, nil, errors.New("hash malformado")
	}
	return iter, salt, key, nil
}

// dummyHash equaliza o tempo de resposta quando o usuário não existe.
var dummyHash, _ = HashPassword("senha-inexistente-para-igualar-tempo")

func burnTime(password string) { CheckPassword(dummyHash, password) }

// passwordAlphabet evita caracteres parecidos (0/O, 1/l/I).
const passwordAlphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789-_.!@#%+="

// RandomPassword gera senha aleatória com n caracteres (mínimo 24).
func RandomPassword(n int) (string, error) {
	if n < 24 {
		n = 24
	}
	out := make([]byte, n)
	for i := range out {
		c, err := randIndex(len(passwordAlphabet))
		if err != nil {
			return "", err
		}
		out[i] = passwordAlphabet[c]
	}
	return string(out), nil
}

// Regra da senha do root (dono, 2026-12-22): sem MFA, guardada em cofre. Vale também para os usuários locais (F9).
const (
	RootPasswordMin = 14
	rootPasswordLen = 32
	provisionalLen  = 24
	// ProvisionalTTL é a validade da senha provisória do usuário local.
	ProvisionalTTL = 72 * time.Hour
)

// InitialRootPassword é a senha inicial fixa, escrita na documentação (F5.2, D1, decisão do dono).
// Só vale até o primeiro acesso: não cumpre CheckRootPassword, então nunca pode ser escolhida de novo.
const InitialRootPassword = "root"

// ErrWeakRootPassword indica senha fora da regra do root e dos usuários locais.
var ErrWeakRootPassword = errors.New("a senha precisa de 14 caracteres ou mais, com maiúscula, minúscula, número e caractere especial")

// CheckRootPassword exige o tamanho mínimo e os quatro tipos de caractere.
func CheckRootPassword(password string) error {
	var upper, lower, digit, special bool
	for _, r := range password {
		switch {
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsLower(r):
			lower = true
		case unicode.IsDigit(r):
			digit = true
		case unicode.IsPunct(r) || unicode.IsSymbol(r):
			special = true
		}
	}
	if utf8.RuneCountInString(password) < RootPasswordMin || !upper || !lower || !digit || !special {
		return ErrWeakRootPassword
	}
	return nil
}

// RandomRootPassword sorteia uma senha para o root.
func RandomRootPassword() (string, error) { return randomStrong(rootPasswordLen) }

// RandomProvisional sorteia a senha provisória do usuário local, que será digitada uma vez.
func RandomProvisional() (string, error) { return randomStrong(provisionalLen) }

// randomStrong sorteia até a senha cumprir a regra. Sortear a senha inteira de novo não cria viés de posição.
func randomStrong(n int) (string, error) {
	for {
		pw, err := RandomPassword(n)
		if err != nil {
			return "", err
		}
		if CheckRootPassword(pw) == nil {
			return pw, nil
		}
	}
}

// randIndex sorteia sem viés por rejeição.
func randIndex(n int) (int, error) {
	limit := 256 - 256%n
	b := make([]byte, 1)
	for {
		if _, err := rand.Read(b); err != nil {
			return 0, err
		}
		if int(b[0]) < limit {
			return int(b[0]) % n, nil
		}
	}
}
