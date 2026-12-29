package identity

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

// Papéis do catálogo da migração 0001. A matriz papel → permissão é fixa (D1 = A).
const (
	RoleAdmin    = "admin"
	RoleApprover = "approver"
)

// Roles lista os papéis na ordem da tela.
var Roles = []string{"member", "project_owner", "approver", "reader", "admin"}

// ValidRole diz se o código é do catálogo.
func ValidRole(code string) bool { return slices.Contains(Roles, code) }

// Erros de entrada.
var (
	ErrNotFound  = errors.New("identity: registro não encontrado")
	ErrInvalid   = errors.New("identity: dados inválidos")
	ErrDuplicate = errors.New("identity: já existe registro com esse valor")
	ErrNoChange  = errors.New("identity: nada a mudar")
	ErrNotLocal  = errors.New("identity: a pessoa não entra com senha do sistema")
)

// Erros de regra: viram evento com resultado "denied".
var (
	ErrBreakGlass  = errors.New("identity: a conta root não é editada pela tela")            // P1
	ErrSelfLockout = errors.New("identity: o administrador não pode tirar o próprio acesso") // P4
	ErrLastAdmin   = errors.New("identity: ficaria sem nenhum administrador ativo")          // P3, D5 = A
	ErrSelfAssign  = errors.New("identity: autoatribuição desligada pelo administrador")     // P5, D6
	ErrOpenDuties  = errors.New("identity: a pessoa ainda tem trabalho em aberto")           // F4.2, D1
	ErrSelfUnlock  = errors.New("identity: ninguém desbloqueia a própria conta")             // 12.3, D1
)

// IsDenied diz se o erro é uma recusa por regra.
func IsDenied(err error) bool {
	return errors.Is(err, ErrBreakGlass) || errors.Is(err, ErrSelfLockout) || errors.Is(err, ErrLastAdmin) ||
		errors.Is(err, ErrSelfAssign) || errors.Is(err, ErrOpenDuties) || errors.Is(err, ErrSelfUnlock)
}

// denyReason é o código curto que vai no detalhe do evento.
func denyReason(err error) string {
	switch {
	case errors.Is(err, ErrBreakGlass):
		return "break_glass"
	case errors.Is(err, ErrSelfLockout):
		return "self_lockout"
	case errors.Is(err, ErrLastAdmin):
		return "last_admin"
	case errors.Is(err, ErrSelfAssign):
		return "self_assign"
	case errors.Is(err, ErrOpenDuties):
		return "open_duties"
	case errors.Is(err, ErrSelfUnlock):
		return "self_unlock"
	}
	return "other"
}

// checkGuards aplica P3 e P4 comparando o antes e o depois da mudança.
// Só recusa quando a mudança tira algo que existia (não trava um sistema que já começou sem admin).
func checkGuards(before, after guardState) error {
	if before.actorCanManage && !after.actorCanManage {
		return ErrSelfLockout
	}
	if before.activeAdmins > 0 && after.activeAdmins == 0 {
		return ErrLastAdmin
	}
	return nil
}

// checkSelfAssign aplica a P5: com a opção desligada, ninguém aumenta o próprio acesso.
// O root fica fora (S9). Remover a si mesmo não passa por aqui (S8).
func checkSelfAssign(a Actor, targetsSelf, allowed bool) error {
	if targetsSelf && !allowed && !a.BreakGlass {
		return ErrSelfAssign
	}
	return nil
}

// guardState é o retrato usado por checkGuards.
type guardState struct {
	actorCanManage bool
	activeAdmins   int
}

// JoinIDs escreve ids para o detalhe do evento (ids, nunca nome ou e-mail: S5).
func JoinIDs(ids []int64) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	s := strings.Join(parts, ",")
	if len(s) > 500 {
		s = s[:strings.LastIndex(s[:500], ",")] + ",..."
	}
	return s
}
