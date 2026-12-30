package project

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// Pedidos sobre projeto aprovado (plano F14). Quem conduz pede e outra pessoa decide; a regra de quem
// decide é uma só, aqui, e o banco repete a separação de funções (migração 0024).

// Tipos de pedido (texto igual ao CHECK da 0024).
const (
	KindDue        = "due"        // alteração do prazo final
	KindAcceptance = "acceptance" // aceite da entrega
)

// Situações do pedido (texto igual ao CHECK da 0024).
const (
	RequestPending   = "pending"
	RequestApproved  = "approved"
	RequestRefused   = "refused"
	RequestWithdrawn = "withdrawn"
	RequestClosed    = "closed" // encerrado porque o projeto foi cancelado
)

// Eventos dos pedidos. Pedir, retirar e decidir ficam na trilha também quando dão certo.
const (
	EvDueRequest  = "project.due_request"
	EvDueWithdraw = "project.due_withdraw"
	EvDueApprove  = "project.due_approve"
	EvDueRefuse   = "project.due_refuse"

	EvAcceptanceRequest  = "project.acceptance_request"
	EvAcceptanceWithdraw = "project.acceptance_withdraw"
	EvAcceptanceApprove  = "project.acceptance_approve" // aceite: o projeto fica concluído
	EvAcceptanceRefuse   = "project.acceptance_refuse"  // devolução: volta a Em andamento

	// EvComplete é a conclusão direta, que a F14 substituiu pelo aceite: hoje só aparece recusada.
	EvComplete = "project.complete"
)

// ActDueClose é a linha do histórico do pedido encerrado com o cancelamento do projeto.
const ActDueClose = "due_close"

// requestEvents liga o tipo do pedido aos eventos de retirar, aprovar e recusar.
var requestEvents = map[string]struct{ withdraw, approve, refuse string }{
	KindDue:        {EvDueWithdraw, EvDueApprove, EvDueRefuse},
	KindAcceptance: {EvAcceptanceWithdraw, EvAcceptanceApprove, EvAcceptanceRefuse},
}

func init() {
	securityOnSuccess[EvDueRequest], securityOnSuccess[EvAcceptanceRequest] = true, true
	for _, e := range requestEvents {
		securityOnSuccess[e.withdraw], securityOnSuccess[e.approve], securityOnSuccess[e.refuse] = true, true, true
	}
}

// Erros dos pedidos.
var (
	ErrRequestPending = errors.New("project: já há um pedido aguardando decisão")
	ErrDuePast        = errors.New("project: o prazo proposto já passou; só dá para recusar")
	ErrNamedPerson    = errors.New("project: a pessoa indicada não pode decidir este pedido")
	ErrNotAuthorOfAsk = errors.New("project: só quem pediu retira o pedido")
)

// ValidRequestKind diz se o texto é um tipo de pedido.
func ValidRequestKind(s string) bool { _, ok := requestEvents[s]; return ok }

// Request é um pedido, com os nomes das pessoas. Os campos Can* valem para quem está lendo.
type Request struct {
	ID            int64
	Kind          string
	Status        string
	RequesterID   int64
	Requester     string
	RequesterRoot bool
	At            time.Time
	NamedID       int64 // outra pessoa indicada para decidir; 0 = ninguém
	Named         string
	Reason        string
	DueFrom       time.Time // prazo na hora do pedido; zero quando não é pedido de prazo
	DueTo         time.Time
	Open          int // atividades abertas na hora do envio para aceite
	Decider       string
	DeciderRoot   bool
	AsSubstitute  bool
	DecidedAt     *time.Time
	Decision      string // motivo da decisão
	CanDecide     bool
	CanWithdraw   bool
}

// Pending diz se o pedido ainda aguarda decisão.
func (r Request) Pending() bool { return r.Status == RequestPending }

// PendingOf devolve o pedido pendente do tipo (nil = não há).
func PendingOf(list []Request, kind string) *Request {
	for i := range list {
		if list[i].Kind == kind && list[i].Pending() {
			return &list[i]
		}
	}
	return nil
}

