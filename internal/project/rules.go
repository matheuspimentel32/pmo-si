package project

import (
	"errors"

	"pmo-si/internal/identity"
)

// Status do projeto (spec §4; texto igual ao CHECK da migração 0025).
const (
	StatusDraft      = "draft"
	StatusPending    = "pending_approval"
	StatusInProgress = "in_progress"
	StatusPaused     = "paused"
	StatusBlocked    = "blocked"
	StatusAcceptance = "pending_acceptance" // entrega enviada, aguardando o aceite (F14)
	StatusDone       = "done"
	StatusRejected   = "rejected"
	StatusCancelled  = "cancelled"
)

// Decision é a decisão do aprovador.
type Decision string

// Decisões aceitas (spec §5).
const (
	Approve Decision = "approve"
	Reject  Decision = "reject"
	Cancel  Decision = "cancel"
	Return  Decision = "return" // devolver para correção (F10): volta a rascunho
)

// target devolve o status depois da decisão; ok = false para decisão desconhecida.
func (d Decision) target() (string, bool) {
	switch d {
	case Approve:
		return StatusInProgress, true
	case Reject:
		return StatusRejected, true
	case Cancel:
		return StatusCancelled, true
	case Return:
		return StatusDraft, true
	}
	return "", false
}

// ValidDecision diz se o texto é uma decisão conhecida.
func ValidDecision(s string) bool {
	_, ok := Decision(s).target()
	return ok
}

// Erros de entrada.
var (
	ErrNotFound = errors.New("project: projeto não encontrado")
	ErrInvalid  = errors.New("project: dados inválidos")
	ErrNoChange = errors.New("project: nada a mudar")
)

// Erros de regra: viram evento de segurança com resultado "denied".
var (
	ErrSoD          = errors.New("project: aprovador não pode ser o solicitante nem o responsável")    // SD1, SD2
	ErrApproverRole = errors.New("project: aprovador precisa estar ativo e ter o papel Aprovador")     // SD3
	ErrOwnerRole    = errors.New("project: responsável precisa estar ativo e ter o papel Responsável") // SD3, D3 = A
	ErrNotApprover  = errors.New("project: só o aprovador indicado ou o substituto decide")            // SD2
	ErrNotRequester = errors.New("project: só o solicitante mexe no rascunho")                         // S5
	ErrStatus       = errors.New("project: o status do projeto não permite esta ação")
	ErrSubstitute   = errors.New("project: substituto inválido") // SD5
	// ErrSelfAssign é o da P5 (identity): indicar a si mesmo como substituto com a opção desligada.
	ErrSelfAssign = identity.ErrSelfAssign
)

// IsDenied diz se o erro é uma recusa por regra.
func IsDenied(err error) bool { return denyReason(err) != "" }

// denyReason é o código curto que vai no detalhe do evento ("" = não é recusa).
func denyReason(err error) string {
	switch {
	case errors.Is(err, ErrSoD):
		return "sod"
	case errors.Is(err, ErrApproverRole):
		return "approver_role"
	case errors.Is(err, ErrOwnerRole):
		return "owner_role"
	case errors.Is(err, ErrNotApprover):
		return "not_approver"
	case errors.Is(err, ErrNotRequester):
		return "not_requester"
	case errors.Is(err, ErrStatus):
		return "status"
	case errors.Is(err, ErrSubstitute):
		return "substitute"
	case errors.Is(err, ErrSelfAssign):
		return "self_assign"
	case errors.Is(err, ErrNotCommenter):
		return "not_commenter"
	case errors.Is(err, ErrNotAuthor):
		return "not_author"
	case errors.Is(err, ErrNotManager):
		return "not_manager"
	case errors.Is(err, ErrNotAssignee):
		return "not_assignee"
	case errors.Is(err, ErrAssigneeRole):
		return "assignee_role"
	case errors.Is(err, ErrNotAccessManager):
		return "not_access_manager"
	case errors.Is(err, ErrNamedPerson):
		return "named_person"
	case errors.Is(err, ErrNotAuthorOfAsk):
		return "not_requested_by"
	case errors.Is(err, ErrRequestPending):
		return "request_pending"
	case errors.Is(err, ErrDuePast):
		return "due_past"
	}
	return ""
}

// Actor é quem faz a ação.
type Actor struct {
	ID         int64
	BreakGlass bool
}

// people são as três pessoas do projeto.
type people struct {
	requester, owner, approver int64
}

// checkPeople aplica a SD1: aprovador ≠ solicitante e ≠ responsável.
// Vale também para o root: ele não pode se indicar (D5) e a regra é sobre o aprovador indicado.
func checkPeople(p people) error {
	if p.approver == p.requester || p.approver == p.owner {
		return ErrSoD
	}
	return nil
}

