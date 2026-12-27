package auth

import (
	"context"
	"errors"

	"pmo-si/internal/audit"
)

// Recusas da troca da senha do root.
var (
	ErrSamePassword  = errors.New("a senha nova é igual à atual")
	ErrChangeRefused = errors.New("a conta não é a root ou a senha mudou durante a troca")
)

// BreakGlassEmail é o e-mail reservado da conta root (G3-S5).
const BreakGlassEmail = "root@pmo-si.invalid"

// BreakGlassLogin autentica a conta root, em rota separada.
// Todo uso, com sucesso ou não, vira evento marcado como break glass.
func (a *Authenticator) BreakGlassLogin(ctx context.Context, password string) (UserRecord, error) {
	if !validPassword(password) {
		burnTime(password)
		return UserRecord{}, a.fail(ctx, nil, breakGlassAttempt, "invalid_input")
	}
	u, found, err := a.Users.BreakGlass(ctx)
	if err != nil {
		return UserRecord{}, err
	}
	if err := a.verify(ctx, u, found, password, breakGlassAttempt); err != nil {
		return UserRecord{}, err
	}
	return u, nil
}

// Reauthenticate confere de novo a senha de quem já está logado.
func (a *Authenticator) Reauthenticate(ctx context.Context, userID int64, password string) error {
	at := reauthAttempt
	u, found, err := a.Users.ByID(ctx, userID)
	if err != nil {
		return err
	}
	at.breakGlass = found && u.BreakGlass
	if !validPassword(password) {
		burnTime(password)
		return a.fail(ctx, actorID(found, u), at, "invalid_input")
	}
	return a.verify(ctx, u, found, password, at)
}

// ChangeRootPassword troca a senha do root pela escolhida: a provisória (5.2) ou, quando o root quiser (8.6),
// a definitiva, que exige a senha atual com o mesmo bloqueio do login. Encerra todas as sessões do root;
// quem chama abre uma nova.
func (a *Authenticator) ChangeRootPassword(ctx context.Context, userID int64, current, password string) error {
	u, found, err := a.Users.ByID(ctx, userID)
	if err != nil {
		return err
	}
	if !found || !u.BreakGlass {
		return ErrChangeRefused
	}
	if !u.MustChange {
		if err := a.Reauthenticate(ctx, userID, current); err != nil {
			return err
		}
	}
	if !validPassword(password) || CheckRootPassword(password) != nil {
		return ErrWeakRootPassword
	}
	if CheckPassword(u.PasswordHash, password) {
		return ErrSamePassword
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	changed, err := a.Users.ReplaceRootPassword(ctx, userID, u.PasswordHash, hash)
	if err != nil {
		return err
	}
	if !changed {
		return ErrChangeRefused
	}
	return a.Audit.Record(ctx, audit.Event{ActorID: audit.ID(userID), BreakGlass: true,
		Type: audit.RootPassword, Result: audit.Success})
}

func actorID(found bool, u UserRecord) *int64 {
	if !found {
		return nil
	}
	id := u.ID
	return &id
}
