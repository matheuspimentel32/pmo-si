package audit

import (
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	if _, err := Validate(Event{Type: LoginSuccess, Result: Success}); err != nil {
		t.Fatalf("evento válido recusado: %v", err)
	}
	bad := []Event{
		{Type: "Login", Result: Success},
		{Type: LoginSuccess, Result: "ok"},
		{Type: LoginSuccess, Result: Success, Detail: map[string]string{"x": strings.Repeat("a", 2100)}},
	}
	for _, e := range bad {
		if _, err := Validate(e); err == nil {
			t.Fatalf("evento inválido aceito: %+v", e.Type)
		}
	}
}

func TestEventTypesMatchDatabaseRule(t *testing.T) {
	for _, ty := range []string{LoginSuccess, LoginFailure, Lockout, Logout, SessionExpired,
		ReauthEvent, BreakGlassLogin, BreakGlassUse, BreakGlassReset, AccessDenied, SeedApplied, SSOAttempt} {
		if !typeRe.MatchString(ty) {
			t.Fatalf("tipo %q não passa no CHECK do banco", ty)
		}
	}
}