// checkRequest é a regra de quem decide um pedido: o aprovador, o substituto ou a pessoa indicada que
// possa abrir o projeto. Nunca quem pediu, quem cadastrou o projeto nem o responsável. Vale também para o root.
func checkRequest(d decider, p people, requestedBy int64, named bool) error {
	if !d.actor.BreakGlass && !d.hasApprove {
		return ErrNotApprover
	}
	if id := d.actor.ID; id == requestedBy || id == p.requester || id == p.owner {
		return ErrSoD
	}
	if d.actor.BreakGlass || d.actor.ID == p.approver || d.isSubstitute || named {
		return nil
	}
	return ErrNotApprover
}

// CanDecideRequest é a mesma regra em SQL, para listas e alertas: a pessoa u decide o pedido r do projeto p.
// A decisão em si passa por checkRequest, na transação. O root fica de fora, como em CanDecide.
var CanDecideRequest = `(u.id = p.approver_user_id OR EXISTS (SELECT 1 FROM pmo.approver_substitutes sb
		WHERE sb.approver_user_id = p.approver_user_id AND sb.substitute_user_id = u.id)
		OR (u.id = r.extra_approver_id AND ` + Visible("p", "u.id", "false") + `))
	AND u.id NOT IN (p.requester_user_id, p.owner_user_id, r.requested_by) AND ` + hasPerm("u.id", "'project.approve'")

// readerDecides estende a regra ao root que está lendo ($1 = pessoa, $2 = é o root).
var readerDecides = `(CASE WHEN $2::boolean THEN u.id NOT IN (p.requester_user_id, p.owner_user_id, r.requested_by)
	ELSE ` + CanDecideRequest + ` END)`

const requestColumns = `r.id, r.kind, r.status, r.requested_by, rb.display_name, r.requested_break_glass, r.requested_at,
	coalesce(r.extra_approver_id, 0), coalesce(ex.display_name, ''), coalesce(r.reason, ''), r.current_due, r.proposed_due,
	coalesce(r.open_activities, 0), coalesce(db.display_name, ''), r.decided_break_glass, r.as_substitute, r.decided_at,
	coalesce(r.decision_reason, ''), r.status = 'pending' AND r.requested_by = u.id`

const requestNames = `
	JOIN pmo.users u ON u.id = $1
	JOIN pmo.users rb ON rb.id = r.requested_by
	LEFT JOIN pmo.users ex ON ex.id = r.extra_approver_id
	LEFT JOIN pmo.users db ON db.id = r.decided_by `

// requestDest são os destinos da leitura, na ordem de requestColumns.
func requestDest(r *Request, from, to **time.Time) []any {
	return []any{&r.ID, &r.Kind, &r.Status, &r.RequesterID, &r.Requester, &r.RequesterRoot, &r.At, &r.NamedID, &r.Named,
		&r.Reason, from, to, &r.Open, &r.Decider, &r.DeciderRoot, &r.AsSubstitute, &r.DecidedAt, &r.Decision, &r.CanWithdraw}
}

func (r *Request) setDues(from, to *time.Time) {
	if from != nil && to != nil {
		r.DueFrom, r.DueTo = *from, *to
	}
}

// Requests lista os pedidos do projeto, do mais antigo ao mais novo, com o que viewer pode fazer.
func (s Store) Requests(ctx context.Context, viewer Actor, projectID int64) ([]Request, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+requestColumns+`, r.status = 'pending' AND `+readerDecides+`
		FROM pmo.project_requests r JOIN pmo.projects p ON p.id = r.project_id`+requestNames+`
		WHERE r.project_id = $3 ORDER BY r.id`, viewer.ID, viewer.BreakGlass, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Request, error) {
		var r Request
		var from, to *time.Time
		err := row.Scan(append(requestDest(&r, &from, &to), &r.CanDecide)...)
		r.setDues(from, to)
		return r, err
	})
}

