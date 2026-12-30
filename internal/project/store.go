package project

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"pmo-si/internal/audit"
	"pmo-si/internal/identity"
)

// Tipos de evento (plano F1.2 §4). Só os de securityOnSuccess gravam evento quando dão certo;
// os demais só aparecem no log de segurança como recusa ("denied").
const (
	EvCreate           = "project.create"
	EvUpdate           = "project.update"
	EvSubmit           = "project.submit"
	EvCancelDraft      = "project.cancel_draft"
	EvApprove          = "project.approve"
	EvReject           = "project.reject"
	EvCancel           = "project.cancel"
	EvReturn           = "project.return"
	EvWithdraw         = "project.withdraw"
	EvReopen           = "project.reopen"
	EvSubstituteSet    = "identity.substitute.set"
	EvSubstituteRemove = "identity.substitute.remove"
	// EvChangeDue é a troca direta do prazo, que a F14 substituiu por pedido: hoje só aparece recusada.
	EvChangeDue = "project.change_due"
	// EvBreakGlass marca o uso do root numa ação da 1.3 (plano F1.3 §5).
	EvBreakGlass = "project.break_glass"
)

// opEvent é o tipo de evento da ação da 1.3 (só vira evento quando recusada ou feita pelo root).
func opEvent(op Op) string { return "project." + string(op) }

var securityOnSuccess = map[string]bool{
	EvApprove: true, EvReject: true, EvCancel: true, EvSubstituteSet: true, EvSubstituteRemove: true,
	EvChangeOwner: true, EvReturn: true, EvWithdraw: true, EvChangeApprover: true, EvReopen: true,
}

// Ações do histórico do projeto.
const (
	ActCreate      = "create"
	ActUpdate      = "update"
	ActSubmit      = "submit"
	ActCancelDraft = "cancel_draft"
	ActApprove     = "approve"
	ActReject      = "reject"
	ActCancel      = "cancel"
	ActReturn      = "return"
	ActSeed        = "seed"
)

var decisionEvent = map[Decision]string{Approve: EvApprove, Reject: EvReject, Cancel: EvCancel, Return: EvReturn}

// Person é um usuário numa lista de escolha.
type Person struct {
	ID   int64
	Name string
}

// Project é a leitura de um projeto, com os nomes das pessoas.
type Project struct {
	ID            int64
	Title         string
	Objective     string
	RequesterID   int64
	RequesterName string
	OwnerID       int64
	OwnerName     string
	ApproverID    int64
	ApproverName  string
	Due           time.Time
	Baseline      *time.Time
	Status        string
	Archived      bool
	CreatedAt     time.Time
	Reference     string // referência opcional (8.5)
	Risk          Risk   // respostas de risco (7.4); vazio = não informado
	Restricted    bool   // só participantes e quem foi adicionado (8.3)
}

// Slip é quanto o prazo escorregou, em dias: prazo atual − linha de base (D4 = A).
// Negativo = prazo antecipado (S9). Sem linha de base, 0.
func (p Project) Slip() int {
	if p.Baseline == nil {
		return 0
	}
	return int(math.Round(p.Due.Sub(*p.Baseline).Hours() / 24))
}

func (p Project) state() state {
	return state{people: people{p.RequesterID, p.OwnerID, p.ApproverID}, status: p.Status,
		archived: p.Archived, executed: p.Baseline != nil}
}

// Pending é um pedido na tela Aprovações.
type Pending struct {
	Project
	AsSubstitute bool
}

// HistoryEntry é uma linha do histórico do projeto.
type HistoryEntry struct {
	At         time.Time
	ActorName  string
	BreakGlass bool
	Action     string
	From       string
	To         string
	Reason     string
	Substitute bool
	DueFrom    time.Time // mudança de prazo: zero quando não é
	DueTo      time.Time
	// Etapas e atividades (1.4).
	Item       string // nome da etapa ou título da atividade no momento da mudança
	ItemFrom   string // status da atividade: antes e depois
	ItemTo     string
	Changes    []Change     // outros campos que mudaram
	Texts      []TextChange // textos antes e depois da edição (6.1)
	OpenAtDone string       // atividades abertas quando o projeto foi concluído ("" = nenhuma)
	ActivityID int64        // atividade afetada (0 = nenhuma); junta a justificativa à atividade no dossiê
}

