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

// Provider autentica por e-mail e senha: SimulatedProvider no teste, NoPasswordProvider com o Entra ID.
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
	MustChange   bool // só o root: precisa trocar a senha antes de qualquer outra coisa (5.2)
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
	// ReplaceRootPassword troca a senha provisória e encerra as sessões do root. Devolve false se a
	// senha atual não for mais oldHash ou se a troca já não for obrigatória.
	ReplaceRootPassword(ctx context.Context, userID int64, oldHash, newHash string) (bool, error)
}