// PendingRequest é um pedido na tela Aprovações, com o projeto.
type PendingRequest struct {
	Project Project
	Request
	AsNamed   bool           // decide por ter sido indicado no pedido
	AsSub     bool           // decide como substituto do aprovador
	OpenItems []OpenActivity // atividades abertas, no pedido de aceite
}

// OpenActivity é uma atividade não concluída de projeto que aguarda o aceite.
type OpenActivity struct {
	ProjectID int64
	Stage     string
	Title     string
	Assignee  string
	Due       time.Time
	Status    string
}

// openItems lista as atividades abertas dos projetos que aguardam o aceite.
func (s Store) openItems(ctx context.Context, projectIDs []int64) (map[int64][]OpenActivity, error) {
	rows, err := s.Pool.Query(ctx, `SELECT a.project_id, s.name, a.title, u.display_name, a.due_date, a.status
		FROM pmo.activities a JOIN pmo.stages s ON s.id = a.stage_id JOIN pmo.users u ON u.id = a.assignee_user_id
		JOIN pmo.projects p ON p.id = a.project_id
		WHERE a.project_id = ANY($1) AND p.status = 'pending_acceptance' AND a.removed_at IS NULL AND a.status <> 'done'
		ORDER BY a.due_date, a.id`, projectIDs)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[OpenActivity])
	out := map[int64][]OpenActivity{}
	for _, a := range list {
		out[a.ProjectID] = append(out[a.ProjectID], a)
	}
	return out, err
}

// PendingRequests lista os pedidos que o ator pode decidir agora.
func (s Store) PendingRequests(ctx context.Context, a Actor) ([]PendingRequest, error) {
	rows, err := s.Pool.Query(ctx, `SELECT r.project_id, `+requestColumns+`
		FROM pmo.project_requests r JOIN pmo.projects p ON p.id = r.project_id`+requestNames+`
		WHERE r.status = 'pending' AND `+readerDecides+` ORDER BY r.requested_at, r.id`, a.ID, a.BreakGlass)
	if err != nil {
		return nil, err
	}
	var ids []int64
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (PendingRequest, error) {
		var it PendingRequest
		var from, to *time.Time
		var pid int64
		err := row.Scan(append([]any{&pid}, requestDest(&it.Request, &from, &to)...)...)
		it.setDues(from, to)
		it.Project.ID, it.CanDecide = pid, true
		ids = append(ids, pid)
		return it, err
	})
	if err != nil || len(list) == 0 {
		return nil, err
	}
	if rows, err = s.Pool.Query(ctx, projectSelect+`WHERE p.id = ANY($1)`, ids); err != nil {
		return nil, err
	}
	projects, err := pgx.CollectRows(rows, collectProject)
	if err != nil {
		return nil, err
	}
	open, err := s.openItems(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range list {
		it := &list[i]
		if it.Kind == KindAcceptance {
			it.OpenItems = open[it.Project.ID]
		}
		for _, p := range projects {
			if p.ID == it.Project.ID {
				it.Project = p
			}
		}
		if !a.BreakGlass && it.Project.ApproverID != a.ID {
			it.AsNamed = it.NamedID == a.ID
			it.AsSub = !it.AsNamed
		}
	}
	return list, nil
}

// namedSQL: pessoa u que pode ser indicada para decidir o pedido de $1 no projeto p.
var namedSQL = hasPerm("u.id", "'project.approve'") + ` AND ` + Visible("p", "u.id", "false") + `
	AND u.id NOT IN ($1::bigint, p.requester_user_id, p.owner_user_id, p.approver_user_id)`

// NamedChoices lista quem o ator pode indicar, além do aprovador: tem o papel Aprovador, já pode abrir o
// projeto e não é quem pede, quem cadastrou nem o responsável.
func (s Store) NamedChoices(ctx context.Context, a Actor, projectID int64) ([]Person, error) {
	rows, err := s.Pool.Query(ctx, `SELECT u.id, u.display_name FROM pmo.projects p JOIN pmo.users u ON `+namedSQL+`
		WHERE p.id = $2 ORDER BY lower(u.display_name)`, a.ID, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Person])
}

