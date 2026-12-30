package rbac

import (
	"context"
	"net/http"

	"pmo-si/internal/audit"
)

// Principal é quem está fazendo a requisição.
type Principal struct {
	UserID      int64
	DisplayName string
	BreakGlass  bool
	Local       bool   // entra com senha do sistema e código (F9)
	MustChange  bool   // senha provisória
	Step        string // única tela liberada antes de concluir o acesso, além do sair; vazio = acesso completo
	Perms       Set
}

type ctxKey struct{}

// WithPrincipal coloca o principal no contexto (feito pelo middleware de sessão).
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext devolve o principal, ou nil se ninguém estiver logado.
func FromContext(ctx context.Context) *Principal {
	p, _ := ctx.Value(ctxKey{}).(*Principal)
	return p
}

// Require nega com 403 e registra evento quando falta a permissão.
// A checagem é no servidor; esconder a aba na tela é só conveniência (S13).
func Require(rec audit.Recorder, perm Permission, forbidden http.Handler, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := FromContext(r.Context())
		if p != nil && p.Perms.Has(perm) {
			next.ServeHTTP(w, r)
			return
		}
		var actor *int64
		if p != nil {
			actor = audit.ID(p.UserID)
		}
		_ = rec.Record(r.Context(), audit.Event{
			ActorID: actor, BreakGlass: p != nil && p.BreakGlass, Type: audit.AccessDenied, Result: audit.Denied,
			Detail: map[string]string{"permission": string(perm), "path": r.URL.Path},
		})
		forbidden.ServeHTTP(w, r)
	})
}