// draftAccess: só o solicitante (ou o root, D1.1) mexe no rascunho, e só enquanto é rascunho (S5).
func draftAccess(a Actor, requester int64, status string) error {
	if !a.BreakGlass && a.ID != requester {
		return ErrNotRequester
	}
	if status != StatusDraft {
		return ErrStatus
	}
	return nil
}

// decider é o retrato do ator no momento da decisão (rechecado na transação).
type decider struct {
	actor        Actor
	hasApprove   bool // ativo e com project.approve agora
	isSubstitute bool // substituto cadastrado do aprovador indicado
}

// checkDecision aplica a SD2. O root decide o pedido dos outros (exceção D1.1, com marca), nunca o
// próprio: ninguém aprova o projeto que cadastrou ou conduz (F11, D1).
func checkDecision(d decider, p people, status string) error {
	if status != StatusPending {
		return ErrStatus
	}
	if !d.actor.BreakGlass && !d.hasApprove {
		return ErrNotApprover
	}
	if d.actor.ID == p.requester || d.actor.ID == p.owner {
		return ErrSoD
	}
	if d.actor.BreakGlass || d.actor.ID == p.approver || d.isSubstitute {
		return nil
	}
	return ErrNotApprover
}

// --- condução do projeto (funcionalidade 1.3) ----------------------------------

// Op é uma ação de condução do projeto depois da aprovação.
type Op string

// Ações da 1.3 (plano F1.3 §2). OpChangeDue é o pedido de prazo e só entra por RequestDue (F14).
const (
	OpWithdraw    Op = "withdraw" // quem cadastrou retira o pedido aguardando (F10)
	OpPause       Op = "pause"
	OpBlock       Op = "block"
	OpResume      Op = "resume"
	OpAcceptance  Op = "acceptance" // só entra por RequestAcceptance: concluir exige o aceite (F14)
	OpReopen      Op = "reopen"     // concluído volta a Em andamento (F10)
	OpCancel      Op = "cancel"
	OpArchive     Op = "archive"
	OpUnarchive   Op = "unarchive"
	OpChangeDue   Op = "change_due"
	OpChangeOwner Op = "change_owner" // só entra por ChangeOwner
	OpEdit        Op = "edit"         // só entra por Edit (6.1)

	OpChangeApprover Op = "change_approver" // só entra por ChangeApprover (F10)
)

// who diz quem pode fazer a ação.
type who int

const (
	byOwner            who = iota // responsável com project.manage (D1 = A)
	byApprover                    // aprovador indicado ou substituto, com project.approve (D2 = A)
	byOwnerOrApprover             // responsável ou aprovador (troca de responsável)
	byRequester                   // quem cadastrou, com project.create (retirar o pedido)
	byApproverOrAdmin             // aprovador, substituto ou administrador (troca de aprovador)
	byConductorOrAdmin            // responsável, aprovador, substituto ou administrador (reabrir)
	byCloser                      // responsável; para projeto que nunca rodou, também o solicitante (D3 = A)
)

// opRule é a regra de uma ação. to vazio = o status não muda.
type opRule struct {
	from       []string
	to         string
	by         who
	needReason bool // spec §4: pausar, bloquear e cancelar; prazo exige justificativa
	archive    bool // ação de arquivamento
	archived   bool // estado de arquivamento depois da ação
}

var active = []string{StatusInProgress, StatusPaused, StatusBlocked}

// ActiveStatuses são os status de projeto em execução.
var ActiveStatuses = active

// IsActive diz se o projeto está em execução.
func IsActive(status string) bool { return contains(active, status) }

// underway são os projetos ativos e os que aguardam o aceite: continuam nos relatórios e retratos, mas o
// que aguarda o aceite não pode ser alterado.
var underway = append([]string{StatusAcceptance}, active...)

var closed = []string{StatusDone, StatusRejected, StatusCancelled}

var opRules = map[Op]opRule{
	OpWithdraw:    {from: []string{StatusPending}, to: StatusDraft, by: byRequester},
	OpPause:       {from: []string{StatusInProgress}, to: StatusPaused, by: byOwner, needReason: true},
	OpBlock:       {from: []string{StatusInProgress}, to: StatusBlocked, by: byOwner, needReason: true},
	OpResume:      {from: []string{StatusPaused, StatusBlocked}, to: StatusInProgress, by: byOwner},
	OpAcceptance:  {from: []string{StatusInProgress}, to: StatusAcceptance, by: byOwner},
	OpReopen:      {from: []string{StatusDone}, to: StatusInProgress, by: byConductorOrAdmin, needReason: true},
	OpCancel:      {from: active, to: StatusCancelled, by: byApprover, needReason: true},
	OpArchive:     {from: closed, by: byCloser, archive: true, archived: true},
	OpUnarchive:   {from: closed, by: byCloser, archive: true, archived: false},
	OpChangeDue:   {from: active, by: byOwner, needReason: true},
	OpChangeOwner: {from: active, by: byOwnerOrApprover, needReason: true},
	OpEdit:        {from: active, by: byOwner, needReason: true}, // D2 = A da F6

	OpChangeApprover: {from: append([]string{StatusPending}, active...), by: byApproverOrAdmin, needReason: true},
}

