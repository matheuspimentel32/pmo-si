package project

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"pmo-si/internal/antivirus"
)

// Etapas e atividades (funcionalidade 1.4): leitura e gravação.
//
// Toda gravação trava o projeto, confere a regra e grava o histórico na mesma transação.
// Etapa e atividade são sempre buscadas junto com o id do projeto: trocar o id na URL não
// alcança item de outro projeto.

// Tipos de evento da 1.4 (só viram evento quando recusados ou feitos pelo root) e ações do histórico.
const (
	EvStageCreate    = "project.stage_create"
	EvStageUpdate    = "project.stage_update"
	EvStageMove      = "project.stage_move"
	EvStageRemove    = "project.stage_remove"
	EvActivityCreate = "project.activity_create"
	EvActivityUpdate = "project.activity_update"
	EvActivityRemove = "project.activity_remove"
	EvActivityStatus = "project.activity_status"
)

var planEvents = []string{EvStageCreate, EvStageUpdate, EvStageMove, EvStageRemove,
	EvActivityCreate, EvActivityUpdate, EvActivityRemove, EvActivityStatus}

func init() {
	for _, ev := range planEvents {
		breakGlassMarked[ev] = true
	}
}

// historyAction é a ação do histórico ligada ao evento.
func historyAction(ev string) string { return strings.TrimPrefix(ev, "project.") }

func idText(id int64) string { return strconv.FormatInt(id, 10) }

// --- leitura -----------------------------------------------------------------

// Plan lê as etapas e atividades não removidas: etapas na ordem, atividades por prazo (S8).
func (s Store) Plan(ctx context.Context, projectID int64) (Plan, error) {
	return s.loadPlan(ctx, projectID, false)
}

// FullPlan devolve também as etapas e as atividades removidas, marcadas com a data, para o dossiê (14.4).
func (s Store) FullPlan(ctx context.Context, projectID int64) (Plan, error) {
	return s.loadPlan(ctx, projectID, true)
}

