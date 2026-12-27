// Package auth cuida de identidade, senha, sessão, CSRF e bloqueio.
package auth

import (
	"context"
	"errors"
	"time"
)

// ErrInvalidCredentials é a única falha mostrada a quem tenta entrar (S14).
var ErrInvalidCredentials = errors.New("usuário ou senha inválidos")

// Identity é o que um provedor devolve. Papéis nunca vêm do provedor.
type Identity struct {
	Subject     string
	DisplayName string
	Email       string
	Groups      []string
}

// Credentials são os dados digitados no login.
type Credentials struct {
	Email    string
	Password string
}

// Provider autentica por e-mail e senha (PasswordProvider). O login pela Microsoft fica em internal/sso.
type Provider interface {
	Authenticate(ctx context.Context, c Credentials) (Identity, error)
}

// UserRecord é a linha de pmo.users que o login precisa.
type UserRecord struct {
	ID           int64
	Subject      string
	DisplayName  string
	Email        string
	PasswordHash string
	BreakGlass   bool
	Active       bool
	LockedUntil  *time.Time
	MustChange   bool       // senha provisória: precisa trocá-la antes de qualquer outra coisa (5.2 e F9)
	Local        bool       // entra com senha do próprio sistema e código do aplicativo (F9)
	MFA          bool       // aplicativo autenticador cadastrado e confirmado
	ExpiresAt    *time.Time // fim da senha provisória do usuário local
}

// Expired diz se a senha provisória venceu.
func (u UserRecord) Expired(now time.Time) bool {
	return u.MustChange && u.ExpiresAt != nil && !now.Before(*u.ExpiresAt)
}

// FailureResult é o estado depois de registrar uma falha.
type FailureResult struct {
	JustLocked bool
}

// UserStore é o acesso a usuários usado pela autenticação.
type UserStore interface {
	ByEmail(ctx context.Context, email string) (UserRecord, bool, error)
	ByID(ctx context.Context, id int64) (UserRecord, bool, error)
	BreakGlass(ctx context.Context) (UserRecord, bool, error)
	GroupNames(ctx context.Context, userID int64) ([]string, error)
	RecordFailure(ctx context.Context, userID int64, now time.Time) (FailureResult, error)
	ResetFailures(ctx context.Context, userID int64) error
	// ReplacePassword troca a senha do root ou do usuário local e encerra as sessões da conta.
	// Devolve false se a senha atual não for mais oldHash.
	ReplacePassword(ctx context.Context, userID int64, oldHash, newHash string) (bool, error)
	MFAStore
}

// CodeMatch confere o código contra o segredo cifrado e o último intervalo usado.
type CodeMatch func(enc []byte, last int64) (step int64, ok bool)

// CodeResult é o fim de uma conferência de código.
type CodeResult struct {
	OK         bool
	Locked     bool // a conta já estava bloqueada: nada foi conferido
	JustLocked bool
}

// MFAStore guarda o segredo do aplicativo autenticador. O segredo chega e sai sempre cifrado.
type MFAStore interface {
	// PendingMFA devolve o cadastro ainda não confirmado; nil se não houver.
	PendingMFA(ctx context.Context, userID int64) ([]byte, error)
	// PutMFA grava um cadastro novo no lugar de old (nil = nenhum). Nunca troca um cadastro confirmado.
	PutMFA(ctx context.Context, userID int64, old, enc []byte) error
	// ConfirmMFA conclui o cadastro de enc e encerra as sessões da conta. Devolve false se ele mudou no meio.
	ConfirmMFA(ctx context.Context, userID int64, enc []byte, step int64) (bool, error)
	// CheckCode confere um código por vez: bloqueio, contador e último intervalo na mesma transação.
	CheckCode(ctx context.Context, userID int64, now time.Time, match CodeMatch) (CodeResult, error)
}