// Change é um campo que mudou. Field é o final da chave do dicionário (history.field.*); From pode ser vazio.
// Coded: From e To são códigos do dicionário (access.value.*), não texto.
type Change struct {
	Field, From, To string
	Coded           bool
}

// SubstituteRow é um aprovador e o substituto atual dele (se houver).
type SubstituteRow struct {
	ApproverID     int64
	ApproverName   string
	SubstituteID   int64 // 0 = sem substituto
	SubstituteName string
	SubstituteOK   bool // substituto ativo e com o papel Aprovador agora (S14)
	ApproverOK     bool // o próprio aprovador está ativo e com o papel agora
	CanSet         bool // aceita substituto (SD5); se falso, a tela só deixa remover
	Stuck          int  // pedidos deste aprovador que ninguém pode decidir agora
}

// Store grava no PostgreSQL. SQL sempre parametrizado.
type Store struct {
	Pool    *pgxpool.Pool
	Logger  *slog.Logger
	Now     func() time.Time
	Scanner Scanner // antivírus (14.5); nil = nenhum arquivo é aceito
}

func (s Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// --- leitura -----------------------------------------------------------------

// hasPermSQL: usuário ativo, fora do break glass, com a permissão pela cadeia grupo → papel.
// Os apelidos internos (perm_*) não podem repetir os da consulta de fora: o de dentro venceria e a
// condição seria sempre verdadeira.
const hasPermSQL = `EXISTS (SELECT 1 FROM pmo.users perm_u
	JOIN pmo.user_groups perm_ug      ON perm_ug.user_id = perm_u.id
	JOIN pmo.group_roles perm_gr      ON perm_gr.group_id = perm_ug.group_id
	JOIN pmo.role_permissions perm_rp ON perm_rp.role_id = perm_gr.role_id
	WHERE perm_u.id = %s AND perm_u.active AND NOT perm_u.is_break_glass AND perm_rp.permission_code = %s)`

// hasPerm monta a condição. Só recebe trechos fixos do código (coluna ou $n), nunca entrada da tela.
func hasPerm(userExpr, permExpr string) string {
	return fmt.Sprintf(hasPermSQL, userExpr, permExpr)
}

// HasPerm é a condição de permissão para outros pacotes. Também só aceita trechos fixos do código.
func HasPerm(userExpr, permExpr string) string { return hasPerm(userExpr, permExpr) }

// CanDecide é a condição SQL da SD2: a pessoa u pode decidir o pedido p agora, como aprovadora
// indicada ou substituta. Só para leitura (alertas e avisos); a decisão passa por checkDecision.
var CanDecide = `(u.id = p.approver_user_id OR EXISTS (SELECT 1 FROM pmo.approver_substitutes sb
		WHERE sb.approver_user_id = p.approver_user_id AND sb.substitute_user_id = u.id))
	AND u.id NOT IN (p.requester_user_id, p.owner_user_id) AND ` + hasPerm("u.id", "'project.approve'")

// Stuck é a condição SQL do pedido p que ninguém pode decidir agora (plano F4.3).
var Stuck = `p.status = 'pending_approval' AND NOT EXISTS (SELECT 1 FROM pmo.users u WHERE ` + CanDecide + `)`

// people lista usuários ativos com a permissão (D3 = A, D5 = A: o root não aparece).
func (s Store) people(ctx context.Context, perm string) ([]Person, error) {
	rows, err := s.Pool.Query(ctx, `SELECT p.id, p.display_name FROM pmo.users p
		WHERE `+hasPerm("p.id", "$1")+` ORDER BY lower(p.display_name)`, perm)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Person, error) {
		var p Person
		err := row.Scan(&p.ID, &p.Name)
		return p, err
	})
}

// Owners lista quem pode ser responsável (project.manage).
func (s Store) Owners(ctx context.Context) ([]Person, error) { return s.people(ctx, "project.manage") }

// Approvers lista quem pode ser aprovador ou substituto (project.approve).
func (s Store) Approvers(ctx context.Context) ([]Person, error) {
	return s.people(ctx, "project.approve")
}

const projectSelect = `SELECT p.id, p.title, p.objective, p.requester_user_id, rq.display_name,
	p.owner_user_id, ow.display_name, p.approver_user_id, ap.display_name,
	p.due_date, p.baseline_due_date, p.status, p.archived, p.created_at, coalesce(p.reference, ''),
	p.risk_data, p.risk_vendor, p.risk_access, p.restricted
	FROM pmo.projects p
	JOIN pmo.users rq ON rq.id = p.requester_user_id
	JOIN pmo.users ow ON ow.id = p.owner_user_id
	JOIN pmo.users ap ON ap.id = p.approver_user_id `

