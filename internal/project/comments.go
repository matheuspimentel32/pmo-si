package project

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Comentários do projeto (7.2, plano F7.2). Não se edita; quem escreveu pode remover o texto.

const maxComment = 2000 // igual ao CHECK da 0017

// Eventos de segurança: levam só ids, nunca o texto.
const (
	EvComment       = "project.comment"
	EvCommentRemove = "project.comment_remove"
)

// Erros dos comentários.
var (
	ErrComment      = errors.New("project: comentário vazio ou longo demais")
	ErrNotCommenter = errors.New("project: quem só lê não comenta")
	ErrNotAuthor    = errors.New("project: só quem escreveu remove o comentário")
)

func init() { securityOnSuccess[EvComment], securityOnSuccess[EvCommentRemove] = true, true }

// commentPerms: basta uma delas para comentar (D2 = A). Leitor e Administrador não têm nenhuma.
const commentPerms = `ANY('{activity.update_own,project.manage,project.approve}')`

// Comment é um comentário. Removido: Body vazio e RemovedAt preenchido.
type Comment struct {
	ID         int64
	AuthorID   int64
	Author     string
	BreakGlass bool
	Body       string
	At         time.Time
	RemovedAt  *time.Time
}

// CanRemove diz se o ator pode remover este comentário (D1 = A; o root também, S5).
func (c Comment) CanRemove(a Actor) bool {
	return c.RemovedAt == nil && (a.BreakGlass || a.ID == c.AuthorID)
}

// CleanComment tira espaços das pontas e usa uma só marca de quebra de linha.
func CleanComment(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

// Comments lista os comentários do mais antigo ao mais novo: só os últimos limit (0 = todos).
func (s Store) Comments(ctx context.Context, projectID int64, limit int) ([]Comment, error) {
	rows, err := s.Pool.Query(ctx, `SELECT * FROM (
		SELECT c.id, c.author_id, u.display_name, c.break_glass, coalesce(c.body, ''), c.created_at, c.removed_at
		FROM pmo.project_comments c JOIN pmo.users u ON u.id = c.author_id
		WHERE c.project_id = $1 ORDER BY c.id DESC LIMIT nullif($2::int, 0)) last ORDER BY id`, projectID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Comment])
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func canComment(ctx context.Context, q rowQuerier, a Actor, projectID int64) (bool, error) {
	if a.BreakGlass {
		return true, nil
	}
	var ok bool
	err := q.QueryRow(ctx, canCommentSQL, a.ID, projectID).Scan(&ok)
	return ok, err
}

// CanComment diz se a tela mostra o campo. A gravação confere de novo.
func (s Store) CanComment(ctx context.Context, a Actor, p Project) (bool, error) {
	if p.Archived {
		return false, nil
	}
	return canComment(ctx, s.Pool, a, p.ID)
}

// AddComment grava um comentário.
func (s Store) AddComment(ctx context.Context, a Actor, projectID int64, body string) error {
	body = CleanComment(body)
	if !validText(body, 1, maxComment, true) {
		return ErrComment
	}
	d := map[string]string{"project_id": idText(projectID)}
	return s.run(ctx, a, EvComment, d, func(tx pgx.Tx) error {
		cur, err := lockProject(ctx, tx, projectID)
		if err != nil {
			return err
		}
		ok, err := canComment(ctx, tx, a, projectID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotCommenter
		}
		if cur.archived {
			return ErrStatus
		}
		var id int64
		err = tx.QueryRow(ctx, `INSERT INTO pmo.project_comments (project_id, author_id, break_glass, body)
			VALUES ($1, $2, $3, $4) RETURNING id`, projectID, a.ID, a.BreakGlass, body).Scan(&id)
		d["comment_id"] = idText(id)
		return err
	})
}

// RemoveComment apaga o texto e deixa a marca. Vale também em projeto arquivado.
func (s Store) RemoveComment(ctx context.Context, a Actor, projectID, id int64) error {
	d := map[string]string{"project_id": idText(projectID), "comment_id": idText(id)}
	return s.run(ctx, a, EvCommentRemove, d, func(tx pgx.Tx) error {
		var c Comment
		err := tx.QueryRow(ctx, `SELECT author_id, removed_at FROM pmo.project_comments
			WHERE id = $1 AND project_id = $2 FOR UPDATE`, id, projectID).Scan(&c.AuthorID, &c.RemovedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if c.RemovedAt != nil {
			return ErrNoChange
		}
		if !c.CanRemove(a) {
			return ErrNotAuthor
		}
		_, err = tx.Exec(ctx, `UPDATE pmo.project_comments SET body = NULL, removed_at = now(), removed_by = $2 WHERE id = $1`, id, a.ID)
		return err
	})
}