// checkNamed confere a pessoa indicada na transação (0 = ninguém).
func checkNamed(ctx context.Context, tx pgx.Tx, a Actor, projectID, named int64) error {
	if named == 0 {
		return nil
	}
	if err := lockPeople(ctx, tx, named); err != nil {
		return err
	}
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pmo.projects p JOIN pmo.users u ON `+namedSQL+`
		WHERE p.id = $2 AND u.id = $3)`, a.ID, projectID, named).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrNamedPerson
	}
	return nil
}

// noPending recusa quando já há pedido do tipo aguardando. O projeto está travado.
func noPending(ctx context.Context, tx pgx.Tx, projectID int64, kind string) error {
	var has bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pmo.project_requests
		WHERE project_id = $1 AND kind = $2 AND status = 'pending')`, projectID, kind).Scan(&has)
	if err == nil && has {
		return ErrRequestPending
	}
	return err
}

// askDetail é o detalhe comum do histórico e da trilha de um pedido.
func askDetail(requestID, named int64) map[string]string {
	d := map[string]string{"request_id": idText(requestID)}
	if named != 0 {
		d["named_id"] = idText(named)
	}
	return d
}

func merge(into, from map[string]string) {
	for k, v := range from {
		into[k] = v
	}
}

// DueInput é o que a pessoa preenche no pedido de prazo. SeenStatus e SeenDue são o que a tela mostrava.
type DueInput struct {
	SeenStatus, SeenDue string
	Due, Reason         string
	Named               int64
}

// RequestDue pede a alteração do prazo final. O prazo atual continua valendo até a decisão.
func (s Store) RequestDue(ctx context.Context, a Actor, id int64, in DueInput) error {
	in.Reason = CleanReason(in.Reason)
	due, ok := ParseDue(in.Due)
	if !ok || !validDue(in.Due, s.now()) || !ValidReason(in.Reason) || in.Named < 0 {
		return ErrInvalid
	}
	d := map[string]string{"project_id": idText(id)}
	return s.run(ctx, a, EvDueRequest, d, func(tx pgx.Tx) error {
		cur, err := s.lockFor(ctx, tx, a, id, OpChangeDue, in.SeenStatus)
		if err != nil {
			return err
		}
		if cur.due.Format(time.DateOnly) != in.SeenDue {
			return ErrDueChanged
		}
		if cur.due.Equal(due) {
			return ErrNoChange
		}
		if err := noPending(ctx, tx, id, KindDue); err != nil {
			return err
		}
		if err := checkNamed(ctx, tx, a, id, in.Named); err != nil {
			return err
		}
		var rid int64
		if err := tx.QueryRow(ctx, `INSERT INTO pmo.project_requests
			(project_id, kind, requested_by, requested_break_glass, extra_approver_id, reason, current_due, proposed_due)
			VALUES ($1, 'due', $2, $3, nullif($4::bigint, 0), $5, $6, $7) RETURNING id`,
			id, a.ID, a.BreakGlass, in.Named, in.Reason, cur.due, due).Scan(&rid); err != nil {
			return err
		}
		detail := askDetail(rid, in.Named)
		detail["from_due"], detail["to_due"] = in.SeenDue, in.Due
		merge(d, detail)
		return addHistory(ctx, tx, a, id, historyAction(EvDueRequest), cur.status, cur.status, in.Reason, detail)
	})
}

