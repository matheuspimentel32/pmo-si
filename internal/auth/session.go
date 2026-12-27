package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"
)

// Tempos aprovados no G1 (seção 4.4).
const (
	IdleTimeout   = 30 * time.Minute
	AbsoluteLimit = 8 * time.Hour
	ReauthWindow  = 5 * time.Minute
	TVLimit       = 30 * 24 * time.Hour // teto da sessão travada no modo TV
	tokenBytes    = 32
)

// ErrSessionExpired indica sessão vencida por inatividade ou pelo teto.
var ErrSessionExpired = errors.New("sessão expirada")

// Session é o estado guardado no servidor. O ID bruto nunca é gravado.
type Session struct {
	IDHash     []byte
	UserID     int64
	CSRF       []byte
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
	ReauthAt   *time.Time
	MFAPending bool // usuário local sem o segundo fator: só abre a próxima tela do acesso e o sair
	TVOnly     bool // travada no modo TV: só o painel, sem tempo de inatividade
}

// NewSession cria sessão com ID e token CSRF aleatórios. Devolve o ID bruto para o cookie.
func NewSession(userID int64, now time.Time) (string, Session, error) {
	raw, err := randomBytes(tokenBytes)
	if err != nil {
		return "", Session{}, err
	}
	csrf, err := randomBytes(tokenBytes)
	if err != nil {
		return "", Session{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	s := Session{
		IDHash: HashToken(token), UserID: userID, CSRF: csrf,
		CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(AbsoluteLimit),
	}
	return token, s, nil
}

// HashToken devolve o SHA-256 do ID da sessão, que é o que vai ao banco.
func HashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// Check confere inatividade e teto absoluto.
func (s Session) Check(now time.Time) error {
	if !now.Before(s.ExpiresAt) || (!s.TVOnly && now.Sub(s.LastSeenAt) >= IdleTimeout) {
		return ErrSessionExpired
	}
	return nil
}

// ReauthValid diz se a reautenticação ainda vale para ação crítica.
func (s Session) ReauthValid(now time.Time) bool {
	return s.ReauthAt != nil && now.Sub(*s.ReauthAt) < ReauthWindow && !now.Before(*s.ReauthAt)
}

// ValidTokenFormat descarta cedo cookies com formato impossível.
func ValidTokenFormat(token string) bool {
	b, err := base64.RawURLEncoding.DecodeString(token)
	return err == nil && len(b) == tokenBytes
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := rand.Read(b)
	return b, err
}
