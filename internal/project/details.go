package project

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Detalhes do projeto (6.2) e edição depois da aprovação (6.1), plano F6.

// Sections são as seções dos detalhes, na ordem de preenchimento (texto igual ao CHECK da 0015).
var Sections = []string{"scope", "architecture", "suppliers", "data", "authentication", "audit", "backup", "continuity", "risks"}

// Detail é a resposta de uma seção: texto ou "Não se aplica". Vazia = não informado.
type Detail struct {
	Text string
	NA   bool
}

// Filled diz se a seção foi respondida.
func (d Detail) Filled() bool { return d.NA || d.Text != "" }

// Details são as respostas, pela seção.
type Details map[string]Detail

// NotApplicable marca todas as seções como "Não se aplica". Usado pelo seed e pelos testes.
func NotApplicable() Details {
	d := Details{}
	for _, s := range Sections {
		d[s] = Detail{NA: true}
	}
	return d
}

func (d Details) clean() Details {
	out := Details{}
	for _, s := range Sections {
		out[s] = Detail{Text: strings.TrimSpace(strings.ReplaceAll(d[s].Text, "\r\n", "\n")), NA: d[s].NA}
	}
	return out
}

// validate confere tamanho e a escolha entre texto e "Não se aplica"; o erro sai em "detail_<seção>".
func (d Details) validate(errs FieldErrors) {
	for _, s := range Sections {
		v := d[s]
		switch {
		case v.NA && v.Text != "":
			errs["detail_"+s] = "details.err.both"
		case v.Text != "" && !validText(v.Text, 1, maxObjective, true):
			errs["detail_"+s] = "details.err.long"
		}
	}
}

// Missing aponta as seções sem resposta. Só impede o envio quando há risco (checkComplete, F7.4).
func (d Details) Missing() FieldErrors {
	errs := FieldErrors{}
	for _, s := range Sections {
		if !d[s].Filled() {
			errs["detail_"+s] = "details.err.missing"
		}
	}
	return errs
}

// Erros dos detalhes e da edição.
var (
	ErrDetailsMissing = errors.New("project: faltam detalhes para enviar à aprovação")
	ErrNoActivities   = errors.New("project: sem atividade para enviar à aprovação")
	ErrTextChanged    = errors.New("project: o projeto mudou desde que a tela foi aberta")
)

// EvEdit é a edição de título, objetivo e detalhes depois da aprovação.
const EvEdit = "project.edit"

func init() { breakGlassMarked[EvEdit] = true }

// EditInput é o formulário de edição depois da aprovação.
type EditInput struct {
	Title, Objective string
	Details          Details
}

// Clean tira espaços das pontas.
func (in EditInput) Clean() EditInput {
	return EditInput{strings.TrimSpace(in.Title), strings.TrimSpace(strings.ReplaceAll(in.Objective, "\r\n", "\n")), in.Details.clean()}
}

// Validate confere formato e tamanho.
func (in EditInput) Validate() FieldErrors {
	errs := FieldErrors{}
	if !validText(in.Title, 1, maxTitle, false) {
		errs["title"] = "project.err.title"
	}
	if !validText(in.Objective, 1, maxObjective, true) {
		errs["objective"] = "project.err.objective"
	}
	in.Details.validate(errs)
	return errs
}