// StatusOps são as ações que a tela pode pedir em /projetos/{id}/acao, na ordem dos botões.
var StatusOps = []Op{OpWithdraw, OpPause, OpBlock, OpResume, OpReopen, OpCancel, OpArchive, OpUnarchive}

var statusOpNames = func() (out []string) {
	for _, op := range StatusOps {
		out = append(out, string(op))
	}
	return out
}()

// ValidStatusOp diz se o texto é uma ação aceita por Act.
func ValidStatusOp(s string) bool {
	_, ok := opRules[Op(s)]
	return ok && contains(statusOpNames, s)
}

// ReasonOK confere o motivo da ação: obrigatório ou opcional (S3); se vier, vale a regra de tamanho.
func ReasonOK(op Op, reason string) bool {
	if reason == "" {
		return !opRules[op].needReason
	}
	return ValidReason(reason)
}

// ErrDueChanged: o prazo mudou depois que o usuário abriu a tela (S5).
var ErrDueChanged = errors.New("project: o prazo mudou desde que a tela foi aberta")

// ErrNotManager: o ator não pode conduzir este projeto (D1, D3).
var ErrNotManager = errors.New("project: só o responsável conduz o projeto")

// manager é o retrato do ator para as ações da 1.3 e da 1.4 (rechecado na transação).
type manager struct {
	actor        Actor
	hasManage    bool // ativo e com project.manage agora
	hasCreate    bool // ativo e com project.create agora
	hasApprove   bool // ativo e com project.approve agora
	hasUpdateOwn bool // ativo e com activity.update_own agora (1.4)
	isSubstitute bool // substituto cadastrado do aprovador indicado
	hasAdmin     bool // ativo, com admin.identity.manage agora e podendo abrir o projeto (F10)
}

// state é o que a regra precisa saber do projeto.
type state struct {
	people
	status   string
	archived bool
	executed bool // tem linha de base: chegou a ser aprovado
}

// checkOp aplica a regra da ação: primeiro o status, depois quem pode. O root pode tudo (D1.1, com marca).
func checkOp(op Op, m manager, s state) error {
	rule, ok := opRules[op]
	if !ok {
		return ErrInvalid
	}
	if !contains(rule.from, s.status) || (rule.archive && s.archived == rule.archived) ||
		(!rule.archive && s.archived) {
		return ErrStatus
	}
	if m.actor.BreakGlass {
		return nil
	}
	switch rule.by {
	case byOwner:
		return ownerOnly(m, s)
	case byApprover:
		return approverOnly(m, s)
	case byOwnerOrApprover:
		if ownerOnly(m, s) == nil {
			return nil
		}
		return approverOnly(m, s)
	case byRequester:
		return requesterOnly(m, s)
	case byApproverOrAdmin:
		return approverOrAdmin(m, s)
	case byConductorOrAdmin:
		if m.hasAdmin || ownerOnly(m, s) == nil || approverOnly(m, s) == nil {
			return nil
		}
		return ErrNotManager
	}
	if !s.executed && requesterOnly(m, s) == nil {
		return nil
	}
	return ownerOnly(m, s)
}

func requesterOnly(m manager, s state) error {
	if m.hasCreate && m.actor.ID == s.requester {
		return nil
	}
	return ErrNotRequester
}

func ownerOnly(m manager, s state) error {
	if m.hasManage && m.actor.ID == s.owner {
		return nil
	}
	return ErrNotManager
}

// approverOnly segue a SD2: quem é solicitante ou responsável não decide, mesmo sendo substituto.
func approverOnly(m manager, s state) error {
	if !m.hasApprove {
		return ErrNotApprover
	}
	if m.actor.ID == s.requester || m.actor.ID == s.owner {
		return ErrSoD
	}
	if m.actor.ID == s.approver || m.isSubstitute {
		return nil
	}
	return ErrNotApprover
}

// approverOrAdmin: o administrador entra no lugar do aprovador, mas não no projeto que ele mesmo
// cadastrou ou conduz: escolheria o próprio juiz (F10, D1).
func approverOrAdmin(m manager, s state) error {
	if m.hasAdmin && m.actor.ID != s.requester && m.actor.ID != s.owner {
		return nil
	}
	return approverOnly(m, s)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