func (s Store) loadPlan(ctx context.Context, projectID int64, removed bool) (Plan, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, name, position, version, removed_at FROM pmo.stages
		WHERE project_id = $1 AND ($2 OR removed_at IS NULL) ORDER BY removed_at NULLS FIRST, position, id`, projectID, removed)
	if err != nil {
		return nil, err
	}
	plan, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Stage, error) {
		var st Stage
		err := row.Scan(&st.ID, &st.Name, &st.Position, &st.Version, &st.RemovedAt)
		return st, err
	})
	if err != nil {
		return nil, err
	}
	rows, err = s.Pool.Query(ctx, activitySelect+`WHERE a.project_id = $1 AND ($2 OR a.removed_at IS NULL)
		ORDER BY a.removed_at NULLS FIRST, a.due_date, a.id`, projectID, removed)
	if err != nil {
		return nil, err
	}
	acts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Activity, error) {
		var a Activity
		err := scanActivity(row, &a)
		return a, err
	})
	if err != nil {
		return nil, err
	}
	index := map[int64]int{}
	for i, st := range plan {
		index[st.ID] = i
	}
	for _, a := range acts {
		if i, ok := index[a.StageID]; ok {
			plan[i].Activities = append(plan[i].Activities, a)
		}
	}
	return plan, nil
}

const activitySelect = `SELECT a.id, a.stage_id, a.title, a.assignee_user_id, u.display_name,
	a.due_date, a.status, a.weight, a.version, coalesce(a.reference, ''), a.removed_at
	FROM pmo.activities a JOIN pmo.users u ON u.id = a.assignee_user_id `

func scanActivity(row pgx.Row, a *Activity) error {
	return row.Scan(&a.ID, &a.StageID, &a.Title, &a.AssigneeID, &a.AssigneeName,
		&a.Due, &a.Status, &a.Weight, &a.Version, &a.Reference, &a.RemovedAt)
}

// PlanRights diz o que o ator pode fazer agora nas etapas e atividades.
func (s Store) PlanRights(ctx context.Context, a Actor, p Project) (PlanRights, error) {
	m, err := loadManager(ctx, s.Pool, a, p.ApproverID)
	return planRights(m, p.state()), err
}

// Assignees lista quem pode receber atividade (S2: o root não aparece).
func (s Store) Assignees(ctx context.Context) ([]Person, error) {
	return s.people(ctx, "activity.update_own")
}

// --- etapas ------------------------------------------------------------------

// changePlan roda uma mudança do planejamento: trava o projeto e confere quem pode (checkPlan).
func (s Store) changePlan(ctx context.Context, a Actor, projectID int64, ev string,
	change func(tx pgx.Tx, h planHistory) error) error {
	d := map[string]string{"project_id": idText(projectID)}
	return s.run(ctx, a, ev, d, func(tx pgx.Tx) error {
		cur, err := lockProject(ctx, tx, projectID)
		if err != nil {
			return err
		}
		m, err := loadManager(ctx, tx, a, cur.approver)
		if err != nil {
			return err
		}
		if err := checkPlan(m, cur.state); err != nil {
			return err
		}
		return change(tx, planHistory{a, projectID, cur.status, historyAction(ev)})
	})
}

// planHistory grava a linha do histórico de uma mudança de etapa ou atividade.
type planHistory struct {
	actor     Actor
	projectID int64
	status    string // status do projeto (não muda)
	action    string
}

func (h planHistory) add(ctx context.Context, tx pgx.Tx, reason string, detail map[string]string) error {
	return addHistory(ctx, tx, h.actor, h.projectID, h.action, h.status, h.status, reason, detail)
}

// lockStage busca a etapa não removida do projeto. O projeto já está travado.
func lockStage(ctx context.Context, tx pgx.Tx, projectID, id int64) (Stage, error) {
	st := Stage{ID: id}
	err := tx.QueryRow(ctx, `SELECT name, position, version FROM pmo.stages
		WHERE id = $1 AND project_id = $2 AND removed_at IS NULL FOR UPDATE`, id, projectID).
		Scan(&st.Name, &st.Position, &st.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, ErrNotFound
	}
	return st, err
}

// seenStage busca a etapa e recusa se ela mudou desde que a tela foi aberta.
func seenStage(ctx context.Context, tx pgx.Tx, projectID, id int64, version int) (Stage, error) {
	st, err := lockStage(ctx, tx, projectID, id)
	if err == nil && st.Version != version {
		err = ErrItemChanged
	}
	return st, err
}

// checkStageName recusa o nome de outra etapa do projeto, sem diferenciar maiúsculas (F11, 11.9). Quem
// chama já travou o projeto. Etapas repetidas de antes continuam valendo.
func checkStageName(ctx context.Context, tx pgx.Tx, projectID, self int64, name string) error {
	rows, err := tx.Query(ctx, `SELECT name FROM pmo.stages WHERE project_id = $1 AND id <> $2 AND removed_at IS NULL`, projectID, self)
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, n := range names {
		if strings.EqualFold(n, name) {
			return ErrStageExists
		}
	}
	return nil
}

// CreateStage acrescenta uma etapa no fim.
func (s Store) CreateStage(ctx context.Context, a Actor, projectID int64, name string) error {
	name = strings.TrimSpace(name)
	if !ValidStageName(name) {
		return ErrInvalid
	}
	return s.changePlan(ctx, a, projectID, EvStageCreate, func(tx pgx.Tx, h planHistory) error {
		var active, last int
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE removed_at IS NULL), coalesce(max(position), 0)
			FROM pmo.stages WHERE project_id = $1`, projectID).Scan(&active, &last); err != nil {
			return err
		}
		if active >= maxStages {
			return ErrLimit
		}
		if err := checkStageName(ctx, tx, projectID, 0, name); err != nil {
			return err
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO pmo.stages (project_id, name, position)
			VALUES ($1, $2, $3) RETURNING id`, projectID, name, last+1).Scan(&id); err != nil {
			return err
		}
		return h.add(ctx, tx, "", map[string]string{"stage_id": idText(id), "item": name})
	})
}

// RenameStage muda o nome da etapa.
func (s Store) RenameStage(ctx context.Context, a Actor, projectID, id int64, version int, name string) error {
	name = strings.TrimSpace(name)
	if !ValidStageName(name) {
		return ErrInvalid
	}
	return s.changePlan(ctx, a, projectID, EvStageUpdate, func(tx pgx.Tx, h planHistory) error {
		st, err := seenStage(ctx, tx, projectID, id, version)
		if err != nil {
			return err
		}
		if st.Name == name {
			return ErrNoChange
		}
		if err := checkStageName(ctx, tx, projectID, id, name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.stages SET name = $2, version = version + 1, updated_at = now()
			WHERE id = $1`, id, name); err != nil {
			return err
		}
		return h.add(ctx, tx, "", map[string]string{"stage_id": idText(id), "item": name,
			"from_title": st.Name, "to_title": name})
	})
}