// Tag resume o conteúdo visto na tela, para recusar a gravação por cima de outra edição.
func (in EditInput) Tag() string {
	in = in.Clean()
	h := sha256.New()
	fmt.Fprintf(h, "%q %q", in.Title, in.Objective)
	for _, s := range Sections {
		fmt.Fprintf(h, " %q %t", in.Details[s].Text, in.Details[s].NA)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// TextChange é um texto antes e depois de uma edição.
type TextChange struct {
	Field        string
	Old, New     string
	OldNA, NewNA bool
}

func textChanges(old, now EditInput) []TextChange {
	var out []TextChange
	add := func(field string, a, b Detail) {
		if a != b {
			out = append(out, TextChange{field, a.Text, b.Text, a.NA, b.NA})
		}
	}
	add("title", Detail{Text: old.Title}, Detail{Text: now.Title})
	add("objective", Detail{Text: old.Objective}, Detail{Text: now.Objective})
	for _, s := range Sections {
		add(s, old.Details[s], now.Details[s])
	}
	return out
}

type rowsQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func loadDetails(ctx context.Context, q rowsQuerier, projectID int64) (Details, error) {
	rows, err := q.Query(ctx, `SELECT section, content, not_applicable FROM pmo.project_details WHERE project_id = $1`, projectID)
	if err != nil {
		return nil, err
	}
	out := Details{}
	var s string
	var d Detail
	_, err = pgx.ForEachRow(rows, []any{&s, &d.Text, &d.NA}, func() error {
		out[s] = d
		return nil
	})
	return out, err
}

// Details lê os detalhes do projeto.
func (s Store) Details(ctx context.Context, projectID int64) (Details, error) {
	return loadDetails(ctx, s.Pool, projectID)
}

// saveDetails grava as seções respondidas e limpa as que ficaram vazias.
func saveDetails(ctx context.Context, tx pgx.Tx, projectID int64, d Details) error {
	for _, s := range Sections {
		if _, err := tx.Exec(ctx, `INSERT INTO pmo.project_details AS cur (project_id, section, content, not_applicable)
			SELECT $1, $2, $3, $4 WHERE $3 <> '' OR $4
			  OR EXISTS (SELECT 1 FROM pmo.project_details WHERE project_id = $1 AND section = $2)
			ON CONFLICT (project_id, section) DO UPDATE
			SET content = EXCLUDED.content, not_applicable = EXCLUDED.not_applicable, updated_at = now()
			WHERE (cur.content, cur.not_applicable) IS DISTINCT FROM (EXCLUDED.content, EXCLUDED.not_applicable)`,
			projectID, s, d[s].Text, d[s].NA); err != nil {
			return err
		}
	}
	return nil
}

// Edit muda título, objetivo e detalhes do projeto aprovado, com motivo (D2 = A). O antes e o depois
// ficam no histórico. seen é o Tag do que a pessoa viu na tela.
func (s Store) Edit(ctx context.Context, a Actor, id int64, seen string, in EditInput, reason string) error {
	in, reason = in.Clean(), CleanReason(reason)
	if len(in.Validate()) > 0 || !ValidReason(reason) {
		return ErrInvalid
	}
	d := map[string]string{"project_id": idText(id)}
	return s.run(ctx, a, EvEdit, d, func(tx pgx.Tx) error {
		cur, err := lockProject(ctx, tx, id)
		if err != nil {
			return err
		}
		m, err := loadManager(ctx, tx, a, cur.approver)
		if err != nil {
			return err
		}
		if err := checkOp(OpEdit, m, cur.state); err != nil {
			return err
		}
		old := EditInput{}
		if err := tx.QueryRow(ctx, `SELECT title, objective FROM pmo.projects WHERE id = $1`, id).Scan(&old.Title, &old.Objective); err != nil {
			return err
		}
		if old.Details, err = loadDetails(ctx, tx, id); err != nil {
			return err
		}
		if old.Tag() != seen {
			return ErrTextChanged
		}
		changes := textChanges(old.Clean(), in)
		if len(changes) == 0 {
			return ErrNoChange
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.projects SET title = $2, objective = $3, updated_at = now() WHERE id = $1`,
			id, in.Title, in.Objective); err != nil {
			return err
		}
		if err := saveDetails(ctx, tx, id, in.Details); err != nil {
			return err
		}
		if err := addHistory(ctx, tx, a, id, string(OpEdit), cur.status, cur.status, reason, nil); err != nil {
			return err
		}
		// A linha recém-gravada é a mais nova do projeto, que está travado.
		for _, c := range changes {
			if _, err := tx.Exec(ctx, `INSERT INTO pmo.project_text_changes (history_id, field, old_text, new_text, old_na, new_na)
				SELECT max(id), $2, $3, $4, $5, $6 FROM pmo.project_history WHERE project_id = $1`,
				id, c.Field, c.Old, c.New, c.OldNA, c.NewNA); err != nil {
				return err
			}
		}
		return nil
	})
}

// readyToSubmit confere, no envio, as respostas de risco, os detalhes que elas exigem (F7.4), se há
// atividade no plano (F11) e se quem recebeu atividade no rascunho ainda pode recebê-la.
func readyToSubmit(ctx context.Context, tx pgx.Tx, projectID int64) error {
	d, err := loadDetails(ctx, tx, projectID)
	if err != nil {
		return err
	}
	r, err := loadRisk(ctx, tx, projectID)
	if err != nil {
		return err
	}
	if err := checkComplete(r, d); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT assignee_user_id FROM pmo.activities
		WHERE project_id = $1 AND removed_at IS NULL ORDER BY 1`, projectID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return ErrNoActivities
	}
	for _, id := range ids {
		if err := checkAssignee(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}
