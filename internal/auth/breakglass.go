package auth

import "context"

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

func actorID(found bool, u UserRecord) *int64 {
	if !found {
		return nil
	}
	id := u.ID
	return &id
}
