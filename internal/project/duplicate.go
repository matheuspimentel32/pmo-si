package project

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Duplicar projeto (10.5, plano F10): a cópia nasce rascunho de quem copiou.

// EvDuplicate é o evento da cópia; grava também quando dá certo.
const EvDuplicate = "project.duplicate"

// ActDuplicate é a ação no histórico da cópia.
const ActDuplicate = "duplicate"

func init() { securityOnSuccess[EvDuplicate] = true }

// CopyInput é o que a pessoa confirma na tela; o resto vem do projeto de origem.
type CopyInput struct {
	Title      string
	OwnerID    int64
	ApproverID int64
	Due        string // AAAA-MM-DD
}

// Validate confere os quatro campos com as regras do cadastro.
func (c CopyInput) Validate(now time.Time) FieldErrors {
	return Validate(c.input("-").Clean(), now)
}

func (c CopyInput) input(objective string) Input {
	return Input{Title: c.Title, Objective: objective, OwnerID: c.OwnerID, ApproverID: c.ApproverID, Due: c.Due}
}

// CopyTitle monta o título sugerido ("Cópia de ..."), no limite do campo.
func CopyTitle(prefix, title string) string {
	r := []rune(prefix + " " + title)
	return strings.TrimSpace(string(r[:min(len(r), maxTitle)]))
}

// Copied é o resultado da cópia. Moved conta as atividades que ficaram com o responsável porque a
// pessoa de origem não pode mais recebê-las (S12).
type Copied struct {
	ID    int64
	Moved int
}

// Duplicate copia objetivo, risco, detalhes, visibilidade, etapas e atividades. Não copia status,
// evidências, comentários, histórico, dependências, referências nem lista de acesso (S11).
func (s Store) Duplicate(ctx context.Context, a Actor, sourceID int64, c CopyInput) (Copied, error) {
	var out Copied
	d := map[string]string{"from_project_id": idText(sourceID)}
	err := s.run(ctx, a, EvDuplicate, d, func(tx pgx.Tx) error {
		in, srcDue, err := loadSource(ctx, tx, a, sourceID, c)
		if err != nil {
			return err
		}
		if len(Validate(in, s.now())) > 0 {
			return ErrInvalid
		}
		if out.ID, err = insertProject(ctx, tx, a, in, StatusDraft); err != nil {
			return err
		}
		d["project_id"] = idText(out.ID)
		due, _ := ParseDue(in.Due)
		plan := planCopy{from: sourceID, to: out.ID, owner: in.OwnerID, shift: due.Sub(srcDue), today: Today(s.now())}
		stages, activities, err := plan.run(ctx, tx)
		if err != nil {
			return err
		}
		out.Moved = plan.moved
		if err := addHistory(ctx, tx, a, out.ID, ActDuplicate, "", StatusDraft, "", map[string]string{
			"from_project_id": idText(sourceID), "stages": strconv.Itoa(stages), "activities": strconv.Itoa(activities)}); err != nil {
			return err
		}
		return s.draftVisibility(ctx, tx, a, out.ID, in.Restricted)
	})
	return out, err
}

// loadSource trava e lê a origem. Quem não pode abri-la recebe "não encontrado", conferido aqui dentro.
func loadSource(ctx context.Context, tx pgx.Tx, a Actor, id int64, c CopyInput) (Input, time.Time, error) {
	var objective string
	var due time.Time
	var restricted bool
	err := tx.QueryRow(ctx, `SELECT p.objective, p.due_date, p.restricted FROM pmo.projects p
		WHERE p.id = $1 AND `+Visible("p", "$2::bigint", "$3::boolean")+` FOR SHARE OF p`, id, a.ID, a.BreakGlass).
		Scan(&objective, &due, &restricted)
	if errors.Is(err, pgx.ErrNoRows) {
		return Input{}, due, ErrNotFound
	}
	if err != nil {
		return Input{}, due, err
	}
	in := c.input(objective)
	in.Restricted = restricted
	if in.Risk, err = loadRisk(ctx, tx, id); err != nil {
		return in, due, err
	}
	in.Details, err = loadDetails(ctx, tx, id)
	return in.Clean(), due, err
}

// planCopy copia etapas e atividades de um projeto para outro.
type planCopy struct {
	from, to, owner int64
	shift           time.Duration // diferença entre os prazos finais
	today           time.Time
	moved           int
}

type copyStage struct {
	ID   int64
	Name string
}

type copyActivity struct {
	StageID  int64
	Title    string
	Assignee int64
	Due      time.Time
	Weight   int
	OK       bool // a pessoa ainda pode receber atividade
}

func (c *planCopy) run(ctx context.Context, tx pgx.Tx) (stages, activities int, err error) {
	rows, err := tx.Query(ctx, `SELECT id, name FROM pmo.stages WHERE project_id = $1 AND removed_at IS NULL ORDER BY position, id`, c.from)
	if err != nil {
		return 0, 0, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[copyStage])
	if err != nil {
		return 0, 0, err
	}
	acts, err := c.activities(ctx, tx)
	if err != nil {
		return 0, 0, err
	}
	for i, st := range list {
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO pmo.stages (project_id, name, position) VALUES ($1, $2, $3) RETURNING id`,
			c.to, st.Name, i+1).Scan(&id); err != nil {
			return 0, 0, err
		}
		for _, act := range acts[st.ID] {
			if _, err := tx.Exec(ctx, `INSERT INTO pmo.activities (project_id, stage_id, title, assignee_user_id, due_date, weight)
				VALUES ($1, $2, $3, $4, $5, $6)`, c.to, id, act.Title, act.Assignee, c.date(act.Due), act.Weight); err != nil {
				return 0, 0, err
			}
			activities++
		}
	}
	return len(list), activities, nil
}

// activities lê as atividades por etapa e passa ao responsável as de quem não pode mais recebê-las.
func (c *planCopy) activities(ctx context.Context, tx pgx.Tx) (map[int64][]copyActivity, error) {
	// O cadastro das pessoas fica travado antes da checagem do papel, como em lockPeople.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM pmo.users WHERE id IN (SELECT assignee_user_id FROM pmo.activities
		WHERE project_id = $1 AND removed_at IS NULL) ORDER BY id FOR KEY SHARE`, c.from); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT a.stage_id, a.title, a.assignee_user_id, a.due_date, a.weight, `+
		hasPerm("a.assignee_user_id", "'activity.update_own'")+`
		FROM pmo.activities a WHERE a.project_id = $1 AND a.removed_at IS NULL ORDER BY a.id`, c.from)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[copyActivity])
	if err != nil {
		return nil, err
	}
	out := map[int64][]copyActivity{}
	for _, act := range list {
		if !act.OK {
			act.Assignee = c.owner
			c.moved++
		}
		out[act.StageID] = append(out[act.StageID], act)
	}
	if c.moved > 0 {
		return out, checkAssignee(ctx, tx, c.owner)
	}
	return out, nil
}

// date anda a data o mesmo número de dias do prazo final, de hoje até o limite do cadastro.
func (c *planCopy) date(due time.Time) time.Time {
	due = due.Add(c.shift)
	if due.Before(c.today) {
		return c.today
	}
	if last := c.today.AddDate(maxYears, 0, 0); due.After(last) {
		return last
	}
	return due
}
