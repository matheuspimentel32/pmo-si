package settings

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// EvTemplate é o evento de criar ou mudar um modelo de projeto.
const EvTemplate = "params.template.save"

// Erros dos modelos.
var (
	ErrDuplicate = errors.New("settings: já existe um modelo com esse nome")
	ErrChanged   = errors.New("settings: o modelo mudou desde que a tela foi aberta")
	ErrNotFound  = errors.New("settings: modelo não existe")
)

// Template é um conjunto padrão de etapas (funcionalidade 2.4).
type Template struct {
	ID      int64
	Name    string
	Stages  []string
	Active  bool
	Version int
}

// ParseStages lê uma etapa por linha, sem linhas vazias.
func ParseStages(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func validName(s string) bool {
	n := utf8.RuneCountInString(s)
	return utf8.ValidString(s) && n >= 1 && n <= 100 && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Valid confere nome e etapas (mesmos limites das etapas do projeto).
func (t Template) Valid() bool {
	if !validName(t.Name) || len(t.Stages) < 1 || len(t.Stages) > 50 {
		return false
	}
	for _, s := range t.Stages {
		if !validName(s) {
			return false
		}
	}
	return true
}

// Templates lista os modelos por nome; onlyActive esconde os desativados.
func (s Store) Templates(ctx context.Context, onlyActive bool) ([]Template, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, name, stages, active, version FROM pmo.project_templates
		WHERE active OR NOT $1 ORDER BY lower(name)`, onlyActive)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Template])
}

// SaveTemplate cria (ID 0) ou muda um modelo. Projetos que já usaram o modelo não mudam.
func (s Store) SaveTemplate(ctx context.Context, a Actor, t Template) error {
	t.Name = strings.TrimSpace(t.Name)
	if !t.Valid() {
		return ErrInvalid
	}
	err := s.change(ctx, a, EvTemplate, func(tx pgx.Tx) (map[string]string, error) {
		if t.ID == 0 {
			err := tx.QueryRow(ctx, `INSERT INTO pmo.project_templates (name, stages, active, updated_by) VALUES ($1, $2, $3, $4)
				RETURNING id`, t.Name, t.Stages, t.Active, a.ID).Scan(&t.ID)
			return map[string]string{"template_id": strconv.FormatInt(t.ID, 10), "action": "create"}, err
		}
		var version int
		err := tx.QueryRow(ctx, `SELECT version FROM pmo.project_templates WHERE id = $1 FOR UPDATE`, t.ID).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err == nil && version != t.Version {
			err = ErrChanged
		}
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, `UPDATE pmo.project_templates SET name = $2, stages = $3, active = $4, version = version + 1,
			updated_at = now(), updated_by = $5 WHERE id = $1`, t.ID, t.Name, t.Stages, t.Active, a.ID)
		return map[string]string{"template_id": strconv.FormatInt(t.ID, 10), "action": "update"}, err
	})
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return ErrDuplicate
	}
	return err
}
