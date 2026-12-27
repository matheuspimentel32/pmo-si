// Package audit grava eventos de segurança no log imutável (security_events).
//
// Regra: o evento leva só o id interno do ator, nunca e-mail, nome ou senha.
package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Resultados aceitos pelo banco.
const (
	Success = "success"
	Failure = "failure"
	Denied  = "denied"
)

// Tipos de evento desta funcionalidade.
const (
	LoginSuccess    = "auth.login"
	LoginFailure    = "auth.login_failed"
	Lockout         = "auth.lockout"
	PasswordStep    = "auth.password_step" // usuário local: senha certa, falta o código
	CodeRefused     = "auth.mfa_failed"
	MFAEnroll       = "auth.mfa_enroll"
	PasswordChange  = "auth.password_change"
	Logout          = "auth.logout"
	SessionExpired  = "auth.session_expired"
	ReauthEvent     = "auth.reauth"
	BreakGlassLogin = "breakglass.login"
	BreakGlassUse   = "breakglass.request"
	BreakGlassReset = "breakglass.reset"
	AccessDenied    = "access.denied"
	RootPassword    = "breakglass.password_change"
	SeedApplied     = "admin.seed"
	Installed       = "admin.install"
	SSOAttempt      = "auth.sso"
	ReportExport    = "report.export"
	AuditView       = "access.audit_view"
	AuditExport     = "access.audit_export"
	CSRFFailure     = "access.csrf_failed"
	InvalidInput    = "access.invalid_input"
	SystemStart     = "system.start"
	SystemStop      = "system.stop"
	SystemError     = "system.error"
)

const maxDetailBytes = 2000

var typeRe = regexp.MustCompile(`^[a-z]+(\.[a-z_]+)+$`)

// Event é um registro de segurança.
type Event struct {
	ActorID    *int64
	BreakGlass bool
	Type       string
	Result     string
	Detail     map[string]string
}

// Recorder grava eventos.
type Recorder interface {
	Record(ctx context.Context, e Event) error
}

// Validate confere o evento antes de ir ao banco.
func Validate(e Event) ([]byte, error) {
	if !typeRe.MatchString(e.Type) {
		return nil, fmt.Errorf("tipo de evento inválido: %q", e.Type)
	}
	switch e.Result {
	case Success, Failure, Denied:
	default:
		return nil, fmt.Errorf("resultado inválido: %q", e.Result)
	}
	detail := e.Detail
	if detail == nil {
		detail = map[string]string{}
	}
	b, err := json.Marshal(detail)
	if err != nil {
		return nil, err
	}
	if len(b) > maxDetailBytes {
		return nil, errors.New("detalhe do evento grande demais")
	}
	return b, nil
}

// PgRecorder grava no PostgreSQL e espelha no log do processo.
type PgRecorder struct {
	Pool   *pgxpool.Pool
	Logger *slog.Logger
}

// Record grava o evento. Falha de gravação é devolvida a quem chamou.
func (r PgRecorder) Record(ctx context.Context, e Event) error {
	err := Insert(ctx, r.Pool, e)
	r.log(ctx, e, err)
	return err
}

func (r PgRecorder) log(ctx context.Context, e Event, err error) {
	if r.Logger == nil {
		return
	}
	actor := int64(0)
	if e.ActorID != nil {
		actor = *e.ActorID
	}
	attrs := []any{"type", e.Type, "result", e.Result, "actor_id", actor, "break_glass", e.BreakGlass, "request_id", FromContext(ctx).ID}
	if err != nil {
		r.Logger.Error("security_event_write_failed", append(attrs, "error", err.Error())...)
		return
	}
	r.Logger.Info("security_event", attrs...)
}

// ID devolve um ponteiro para o id (atalho para ActorID).
func ID(id int64) *int64 { return &id }