func scanProject(row pgx.Row, p *Project) error {
	var data, vendor, access *bool
	err := row.Scan(&p.ID, &p.Title, &p.Objective, &p.RequesterID, &p.RequesterName,
		&p.OwnerID, &p.OwnerName, &p.ApproverID, &p.ApproverName,
		&p.Due, &p.Baseline, &p.Status, &p.Archived, &p.CreatedAt, &p.Reference, &data, &vendor, &access, &p.Restricted)
	p.Risk = riskFrom(data, vendor, access)
	return err
}

func collectProject(row pgx.CollectableRow) (Project, error) {
	var p Project
	err := scanProject(row, &p)
	return p, err
}

// Get busca um projeto.
func (s Store) Get(ctx context.Context, id int64) (Project, bool, error) {
	var p Project
	err := scanProject(s.Pool.QueryRow(ctx, projectSelect+`WHERE p.id = $1`, id), &p)
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, false, nil
	}
	return p, err == nil, err
}

// Drafts lista os rascunhos do solicitante (S10: sem paginação).
func (s Store) Drafts(ctx context.Context, requesterID int64) ([]Project, error) {
	rows, err := s.Pool.Query(ctx, projectSelect+`WHERE p.requester_user_id = $1 AND p.status = 'draft'
		ORDER BY p.created_at DESC`, requesterID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, collectProject)
}

// Pending lista os pedidos que o ator pode decidir: como aprovador indicado ou como substituto,
// fora os projetos em que ele é solicitante ou responsável (SD2). O root vê todos os dos outros.
func (s Store) Pending(ctx context.Context, a Actor) ([]Pending, error) {
	sql := projectSelect + `WHERE p.status = 'pending_approval'
		AND p.requester_user_id <> $1 AND p.owner_user_id <> $1
		AND ($2 OR p.approver_user_id = $1 OR EXISTS (SELECT 1 FROM pmo.approver_substitutes sb
		     WHERE sb.approver_user_id = p.approver_user_id AND sb.substitute_user_id = $1))
		ORDER BY p.due_date, p.id`
	rows, err := s.Pool.Query(ctx, sql, a.ID, a.BreakGlass)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Pending, error) {
		var pd Pending
		err := scanProject(row, &pd.Project)
		pd.AsSubstitute = !a.BreakGlass && pd.ApproverID != a.ID
		return pd, err
	})
}

// History lista o histórico do projeto, do mais antigo ao mais novo. O nome de item de projeto que
// viewer não pode abrir não aparece (S4 do plano F8).
func (s Store) History(ctx context.Context, viewer Actor, projectID int64) ([]HistoryEntry, error) {
	rows, err := s.Pool.Query(ctx, `SELECT h.occurred_at, u.display_name, h.break_glass, h.action,
		coalesce(h.from_status, ''), coalesce(h.to_status, ''), coalesce(h.reason, ''),
		coalesce(h.detail->>'as_substitute', '') = 'true',
		h.detail, coalesce(uf.display_name, ''), coalesce(ut.display_name, ''),
		coalesce(au.display_name, ag.name, ''), coalesce(rb.display_name, ''), coalesce(nm.display_name, ''), dp.id IS NOT NULL AND NOT `+Visible("dp", "$2::bigint", "$3::boolean")+`, h.id
		FROM pmo.project_history h JOIN pmo.users u ON u.id = h.actor_user_id
		LEFT JOIN pmo.users uf ON uf.id = coalesce(h.detail->>'from_assignee_id', h.detail->>'from_approver_id')::bigint
		LEFT JOIN pmo.users ut ON ut.id = coalesce(h.detail->>'to_assignee_id', h.detail->>'to_approver_id')::bigint
		LEFT JOIN pmo.users au ON au.id = (h.detail->>'access_user_id')::bigint
		LEFT JOIN pmo.users rb ON rb.id = (h.detail->>'requested_by')::bigint
		LEFT JOIN pmo.users nm ON nm.id = (h.detail->>'named_id')::bigint
		LEFT JOIN pmo.groups ag ON ag.id = (h.detail->>'access_group_id')::bigint
		LEFT JOIN pmo.dependencies d ON d.id = (h.detail->>'dependency_id')::bigint
		LEFT JOIN pmo.activities da ON da.id = d.blocking_activity_id
		LEFT JOIN pmo.projects dp ON dp.id = coalesce(d.blocking_project_id, da.project_id)
		WHERE h.project_id = $1 ORDER BY h.occurred_at, h.id`, projectID, viewer.ID, viewer.BreakGlass)
	if err != nil {
		return nil, err
	}
	index := map[int64]int{}
	n := 0
	hist, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (HistoryEntry, error) {
		var h HistoryEntry
		var id int64
		var detail map[string]string
		var names historyNames
		err := row.Scan(&h.At, &h.ActorName, &h.BreakGlass, &h.Action, &h.From, &h.To, &h.Reason, &h.Substitute,
			&detail, &names.from, &names.to, &names.access, &names.requestedBy, &names.named, &names.hideDep, &id)
		h.fill(detail, names)
		index[id] = n
		n++
		return h, err
	})
	if err != nil {
		return nil, err
	}
	rows, err = s.Pool.Query(ctx, `SELECT c.history_id, c.field, c.old_text, c.new_text, c.old_na, c.new_na
		FROM pmo.project_text_changes c JOIN pmo.project_history h ON h.id = c.history_id
		WHERE h.project_id = $1 ORDER BY c.history_id, c.field`, projectID)
	if err != nil {
		return nil, err
	}
	var id int64
	var c TextChange
	_, err = pgx.ForEachRow(rows, []any{&id, &c.Field, &c.Old, &c.New, &c.OldNA, &c.NewNA}, func() error {
		if i, ok := index[id]; ok {
			hist[i].Texts = append(hist[i].Texts, c)
		}
		return nil
	})
	return hist, err
}