// RequestAcceptance envia a entrega para o aceite. O projeto fica parado em Aguardando aceite até a decisão;
// com atividade aberta, a justificativa é obrigatória.
func (s Store) RequestAcceptance(ctx context.Context, a Actor, id int64, seen, reason string, named int64) error {
	reason = CleanReason(reason)
	if reason != "" && !ValidReason(reason) || named < 0 {
		return ErrInvalid
	}
	d := map[string]string{"project_id": idText(id)}
	return s.run(ctx, a, EvAcceptanceRequest, d, func(tx pgx.Tx) error {
		cur, err := s.lockFor(ctx, tx, a, id, OpAcceptance, seen)
		if err != nil {
			return err
		}
		if err := noPending(ctx, tx, id, KindDue); err != nil {
			return err
		}
		open, err := openActivities(ctx, tx, id)
		if err != nil {
			return err
		}
		if open > 0 && reason == "" {
			return ErrOpenActivities
		}
		if err := checkNamed(ctx, tx, a, id, named); err != nil {
			return err
		}
		var rid int64
		if err := tx.QueryRow(ctx, `INSERT INTO pmo.project_requests
			(project_id, kind, requested_by, requested_break_glass, extra_approver_id, reason, open_activities)
			VALUES ($1, 'acceptance', $2, $3, nullif($4::bigint, 0), nullif($5, ''), $6) RETURNING id`,
			id, a.ID, a.BreakGlass, named, reason, open).Scan(&rid); err != nil {
			return err
		}
		detail := askDetail(rid, named)
		if open > 0 {
			detail["open_activities"] = strconv.Itoa(open)
		}
		merge(d, detail)
		return setStatus(ctx, tx, a, id, cur.status, StatusAcceptance, historyAction(EvAcceptanceRequest), reason, detail)
	})
}

// ask é o pedido travado na transação.
type ask struct {
	id, by, named int64
	from, to      *time.Time
	open          int
}

// lockRequest lê o pedido pendente do projeto, já travado por lockProject.
func lockRequest(ctx context.Context, tx pgx.Tx, projectID, requestID int64, kind string) (ask, error) {
	r := ask{id: requestID}
	var status string
	err := tx.QueryRow(ctx, `SELECT status, requested_by, coalesce(extra_approver_id, 0), current_due, proposed_due, coalesce(open_activities, 0)
		FROM pmo.project_requests WHERE id = $1 AND project_id = $2 AND kind = $3 FOR UPDATE`, requestID, projectID, kind).
		Scan(&status, &r.by, &r.named, &r.from, &r.to, &r.open)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	if err == nil && status != RequestPending {
		return r, ErrStatus
	}
	return r, err
}

func (r ask) detail() map[string]string {
	d := map[string]string{"request_id": idText(r.id)}
	if r.from != nil && r.to != nil {
		d["from_due"], d["to_due"] = r.from.Format(time.DateOnly), r.to.Format(time.DateOnly)
	}
	if r.open > 0 {
		d["open_activities"] = strconv.Itoa(r.open)
	}
	return d
}

// closeRequest grava o fim do pedido. A data é a do banco (gatilho da 0024).
func closeRequest(ctx context.Context, tx pgx.Tx, a Actor, id int64, status, reason string, asSub bool) error {
	_, err := tx.Exec(ctx, `UPDATE pmo.project_requests SET status = $2, decided_by = $3, decided_break_glass = $4,
		as_substitute = $5, decision_reason = nullif($6, ''), decided_at = now() WHERE id = $1`,
		id, status, a.ID, a.BreakGlass, asSub, reason)
	return err
}

// DecideRequest aprova ou recusa o pedido, sempre com motivo.
func (s Store) DecideRequest(ctx context.Context, a Actor, projectID, requestID int64, kind string, approve bool, reason string) error {
	reason = CleanReason(reason)
	evs, ok := requestEvents[kind]
	if !ok || !ValidReason(reason) {
		return ErrInvalid
	}
	ev, status := evs.refuse, RequestRefused
	if approve {
		ev, status = evs.approve, RequestApproved
	}
	d := map[string]string{"project_id": idText(projectID), "request_id": idText(requestID)}
	return s.run(ctx, a, ev, d, func(tx pgx.Tx) error {
		cur, err := lockProject(ctx, tx, projectID)
		if err != nil {
			return err
		}
		r, err := lockRequest(ctx, tx, projectID, requestID, kind)
		if err != nil {
			return err
		}
		asSub, err := decidesRequest(ctx, tx, a, projectID, cur, r)
		if err != nil {
			return err
		}
		if err := closeRequest(ctx, tx, a, r.id, status, reason, asSub); err != nil {
			return err
		}
		detail := r.detail()
		detail["requested_by"] = idText(r.by)
		if asSub {
			detail["as_substitute"] = "true"
		}
		merge(d, detail)
		if kind == KindDue {
			return s.applyDue(ctx, tx, a, projectID, cur, r, ev, approve, reason, detail)
		}
		to := StatusInProgress
		if approve {
			to = StatusDone
		}
		return setStatus(ctx, tx, a, projectID, StatusAcceptance, to, historyAction(ev), reason, detail)
	})
}

