package project

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// Etapas e atividades (funcionalidade 1.4, plano F1.4): tipos, validação e regras puras.

// Status da atividade (spec §6; texto igual ao CHECK da migração 0004).
const (
	ActivityTodo       = "todo"
	ActivityInProgress = "in_progress"
	ActivityBlocked    = "blocked"
	ActivityDone       = "done"
)

// ActivityStatuses são os status aceitos, na ordem da tela.
var ActivityStatuses = []string{ActivityTodo, ActivityInProgress, ActivityBlocked, ActivityDone}

// Limites (S6 e S9). Tamanhos e peso iguais aos CHECK da migração 0004.
const (
	maxStageName  = 100
	maxWeight     = 100
	maxStages     = 50
	maxActivities = 500
)

// Erros das etapas e atividades. ErrNotAssignee e ErrAssigneeRole são recusas por regra.
var (
	ErrNotAssignee    = errors.New("project: só o responsável pela atividade ou pelo projeto muda o status")
	ErrAssigneeRole   = errors.New("project: responsável pela atividade precisa estar ativo e poder atualizar atividades")
	ErrItemChanged    = errors.New("project: a etapa ou atividade mudou desde que a tela foi aberta")
	ErrStageNotEmpty  = errors.New("project: a etapa ainda tem atividades")
	ErrLimit          = errors.New("project: limite de etapas ou atividades atingido")
	ErrOpenActivities = errors.New("project: há atividades abertas; concluir exige motivo")
)

// Stage é uma etapa com as atividades não removidas.
type Stage struct {
	ID         int64
	Name       string
	Position   int
	Version    int
	Activities []Activity
	RemovedAt  *time.Time // só vem preenchido no dossiê (14.4)
}

// Done é quantas atividades da etapa estão concluídas.
func (s Stage) Done() int {
	n := 0
	for _, a := range s.Activities {
		if a.Status == ActivityDone {
			n++
		}
	}
	return n
}

// Activity é uma atividade do projeto.
type Activity struct {
	ID           int64
	StageID      int64
	Title        string
	AssigneeID   int64
	AssigneeName string
	Due          time.Time
	Status       string
	Weight       int
	Version      int
	Reference    string // referência opcional (8.5)
	RemovedAt    *time.Time
}

// Late diz se a atividade venceu sem ser concluída.
func (a Activity) Late(today time.Time) bool {
	return a.Status != ActivityDone && a.Due.Before(today)
}

// Plan são as etapas do projeto, em ordem.
type Plan []Stage

// Count devolve o total de atividades e quantas estão concluídas.
func (p Plan) Count() (total, done int) {
	for _, s := range p {
		total += len(s.Activities)
		done += s.Done()
	}
	return total, done
}

// Stage busca uma etapa do plano.
func (p Plan) Stage(id int64) (Stage, bool) {
	for _, s := range p {
		if s.ID == id {
			return s, true
		}
	}
	return Stage{}, false
}

// Activity busca uma atividade do plano.
func (p Plan) Activity(id int64) (Activity, bool) {
	for _, s := range p {
		for _, a := range s.Activities {
			if a.ID == id {
				return a, true
			}
		}
	}
	return Activity{}, false
}

// ActivityInput é o formulário de atividade.
type ActivityInput struct {
	StageID    int64
	Title      string
	AssigneeID int64
	Due        string // AAAA-MM-DD
	Weight     string // vazio = 1
	Reference  string // opcional
}

// Clean tira espaços das pontas e aplica o peso padrão.
func (in ActivityInput) Clean() ActivityInput {
	in.Title = strings.TrimSpace(in.Title)
	in.Reference = strings.TrimSpace(in.Reference)
	in.Due = strings.TrimSpace(in.Due)
	in.Weight = strings.TrimSpace(in.Weight)
	if in.Weight == "" {
		in.Weight = "1"
	}
	return in
}

// parseWeight lê o peso: inteiro de 1 a 100 (S6).
func parseWeight(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 1 && n <= maxWeight
}

// ValidStageName confere o nome da etapa (S6).
func ValidStageName(s string) bool { return validText(s, 1, maxStageName, false) }

// ValidateActivity confere o formulário. keepDue é o prazo já gravado ("" na criação): ele continua
// aceito mesmo vencido; um prazo novo vai de hoje até 5 anos à frente.
func ValidateActivity(in ActivityInput, keepDue string, now time.Time) FieldErrors {
	errs := FieldErrors{}
	if in.StageID <= 0 {
		errs["stage_id"] = "activity.err.stage"
	}
	if !validText(in.Title, 1, maxTitle, false) {
		errs["title"] = "project.err.title"
	}
	if in.AssigneeID <= 0 {
		errs["assignee_id"] = "project.err.owner"
	}
	if !validDue(in.Due, now) && (keepDue == "" || in.Due != keepDue) {
		errs["due"] = "project.err.due"
	}
	if _, ok := parseWeight(in.Weight); !ok {
		errs["weight"] = "activity.err.weight"
	}
	if _, ok := CleanReference(in.Reference); !ok {
		errs["reference"] = "reference.err.text"
	}
	return errs
}

// ActivityReasonOK confere o motivo: obrigatório ao bloquear, opcional nos outros (S5).
func ActivityReasonOK(status, reason string) bool {
	if reason == "" {
		return status != ActivityBlocked
	}
	return ValidReason(reason)
}

// checkPlan: quem monta etapas e atividades. No rascunho, quem cadastrou o projeto; aguardando
// aprovação, ninguém, para o aprovador decidir sobre o que leu; depois, o responsável (F6, D1 = A).
// O root pode nos dois casos em que alguém pode.
func checkPlan(m manager, s state) error {
	if s.status == StatusDraft && !s.archived {
		if !m.actor.BreakGlass && !m.hasCreate {
			return ErrNotRequester
		}
		return draftAccess(m.actor, s.requester, s.status)
	}
	if s.archived || !contains(active, s.status) {
		return ErrStatus
	}
	if m.actor.BreakGlass {
		return nil
	}
	return ownerOnly(m, s)
}

// checkActivityStatus: muda o status o responsável pela atividade ou pelo projeto, e o root (S3),
// só com o projeto em andamento (S4).
func checkActivityStatus(m manager, s state, assignee int64) error {
	if s.archived || s.status != StatusInProgress {
		return ErrStatus
	}
	if m.actor.BreakGlass || ownerOnly(m, s) == nil || (m.hasUpdateOwn && m.actor.ID == assignee) {
		return nil
	}
	return ErrNotAssignee
}

// PlanRights diz o que a tela mostra ao ator. A gravação confere de novo na transação.
type PlanRights struct {
	Edit bool // montar etapas e atividades
	Deps bool // cadastrar dependências: só depois da aprovação
	m    manager
	s    state
}

// NewPlanRights monta os direitos direto; usado pelos testes da web.
func NewPlanRights(a Actor, p Project, manage, updateOwn bool) PlanRights {
	return planRights(manager{actor: a, hasManage: manage, hasCreate: manage, hasUpdateOwn: updateOwn}, p.state())
}

func planRights(m manager, s state) PlanRights {
	edit := checkPlan(m, s) == nil
	return PlanRights{Edit: edit, Deps: edit && s.status != StatusDraft, m: m, s: s}
}

// CanStatus diz se o ator pode mudar o status da atividade.
func (r PlanRights) CanStatus(a Activity) bool {
	return checkActivityStatus(r.m, r.s, a.AssigneeID) == nil
}