// historyNames são os nomes do cadastro atual; hideDep esconde o item de projeto que a pessoa não pode abrir.
type historyNames struct {
	from, to, access   string
	requestedBy, named string // pedidos da F14
	hideDep            bool
}

// fill lê o detalhe do histórico. Os nomes das pessoas vêm do cadastro atual, não do histórico.
func (h *HistoryEntry) fill(d map[string]string, names historyNames) {
	dep := Change{Field: "dependency", To: d["to_dependency"]}
	if names.hideDep {
		dep.To, dep.Coded = "hidden", true
	}
	person := "assignee"
	if d["to_approver_id"] != "" {
		person = "approver"
	}
	h.DueFrom, _ = ParseDue(d["from_due"])
	h.DueTo, _ = ParseDue(d["to_due"])
	h.Item, h.OpenAtDone = d["item"], d["open_activities"]
	h.ActivityID, _ = strconv.ParseInt(d["activity_id"], 10, 64)
	h.ItemFrom, h.ItemTo = d["from_activity_status"], d["to_activity_status"]
	for _, c := range []Change{
		{Field: "title", From: d["from_title"], To: d["to_title"]},
		{Field: person, From: names.from, To: names.to},
		{Field: "stage", From: d["from_stage"], To: d["to_stage"]},
		{Field: "weight", From: d["from_weight"], To: d["to_weight"]},
		dep,
		{Field: "reference", From: d["from_reference"], To: d["to_reference"]},
		{Field: "reference", From: d["from_jira"], To: d["to_jira"]}, // linhas de antes da 0021
		{Field: "source", To: d["from_project_id"]},                  // número do projeto copiado (F10)
		{Field: "evidence", To: d["to_evidence"]},
		{Field: "dep_reason", To: d["dep_reason"]},
		{Field: "access", To: names.access},
		{Field: "requested_by", To: names.requestedBy},
		{Field: "named", To: names.named},
		{Field: "level", From: d["from_level"], To: d["to_level"], Coded: true},
		{Field: "visibility", To: d["to_visibility"], Coded: true},
	} {
		if c.To == "" && c.From != "" {
			c.To = "—" // valor retirado
		}
		if c.To != "" {
			h.Changes = append(h.Changes, c)
		}
	}
}

// Returned devolve a última devolução do rascunho que ainda não foi reenviado (nil = não foi devolvido).
func Returned(hist []HistoryEntry) *HistoryEntry {
	for i := len(hist) - 1; i >= 0; i-- {
		switch hist[i].Action {
		case ActReturn:
			return &hist[i]
		case ActSubmit:
			return nil
		}
	}
	return nil
}