// MoveStage troca a etapa de lugar com a vizinha de cima (up) ou de baixo (S8).
func (s Store) MoveStage(ctx context.Context, a Actor, projectID, id int64, version int, up bool) error {
	return s.changePlan(ctx, a, projectID, EvStageMove, func(tx pgx.Tx, h planHistory) error {
		st, err := seenStage(ctx, tx, projectID, id, version)
		if err != nil {
			return err
		}
		sql := `SELECT id, position FROM pmo.stages WHERE project_id = $1 AND removed_at IS NULL
			AND position > $2 ORDER BY position LIMIT 1 FOR UPDATE`
		if up {
			sql = `SELECT id, position FROM pmo.stages WHERE project_id = $1 AND removed_at IS NULL
			AND position < $2 ORDER BY position DESC LIMIT 1 FOR UPDATE`
		}
		var other int64
		var otherPos int
		err = tx.QueryRow(ctx, sql, projectID, st.Position).Scan(&other, &otherPos)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoChange // já é a primeira ou a última
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.stages SET position = CASE WHEN id = $1 THEN $3::int ELSE $4::int END,
			version = version + 1, updated_at = now() WHERE id IN ($1, $2)`, id, other, otherPos, st.Position); err != nil {
			return err
		}
		return h.add(ctx, tx, "", map[string]string{"stage_id": idText(id), "item": st.Name,
			"from_position": strconv.Itoa(st.Position), "to_position": strconv.Itoa(otherPos)})
	})
}

// RemoveStage tira a etapa vazia da tela, com motivo (D3 = A). A linha continua no banco.
func (s Store) RemoveStage(ctx context.Context, a Actor, projectID, id int64, version int, reason string) error {
	reason = CleanReason(reason)
	if !ValidReason(reason) {
		return ErrInvalid
	}
	return s.changePlan(ctx, a, projectID, EvStageRemove, func(tx pgx.Tx, h planHistory) error {
		st, err := seenStage(ctx, tx, projectID, id, version)
		if err != nil {
			return err
		}
		var used bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pmo.activities
			WHERE stage_id = $1 AND removed_at IS NULL)`, id).Scan(&used); err != nil {
			return err
		}
		if used {
			return ErrStageNotEmpty
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.stages SET removed_at = now(), version = version + 1, updated_at = now()
			WHERE id = $1`, id); err != nil {
			return err
		}
		return h.add(ctx, tx, reason, map[string]string{"stage_id": idText(id), "item": st.Name})
	})
}

// --- atividades --------------------------------------------------------------

// lockActivity busca a atividade não removida do projeto. O projeto já está travado.
func lockActivity(ctx context.Context, tx pgx.Tx, projectID, id int64) (Activity, error) {
	var a Activity
	err := scanActivity(tx.QueryRow(ctx, activitySelect+`WHERE a.id = $1 AND a.project_id = $2
		AND a.removed_at IS NULL FOR UPDATE OF a`, id, projectID), &a)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// seenActivity busca a atividade e recusa se ela mudou desde que a tela foi aberta.
func seenActivity(ctx context.Context, tx pgx.Tx, projectID, id int64, version int) (Activity, error) {
	a, err := lockActivity(ctx, tx, projectID, id)
	if err == nil && a.Version != version {
		err = ErrItemChanged
	}
	return a, err
}

// checkAssignee confere se a pessoa está ativa e pode atualizar atividades (S2).
func checkAssignee(ctx context.Context, tx pgx.Tx, id int64) error {
	if err := lockPeople(ctx, tx, id); err != nil {
		return err
	}
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT `+hasPerm("$1", "'activity.update_own'"), id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrAssigneeRole
	}
	return nil
}

// CreateActivity cadastra uma atividade em "A fazer".
func (s Store) CreateActivity(ctx context.Context, a Actor, projectID int64, in ActivityInput) error {
	in = in.Clean()
	if len(ValidateActivity(in, "", s.now())) > 0 {
		return ErrInvalid
	}
	due, _ := ParseDue(in.Due)
	weight, _ := parseWeight(in.Weight)
	return s.changePlan(ctx, a, projectID, EvActivityCreate, func(tx pgx.Tx, h planHistory) error {
		if _, err := lockStage(ctx, tx, projectID, in.StageID); err != nil {
			return err
		}
		if err := checkAssignee(ctx, tx, in.AssigneeID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM pmo.activities
			WHERE project_id = $1 AND removed_at IS NULL`, projectID).Scan(&n); err != nil {
			return err
		}
		if n >= maxActivities {
			return ErrLimit
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO pmo.activities
			(project_id, stage_id, title, assignee_user_id, due_date, weight, reference)
			VALUES ($1, $2, $3, $4, $5, $6, nullif($7, '')) RETURNING id`,
			projectID, in.StageID, in.Title, in.AssigneeID, due, weight, in.Reference).Scan(&id); err != nil {
			return err
		}
		return h.add(ctx, tx, "", map[string]string{"activity_id": idText(id), "item": in.Title,
			"to_assignee_id": idText(in.AssigneeID), "to_due": in.Due, "to_weight": strconv.Itoa(weight), "to_reference": in.Reference})
	})
}

// UpdateActivity troca os campos da atividade. O status muda só por SetActivityStatus.
func (s Store) UpdateActivity(ctx context.Context, a Actor, projectID, id int64, version int, in ActivityInput) error {
	in = in.Clean()
	return s.changePlan(ctx, a, projectID, EvActivityUpdate, func(tx pgx.Tx, h planHistory) error {
		cur, err := seenActivity(ctx, tx, projectID, id, version)
		if err != nil {
			return err
		}
		if len(ValidateActivity(in, cur.Due.Format(time.DateOnly), s.now())) > 0 {
			return ErrInvalid
		}
		from, err := lockStage(ctx, tx, projectID, cur.StageID)
		if err != nil {
			return err
		}
		to, err := lockStage(ctx, tx, projectID, in.StageID)
		if err != nil {
			return err
		}
		detail := activityDiff(cur, in, from.Name, to.Name)
		if len(detail) == 0 {
			return ErrNoChange
		}
		if in.AssigneeID != cur.AssigneeID {
			if err := checkAssignee(ctx, tx, in.AssigneeID); err != nil {
				return err
			}
		}
		due, _ := ParseDue(in.Due)
		weight, _ := parseWeight(in.Weight)
		if _, err := tx.Exec(ctx, `UPDATE pmo.activities SET stage_id = $2, title = $3, assignee_user_id = $4,
			due_date = $5, weight = $6, reference = nullif($7, ''), version = version + 1, updated_at = now() WHERE id = $1`,
			id, in.StageID, in.Title, in.AssigneeID, due, weight, in.Reference); err != nil {
			return err
		}
		detail["activity_id"], detail["item"] = idText(id), in.Title
		return h.add(ctx, tx, "", detail)
	})
}

// activityDiff devolve só os campos que mudaram, com o valor antigo e o novo. Pessoas só por id.
func activityDiff(cur Activity, in ActivityInput, fromStage, toStage string) map[string]string {
	d := map[string]string{}
	put := func(key, from, to string) {
		if from != to {
			d["from_"+key], d["to_"+key] = from, to
		}
	}
	put("title", cur.Title, in.Title)
	put("reference", cur.Reference, in.Reference)
	put("assignee_id", idText(cur.AssigneeID), idText(in.AssigneeID))
	put("due", cur.Due.Format(time.DateOnly), in.Due)
	if w, ok := parseWeight(in.Weight); ok {
		put("weight", strconv.Itoa(cur.Weight), strconv.Itoa(w))
	}
	if cur.StageID != in.StageID {
		d["from_stage"], d["to_stage"] = fromStage, toStage
	}
	return d
}

// RemoveActivity tira a atividade da tela e das contas, com motivo (D3 = A). A linha continua no banco.
func (s Store) RemoveActivity(ctx context.Context, a Actor, projectID, id int64, version int, reason string) error {
	reason = CleanReason(reason)
	if !ValidReason(reason) {
		return ErrInvalid
	}
	return s.changePlan(ctx, a, projectID, EvActivityRemove, func(tx pgx.Tx, h planHistory) error {
		cur, err := seenActivity(ctx, tx, projectID, id, version)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.activities SET removed_at = now(), version = version + 1, updated_at = now()
			WHERE id = $1`, id); err != nil {
			return err
		}
		return h.add(ctx, tx, reason, map[string]string{"activity_id": idText(id), "item": cur.Title})
	})
}

// ErrStageExists: o projeto já tem etapa com esse nome.
var ErrStageExists = errors.New("project: já existe etapa com esse nome")

// ErrDepsPending: a atividade ainda espera outro item, e concluir assim exige justificativa própria (F11, 11.5).
var ErrDepsPending = errors.New("project: a atividade tem dependência pendente")

// StatusChange é o pedido de mudança de status da atividade.
type StatusChange struct {
	Status    string
	Reason    string
	DepReason string // por que concluir com dependência pendente; ignorada quando não há
	File      *File
}

// errRehearsed encerra o ensaio: a mudança passaria, e nada foi gravado.
var errRehearsed = errors.New("project: ensaio")

// SetActivityStatus muda o status: responsável pela atividade ou pelo projeto, ou o root (S3).
// Concluir exige evidência (6.3): o comentário (Reason), um arquivo ou os dois.
// O arquivo passa pelo antivírus fora da transação (14.5), e só depois de um ensaio com as mesmas regras:
// quem não pode concluir é recusado antes, e a verificação não segura o projeto.
func (s Store) SetActivityStatus(ctx context.Context, a Actor, projectID, id int64, version int, c StatusChange) error {
	c.Reason, c.DepReason = CleanReason(c.Reason), CleanReason(c.DepReason)
	if !contains(ActivityStatuses, c.Status) || !ActivityReasonOK(c.Status, c.Reason) {
		return ErrInvalid
	}
	invalid := checkEvidence(c.Status, c.Reason, c.File)
	if invalid != nil && !errors.Is(invalid, errWrongType) {
		return invalid
	}
	var scan antivirus.Result
	if c.File != nil {
		if err := s.changeActivityStatus(ctx, a, projectID, id, version, c, nil); !errors.Is(err, errRehearsed) {
			return err
		}
		var err error
		scan, err = s.scanFile(ctx, a, projectID, id, c.File)
		if invalid != nil && !errors.Is(err, ErrInfected) {
			return invalid
		}
		if err != nil {
			return err
		}
	}
	return s.changeActivityStatus(ctx, a, projectID, id, version, c, &scan)
}

// changeActivityStatus confere e grava a mudança. Sem scan (nil), só confere e devolve errRehearsed.
func (s Store) changeActivityStatus(ctx context.Context, a Actor, projectID, id int64, version int, c StatusChange, scan *antivirus.Result) error {
	d := map[string]string{"project_id": idText(projectID), "activity_id": idText(id)}
	return s.run(ctx, a, EvActivityStatus, d, func(tx pgx.Tx) error {
		cur, err := lockProject(ctx, tx, projectID)
		if err != nil {
			return err
		}
		act, err := lockActivity(ctx, tx, projectID, id)
		if err != nil {
			return err
		}
		m, err := loadManager(ctx, tx, a, cur.approver)
		if err != nil {
			return err
		}
		if err := checkActivityStatus(m, cur.state, act.AssigneeID); err != nil {
			return err
		}
		if act.Version != version {
			return ErrItemChanged
		}
		if act.Status == c.Status {
			return ErrNoChange
		}
		detail := map[string]string{"activity_id": idText(id), "item": act.Title,
			"from_activity_status": act.Status, "to_activity_status": c.Status}
		if c.Status == ActivityDone {
			waiting, err := pendingDeps(ctx, tx, id)
			if err != nil {
				return err
			}
			if waiting {
				if !ValidReason(c.DepReason) {
					return ErrDepsPending
				}
				detail["dep_reason"] = c.DepReason
			}
		}
		if scan == nil {
			return errRehearsed
		}
		if c.Status == ActivityDone {
			e, err := s.addEvidence(ctx, tx, a, projectID, act, c.Reason, c.File, *scan)
			if err != nil {
				return err
			}
			detail["evidence_id"] = idText(e.ID)
			if e.FileName != "" {
				detail["to_evidence"] = e.FileName
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.activities SET status = $2, version = version + 1, updated_at = now()
			WHERE id = $1`, id, c.Status); err != nil {
			return err
		}
		h := planHistory{a, projectID, cur.status, historyAction(EvActivityStatus)}
		return h.add(ctx, tx, c.Reason, detail)
	})
}

// openActivities conta as atividades não concluídas (D4 = A: concluir com atividade aberta exige motivo).
func openActivities(ctx context.Context, tx pgx.Tx, projectID int64) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM pmo.activities
		WHERE project_id = $1 AND removed_at IS NULL AND status <> 'done'`, projectID).Scan(&n)
	return n, err
}
