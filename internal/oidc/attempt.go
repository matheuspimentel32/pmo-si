package oidc

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

var b64 = base64.RawURLEncoding

// AttemptTTL é o prazo para concluir o login na Microsoft.
const AttemptTTL = 10 * time.Minute

// Attempt é uma tentativa de login em andamento. Fica num cookie do próprio navegador (D5 = A).
type Attempt struct {
	State    string    `json:"s"`
	Nonce    string    `json:"n"`
	Verifier string    `json:"v"` // segredo do PKCE
	Reauth   bool      `json:"r"` // novo login para ação crítica (D4)
	Next     string    `json:"p"` // tela de volta, só na ação crítica
	Started  time.Time `json:"t"`
	Test     bool      `json:"x"` // teste da tela de configuração: não abre sessão
	Version  int64     `json:"c"` // versão da configuração testada
}

// NewAttempt sorteia state, nonce e o segredo do PKCE.
func NewAttempt(reauth bool, next string, now time.Time) (Attempt, error) {
	state, err := randomToken()
	if err != nil {
		return Attempt{}, err
	}
	nonce, err := randomToken()
	if err != nil {
		return Attempt{}, err
	}
	return Attempt{State: state, Nonce: nonce, Verifier: oauth2.GenerateVerifier(), Reauth: reauth, Next: next, Started: now}, nil
}

// StateMatches compara o state recebido em tempo constante.
func (a Attempt) StateMatches(state string) bool {
	return a.State != "" && subtle.ConstantTimeCompare([]byte(a.State), []byte(state)) == 1
}

// Sealer assina o cookie da tentativa. Sem a assinatura, quem usa um computador destravado
// poderia mudar a hora de início e passar na ação crítica com um login antigo.
// A chave vive só na memória: reiniciar o servidor invalida as tentativas em andamento.
type Sealer struct{ key []byte }

// NewSealer sorteia a chave.
func NewSealer() (Sealer, error) {
	key := make([]byte, 32)
	_, err := rand.Read(key)
	return Sealer{key: key}, err
}

func (s Sealer) mac(payload string) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(payload))
	return b64.EncodeToString(m.Sum(nil))
}

// Seal devolve o valor do cookie.
func (s Sealer) Seal(a Attempt) (string, error) {
	raw, err := json.Marshal(a)
	payload := b64.EncodeToString(raw)
	return payload + "." + s.mac(payload), err
}

// Open confere a assinatura e o prazo de 10 minutos.
func (s Sealer) Open(value string, now time.Time) (Attempt, bool) {
	payload, mac, ok := strings.Cut(value, ".")
	if !ok || !hmac.Equal([]byte(mac), []byte(s.mac(payload))) {
		return Attempt{}, false
	}
	raw, err := b64.DecodeString(payload)
	if err != nil {
		return Attempt{}, false
	}
	var a Attempt
	if json.Unmarshal(raw, &a) != nil {
		return Attempt{}, false
	}
	age := now.Sub(a.Started)
	return a, age >= 0 && age < AttemptTTL
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	_, err := rand.Read(b)
	return b64.EncodeToString(b), err
}