// canHaveSubstitute é a SD5 (ajuste do plano F4.3 §5): aceita substituto quem pode aprovar agora ou é o
// aprovador indicado num pedido aguardando, para o administrador destravar o pedido de quem perdeu o acesso.
func canHaveSubstitute(userExpr string) string {
	return `(` + hasPerm(userExpr, "'project.approve'") + ` OR EXISTS (SELECT 1 FROM pmo.projects subst_p
		WHERE subst_p.approver_user_id = ` + userExpr + ` AND subst_p.status = 'pending_approval'))`
}

// Substitutes lista cada aprovador com o substituto atual. Quem perdeu o acesso aparece enquanto tiver
// pedido aguardando ou substituto cadastrado, para o administrador poder remover.
func (s Store) Substitutes(ctx context.Context) ([]SubstituteRow, error) {
	rows, err := s.Pool.Query(ctx, `SELECT a.id, a.display_name, coalesce(sb.substitute_user_id, 0),
		coalesce(su.display_name, ''), coalesce(`+hasPerm("sb.substitute_user_id", "'project.approve'")+`, false),
		`+hasPerm("a.id", "'project.approve'")+`, `+canHaveSubstitute("a.id")+`,
		(SELECT count(*) FROM pmo.projects p WHERE p.approver_user_id = a.id AND `+Stuck+`)
		FROM pmo.users a
		LEFT JOIN pmo.approver_substitutes sb ON sb.approver_user_id = a.id
		LEFT JOIN pmo.users su ON su.id = sb.substitute_user_id
		WHERE sb.approver_user_id IS NOT NULL OR `+canHaveSubstitute("a.id")+`
		ORDER BY lower(a.display_name)`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (SubstituteRow, error) {
		var r SubstituteRow
		err := row.Scan(&r.ApproverID, &r.ApproverName, &r.SubstituteID, &r.SubstituteName, &r.SubstituteOK,
			&r.ApproverOK, &r.CanSet, &r.Stuck)
		return r, err
	})
}

// --- gravação: rascunho e envio ------------------------------------------------

// Create cadastra o projeto como rascunho; o envio vem depois, com as atividades (F11, 11.4).
// O solicitante é o ator (S1).
func (s Store) Create(ctx context.Context, a Actor, in Input) (int64, error) {
	in = in.Clean()
	if len(Validate(in, s.now())) > 0 {
		return 0, ErrInvalid
	}
	var id int64
	d := map[string]string{"status": StatusDraft}
	err := s.run(ctx, a, EvCreate, d, func(tx pgx.Tx) error {
		var err error
		if id, err = insertProject(ctx, tx, a, in); err != nil {
			return err
		}
		d["project_id"] = strconv.FormatInt(id, 10)
		if err := addHistory(ctx, tx, a, id, ActCreate, "", StatusDraft, "", nil); err != nil {
			return err
		}
		return s.draftVisibility(ctx, tx, a, id, in.Restricted)
	})
	return id, err
}

// insertProject confere as pessoas escolhidas e grava o rascunho do ator, com risco e detalhes.
func insertProject(ctx context.Context, tx pgx.Tx, a Actor, in Input) (int64, error) {
	if err := checkChosen(ctx, tx, people{a.ID, in.OwnerID, in.ApproverID}); err != nil {
		return 0, err
	}
	due, _ := ParseDue(in.Due)
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO pmo.projects
		(title, objective, requester_user_id, owner_user_id, approver_user_id, due_date, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
		in.Title, in.Objective, a.ID, in.OwnerID, in.ApproverID, due, StatusDraft).Scan(&id); err != nil {
		return 0, err
	}
	if err := saveRisk(ctx, tx, id, in.Risk); err != nil {
		return 0, err
	}
	return id, saveDetails(ctx, tx, id, in.Details)
}