// decidesRequest confere na transação se o ator decide o pedido e se decide como substituto.
func decidesRequest(ctx context.Context, tx pgx.Tx, a Actor, projectID int64, cur current, r ask) (asSub bool, err error) {
	who, err := loadDecider(ctx, tx, a, cur.approver)
	if err != nil {
		return false, err
	}
	named := r.named == a.ID
	if named {
		if named, err = canSee(ctx, tx, a, projectID); err != nil {
			return false, err
		}
	}
	if err := checkRequest(who, cur.people, r.by, named); err != nil {
		return false, err
	}
	return a.ID != cur.approver && who.isSubstitute, nil
}

// applyDue muda o prazo quando aprovado e grava o histórico. A linha de base nunca muda.
func (s Store) applyDue(ctx context.Context, tx pgx.Tx, a Actor, projectID int64, cur current, r ask, ev string, approve bool,
	reason string, detail map[string]string) error {
	if !IsActive(cur.status) || cur.archived {
		return ErrStatus
	}
	if approve {
		if r.to.Before(Today(s.now())) {
			return ErrDuePast
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.projects SET due_date = $2, updated_at = now() WHERE id = $1`, projectID, *r.to); err != nil {
			return err
		}
	}
	return addHistory(ctx, tx, a, projectID, historyAction(ev), cur.status, cur.status, reason, detail)
}

// WithdrawRequest retira o pedido pendente. Só quem pediu retira.
func (s Store) WithdrawRequest(ctx context.Context, a Actor, projectID, requestID int64, kind string) error {
	evs, ok := requestEvents[kind]
	if !ok {
		return ErrInvalid
	}
	d := map[string]string{"project_id": idText(projectID), "request_id": idText(requestID)}
	return s.run(ctx, a, evs.withdraw, d, func(tx pgx.Tx) error {
		cur, err := lockProject(ctx, tx, projectID)
		if err != nil {
			return err
		}
		r, err := lockRequest(ctx, tx, projectID, requestID, kind)
		if err != nil {
			return err
		}
		if r.by != a.ID {
			return ErrNotAuthorOfAsk
		}
		if err := closeRequest(ctx, tx, a, r.id, RequestWithdrawn, "", false); err != nil {
			return err
		}
		merge(d, r.detail())
		if kind == KindAcceptance {
			return setStatus(ctx, tx, a, projectID, StatusAcceptance, StatusInProgress, historyAction(evs.withdraw), "", r.detail())
		}
		return addHistory(ctx, tx, a, projectID, historyAction(evs.withdraw), cur.status, cur.status, "", r.detail())
	})
}

// closeDueRequest encerra o pedido de prazo pendente quando o projeto é cancelado.
func closeDueRequest(ctx context.Context, tx pgx.Tx, a Actor, projectID int64, status string) error {
	var rid int64
	err := tx.QueryRow(ctx, `SELECT id FROM pmo.project_requests WHERE project_id = $1 AND kind = 'due' AND status = 'pending'`, projectID).Scan(&rid)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	r, err := lockRequest(ctx, tx, projectID, rid, KindDue)
	if err != nil {
		return err
	}
	if err := closeRequest(ctx, tx, a, rid, RequestClosed, "", false); err != nil {
		return err
	}
	return addHistory(ctx, tx, a, projectID, ActDueClose, status, status, "", r.detail())
}