// UpdateDraft troca os campos do rascunho e, se submit, envia para aprovação.
func (s Store) UpdateDraft(ctx context.Context, a Actor, id int64, in Input, submit bool) error {
	in = in.Clean()
	if len(Validate(in, s.now())) > 0 {
		return ErrInvalid
	}
	due, _ := ParseDue(in.Due)
	d := map[string]string{"project_id": strconv.FormatInt(id, 10)}
	return s.run(ctx, a, EvUpdate, d, func(tx pgx.Tx) error {
		cur, err := lockProject(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := draftAccess(a, cur.requester, cur.status); err != nil {
			return err
		}
		if err := checkChosen(ctx, tx, people{cur.requester, in.OwnerID, in.ApproverID}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.projects SET title = $2, objective = $3, owner_user_id = $4,
			approver_user_id = $5, due_date = $6, updated_at = now() WHERE id = $1`,
			id, in.Title, in.Objective, in.OwnerID, in.ApproverID, due); err != nil {
			return err
		}
		if err := saveRisk(ctx, tx, id, in.Risk); err != nil {
			return err
		}
		if err := saveDetails(ctx, tx, id, in.Details); err != nil {
			return err
		}
		if err := addHistory(ctx, tx, a, id, ActUpdate, StatusDraft, StatusDraft, "", nil); err != nil {
			return err
		}
		if err := s.draftVisibility(ctx, tx, a, id, in.Restricted); err != nil {
			return err
		}
		if submit {
			if err := readyToSubmit(ctx, tx, id); err != nil {
				return err
			}
			return setStatus(ctx, tx, a, id, StatusDraft, StatusPending, ActSubmit, "", nil)
		}
		return nil
	})
}

// Submit envia o rascunho para aprovação, conferindo as pessoas de novo (SD3).
func (s Store) Submit(ctx context.Context, a Actor, id int64) error {
	d := map[string]string{"project_id": strconv.FormatInt(id, 10)}
	return s.run(ctx, a, EvSubmit, d, func(tx pgx.Tx) error {
		cur, err := lockProject(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := draftAccess(a, cur.requester, cur.status); err != nil {
			return err
		}
		if err := checkChosen(ctx, tx, cur.people); err != nil {
			return err
		}
		if err := readyToSubmit(ctx, tx, id); err != nil {
			return err
		}
		return setStatus(ctx, tx, a, id, StatusDraft, StatusPending, ActSubmit, "", nil)
	})
}

// CancelDraft cancela o rascunho, com motivo (nada é apagado).
func (s Store) CancelDraft(ctx context.Context, a Actor, id int64, reason string) error {
	reason = CleanReason(reason)
	if !ValidReason(reason) {
		return ErrInvalid
	}
	d := map[string]string{"project_id": strconv.FormatInt(id, 10)}
	return s.run(ctx, a, EvCancelDraft, d, func(tx pgx.Tx) error {
		cur, err := lockProject(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := draftAccess(a, cur.requester, cur.status); err != nil {
			return err
		}
		return setStatus(ctx, tx, a, id, StatusDraft, StatusCancelled, ActCancelDraft, reason, nil)
	})
}

// --- gravação: decisão -------------------------------------------------------

// Decide aprova, reprova, cancela ou devolve um pedido para correção, sempre com motivo (spec §5, S6).
// Ao aprovar, o prazo final vira a linha de base.
func (s Store) Decide(ctx context.Context, a Actor, id int64, dec Decision, reason string) error {
	to, ok := dec.target()
	reason = CleanReason(reason)
	if !ok || !ValidReason(reason) {
		return ErrInvalid
	}
	ev := decisionEvent[dec]
	d := map[string]string{"project_id": strconv.FormatInt(id, 10)}
	return s.run(ctx, a, ev, d, func(tx pgx.Tx) error {
		cur, err := lockProject(ctx, tx, id)
		if err != nil {
			return err
		}
		who, err := loadDecider(ctx, tx, a, cur.approver)
		if err != nil {
			return err
		}
		if err := checkDecision(who, cur.people, cur.status); err != nil {
			return err
		}
		asSub := !a.BreakGlass && a.ID != cur.approver
		d["from"], d["to"], d["as_substitute"] = cur.status, to, strconv.FormatBool(asSub)
		var detail map[string]string
		if asSub {
			detail = map[string]string{"as_substitute": "true"}
		}
		return setStatus(ctx, tx, a, id, StatusPending, to, string(dec), reason, detail)
	})
}

// loadDecider tira o retrato do ator na transação: permissão atual e se é substituto do aprovador.
func loadDecider(ctx context.Context, tx pgx.Tx, a Actor, approver int64) (decider, error) {
	d := decider{actor: a}
	if a.BreakGlass {
		return d, nil
	}
	err := tx.QueryRow(ctx, `SELECT `+hasPerm("$1", "'project.approve'")+`,
		EXISTS (SELECT 1 FROM pmo.approver_substitutes WHERE approver_user_id = $2 AND substitute_user_id = $1)`,
		a.ID, approver).Scan(&d.hasApprove, &d.isSubstitute)
	return d, err
}

// --- gravação: substitutos (D1 = A) ------------------------------------------

// SetSubstitute define ou troca o substituto de um aprovador (SD5).
func (s Store) SetSubstitute(ctx context.Context, a Actor, approverID, substituteID int64) error {
	d := map[string]string{"approver_id": strconv.FormatInt(approverID, 10), "to": strconv.FormatInt(substituteID, 10)}
	return s.run(ctx, a, EvSubstituteSet, d, func(tx pgx.Tx) error {
		if approverID == substituteID {
			return ErrSubstitute
		}
		if err := lockPeople(ctx, tx, approverID, substituteID); err != nil {
			return err
		}
		var okA, okS bool
		if err := tx.QueryRow(ctx, `SELECT `+canHaveSubstitute("$1")+`, `+hasPerm("$2", "'project.approve'"),
			approverID, substituteID).Scan(&okA, &okS); err != nil {
			return err
		}
		if !okA || !okS {
			return ErrSubstitute
		}
		// P5 (adendo F1.2): indicar a si mesmo aumenta o próprio acesso (S15).
		if err := identity.SelfAssignRule(ctx, tx, identity.Actor{ID: a.ID, BreakGlass: a.BreakGlass}, substituteID == a.ID); err != nil {
			return err
		}
		var from int64
		err := tx.QueryRow(ctx, `SELECT substitute_user_id FROM pmo.approver_substitutes
			WHERE approver_user_id = $1 FOR UPDATE`, approverID).Scan(&from)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if from == substituteID {
			return ErrNoChange
		}
		if from != 0 {
			d["from"] = strconv.FormatInt(from, 10)
		}
		_, err = tx.Exec(ctx, `INSERT INTO pmo.approver_substitutes (approver_user_id, substitute_user_id, updated_by)
			VALUES ($1, $2, $3)
			ON CONFLICT (approver_user_id) DO UPDATE
			SET substitute_user_id = EXCLUDED.substitute_user_id, updated_at = now(), updated_by = EXCLUDED.updated_by`,
			approverID, substituteID, a.ID)
		return err
	})
}

// RemoveSubstitute tira o substituto de um aprovador. Quem, quando e o antes ficam no evento (G3-S6).
func (s Store) RemoveSubstitute(ctx context.Context, a Actor, approverID int64) error {
	d := map[string]string{"approver_id": strconv.FormatInt(approverID, 10)}
	return s.run(ctx, a, EvSubstituteRemove, d, func(tx pgx.Tx) error {
		var from int64
		err := tx.QueryRow(ctx, `DELETE FROM pmo.approver_substitutes WHERE approver_user_id = $1
			RETURNING substitute_user_id`, approverID).Scan(&from)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoChange
		}
		d["from"] = strconv.FormatInt(from, 10)
		return err
	})
}

// --- apoio ---------------------------------------------------------------------

// current é o projeto travado na transação.
type current struct {
	state
	due time.Time
}

// lockProject trava a linha do projeto até o fim da transação (decisões simultâneas: só uma vence).
func lockProject(ctx context.Context, tx pgx.Tx, id int64) (current, error) {
	var c current
	err := tx.QueryRow(ctx, `SELECT requester_user_id, owner_user_id, approver_user_id, status,
		archived, baseline_due_date IS NOT NULL, due_date
		FROM pmo.projects WHERE id = $1 FOR UPDATE`, id).Scan(&c.requester, &c.owner, &c.approver, &c.status,
		&c.archived, &c.executed, &c.due)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// lockPeople segura o cadastro das pessoas até o fim da transação. Sem isso, alguém excluído entre a
// checagem do papel e a gravação ficaria com o trabalho (F4.2, D1). Vem sempre antes da checagem.
func lockPeople(ctx context.Context, tx pgx.Tx, ids ...int64) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM pmo.users WHERE id = ANY($1) ORDER BY id FOR KEY SHARE`, ids)
	return err
}

// checkChosen aplica a SD1 e a SD3 às pessoas escolhidas no formulário.
func checkChosen(ctx context.Context, tx pgx.Tx, p people) error {
	if err := checkPeople(p); err != nil {
		return err
	}
	if err := lockPeople(ctx, tx, p.owner, p.approver); err != nil {
		return err
	}
	var okOwner, okApprover bool
	if err := tx.QueryRow(ctx, `SELECT `+hasPerm("$1", "'project.manage'")+`, `+hasPerm("$2", "'project.approve'"),
		p.owner, p.approver).Scan(&okOwner, &okApprover); err != nil {
		return err
	}
	if !okOwner {
		return ErrOwnerRole
	}
	if !okApprover {
		return ErrApproverRole
	}
	return nil
}

// setStatus muda o status só se ainda for o esperado, e grava o histórico.
// Ao entrar em andamento pela primeira vez (aprovação), o prazo final vira a linha de base no mesmo
// comando: o CHECK da 0003 não aceita linha de base antes da aprovação nem aprovação sem ela.
func setStatus(ctx context.Context, tx pgx.Tx, a Actor, id int64, from, to, action, reason string, detail map[string]string) error {
	tag, err := tx.Exec(ctx, `UPDATE pmo.projects SET status = $3, updated_at = now(),
		baseline_due_date = CASE WHEN $2 = 'pending_approval' AND $3 = 'in_progress' THEN due_date ELSE baseline_due_date END
		WHERE id = $1 AND status = $2`, id, from, to)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrStatus
	}
	return addHistory(ctx, tx, a, id, action, from, to, reason, detail)
}

// addHistory grava uma linha no histórico imutável.
func addHistory(ctx context.Context, tx pgx.Tx, a Actor, id int64, action, from, to, reason string, detail map[string]string) error {
	if detail == nil {
		detail = map[string]string{}
	}
	_, err := tx.Exec(ctx, `INSERT INTO pmo.project_history
		(project_id, actor_user_id, break_glass, action, from_status, to_status, reason, detail)
		VALUES ($1, $2, $3, $4, nullif($5, ''), nullif($6, ''), nullif($7, ''), $8)`,
		id, a.ID, a.BreakGlass, action, from, to, reason, detail)
	return err
}

// run executa a mudança numa transação. O evento de sucesso (quando é evento de segurança) vai
// na mesma transação; a recusa por regra vira evento "denied" gravado depois do rollback.
func (s Store) run(ctx context.Context, a Actor, ev string, d map[string]string, change func(pgx.Tx) error) error {
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := change(tx); err != nil {
			return err
		}
		if securityOnSuccess[ev] {
			return s.event(ctx, tx, a, ev, audit.Success, d)
		}
		if a.BreakGlass && breakGlassMarked[ev] {
			return s.event(ctx, tx, a, EvBreakGlass, audit.Success, withAction(d, ev))
		}
		return nil
	})
	err = mapPgErr(err)
	switch {
	case err == nil:
		if securityOnSuccess[ev] {
			s.log(a, ev, audit.Success, nil)
		} else if a.BreakGlass && breakGlassMarked[ev] {
			s.log(a, EvBreakGlass, audit.Success, nil)
		}
	case IsDenied(err):
		d["reason"] = denyReason(err)
		if derr := s.event(ctx, s.Pool, a, ev, audit.Denied, d); derr != nil {
			s.log(a, ev, audit.Denied, derr)
			return derr
		}
		s.log(a, ev, audit.Denied, nil)
	}
	return err
}

// event grava o evento de segurança: só ids e códigos, nunca nome, e-mail ou motivo (G3-S5).
func (s Store) event(ctx context.Context, q audit.Execer, a Actor, ev, result string, d map[string]string) error {
	return audit.Insert(ctx, q, audit.Event{ActorID: audit.ID(a.ID), BreakGlass: a.BreakGlass, Type: ev, Result: result, Detail: d})
}

// log espelha o resultado no log do processo (sem dados pessoais).
func (s Store) log(a Actor, ev, result string, err error) {
	if s.Logger == nil {
		return
	}
	attrs := []any{"type", ev, "result", result, "actor_id", a.ID, "break_glass", a.BreakGlass}
	if err != nil {
		s.Logger.Error("project_change_failed", append(attrs, "error", err.Error())...)
		return
	}
	s.Logger.Info("security_event", attrs...)
}

// mapPgErr traduz as barreiras do banco: CHECK de separação de funções, transição recusada e CHECK geral.
func mapPgErr(err error) error {
	var pe *pgconn.PgError
	if !errors.As(err, &pe) {
		return err
	}
	switch {
	case pe.Code == "23514" && pe.ConstraintName == "projects_sod":
		return ErrSoD
	case pe.Code == "23514" && pe.ConstraintName == "":
		return ErrStatus // gatilho de transição
	case pe.Code == "23514", pe.Code == "22001", pe.Code == "23503":
		return ErrInvalid
	}
	return err
}
