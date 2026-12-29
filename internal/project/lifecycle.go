package project

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Condução do projeto depois da aprovação (funcionalidade 1.3, plano F1.3).

// breakGlassMarked são as ações da 1.3: quando o root as faz, grava o evento EvBreakGlass.
var breakGlassMarked = map[string]bool{EvChangeDue: true}

func init() {
	for _, op := range StatusOps {
		breakGlassMarked[opEvent(op)] = true
	}
}

// withAction copia o detalhe do evento e acrescenta a ação feita.
func withAction(d map[string]string, ev string) map[string]string {
	out := make(map[string]string, len(d)+1)
	for k, v := range d {
		out[k] = v
	}
	out["action"] = ev
	return out
}

// MaxList limita as listas (S2).
const MaxList = 500

// ListFilter são os filtros das listas. Status e Text vazios e OwnerID 0 = todos.
type ListFilter struct {
	Archived bool
	Status   string
	OwnerID  int64
	Text     string // busca (7.1); passe por CleanSearch
	Viewer   Actor  // quem lê; vazio = só projetos abertos (8.3)
}

// MaxSearch é o tamanho máximo do texto da busca (7.1, S5).
const MaxSearch = 100

// foldFrom e foldTo tiram os acentos na busca. Os sinais combinantes do fim não têm par: o translate os apaga.
const (
	foldFrom = "áàâãäéèêëíìîïóòôõöúùûüçñÁÀÂÃÄÉÈÊËÍÌÎÏÓÒÔÕÖÚÙÛÜÇÑ\u0300\u0301\u0302\u0303\u0308\u0327"
	foldTo   = "aaaaaeeeeiiiiooooouuuucnaaaaaeeeeiiiiooooouuuucn"
)

// CleanSearch tira os espaços das pontas e diz se o texto serve para a busca ("" = sem busca).
func CleanSearch(s string) (string, bool) {
	if s = strings.TrimSpace(s); s == "" {
		return "", true
	}
	if !validText(s, 1, MaxSearch, false) {
		return "", false
	}
	return s, true
}

// ListStatuses são os status que aparecem nas listas (S1: tudo que não é rascunho).
var ListStatuses = []string{StatusPending, StatusInProgress, StatusPaused, StatusBlocked,
	StatusDone, StatusRejected, StatusCancelled}

// ClosedStatuses são os status que podem estar arquivados (spec §4).
var ClosedStatuses = closed

// ValidListStatus diz se o filtro de status é aceito ("" = todos).
func ValidListStatus(s string) bool { return s == "" || contains(ListStatuses, s) }

// List lista os projetos não arquivados (Projetos em andamento) ou os arquivados, sem rascunhos.
func (s Store) List(ctx context.Context, f ListFilter) ([]Project, error) {
	if !ValidListStatus(f.Status) {
		return nil, ErrInvalid
	}
	rows, err := s.Pool.Query(ctx, projectSelect+`WHERE p.archived = $1 AND p.status <> 'draft'
		AND ($2::text = '' OR p.status = $2::text) AND ($3::bigint = 0 OR p.owner_user_id = $3::bigint)
		AND NOT EXISTS (SELECT 1 FROM unnest($4::text[]) AS word
			WHERE strpos(translate(lower(concat_ws(' ', p.title, p.objective, p.reference)), $5, $6),
				translate(lower(word), $5, $6)) = 0)
		AND `+Visible("p", "$7::bigint", "$8::boolean")+`
		ORDER BY p.due_date, p.id LIMIT `+strconv.Itoa(MaxList),
		f.Archived, f.Status, f.OwnerID, strings.Fields(f.Text), foldFrom, foldTo, f.Viewer.ID, f.Viewer.BreakGlass)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, collectProject)
}

// ListOwners lista os responsáveis dos projetos da lista, para o filtro.
func (s Store) ListOwners(ctx context.Context, viewer Actor, archived bool) ([]Person, error) {
	rows, err := s.Pool.Query(ctx, `SELECT DISTINCT u.id, u.display_name, lower(u.display_name)
		FROM pmo.projects p JOIN pmo.users u ON u.id = p.owner_user_id
		WHERE p.archived = $1 AND p.status <> 'draft' AND `+Visible("p", "$2::bigint", "$3::boolean")+`
		ORDER BY lower(u.display_name)`, archived, viewer.ID, viewer.BreakGlass)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Person, error) {
		var p Person
		var sortKey string
		err := row.Scan(&p.ID, &p.Name, &sortKey)
		return p, err
	})
}

// AllowDecide é a chave de Allowed para aprovar, reprovar ou cancelar o pedido.
const AllowDecide = "decide"

// Allowed diz quais ações o ator pode fazer agora no projeto. Serve só para a tela mostrar
// os botões; a gravação confere de novo na transação.
func (s Store) Allowed(ctx context.Context, a Actor, p Project) (map[string]bool, error) {
	m, err := loadManager(ctx, s.Pool, a, p.ApproverID)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for op := range opRules {
		if checkOp(op, m, p.state()) == nil {
			out[string(op)] = true
		}
	}
	// Decisão na ficha (6.1): a mesma regra da tela Aprovações (SD2).
	who := decider{actor: a, hasApprove: m.hasApprove, isSubstitute: m.isSubstitute}
	if checkDecision(who, p.state().people, p.Status) == nil {
		out[AllowDecide] = true
	}
	if checkAccess(m, p.state()) == nil {
		out[AllowAccess] = true
	}
	return out, nil
}

// Act faz uma ação de status ou de arquivamento. seen é o status que o usuário viu na tela:
// se mudou no meio do caminho, a ação é recusada (S5).
func (s Store) Act(ctx context.Context, a Actor, id int64, op Op, seen, reason string) error {
	reason = CleanReason(reason)
	if !ValidStatusOp(string(op)) || !ReasonOK(op, reason) {
		return ErrInvalid
	}
	rule := opRules[op]
	d := map[string]string{"project_id": strconv.FormatInt(id, 10)}
	return s.run(ctx, a, opEvent(op), d, func(tx pgx.Tx) error {
		cur, err := s.lockFor(ctx, tx, a, id, op, seen)
		if err != nil {
			return err
		}
		d["from"] = cur.status
		if rule.archive {
			return setArchived(ctx, tx, a, id, cur.status, rule.archived, string(op), reason)
		}
		d["to"] = rule.to
		var detail map[string]string
		if op == OpComplete {
			open, err := openActivities(ctx, tx, id)
			if err != nil {
				return err
			}
			if open > 0 && reason == "" {
				return ErrOpenActivities // D4 = A da 1.4
			}
			if open > 0 {
				detail = map[string]string{"open_activities": strconv.Itoa(open)}
			}
		}
		return setStatus(ctx, tx, a, id, cur.status, rule.to, string(op), reason, detail)
	})
}

// ChangeDue muda o prazo final depois da aprovação, com justificativa (D4 = A).
// A linha de base não muda; o prazo anterior e o novo ficam no histórico.
// seenDue é o prazo que o usuário viu: se mudou no meio do caminho, recusa sem sobrescrever (S5).
func (s Store) ChangeDue(ctx context.Context, a Actor, id int64, seen, seenDue, due, reason string) error {
	due, reason = strings.TrimSpace(due), CleanReason(reason)
	newDue, ok := ParseDue(due)
	if !ok || !validDue(due, s.now()) || !ValidReason(reason) {
		return ErrInvalid
	}
	d := map[string]string{"project_id": strconv.FormatInt(id, 10)}
	return s.run(ctx, a, EvChangeDue, d, func(tx pgx.Tx) error {
		cur, err := s.lockFor(ctx, tx, a, id, OpChangeDue, seen)
		if err != nil {
			return err
		}
		if cur.due.Format(time.DateOnly) != seenDue {
			return ErrDueChanged
		}
		if cur.due.Equal(newDue) {
			return ErrNoChange // S6
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.projects SET due_date = $2, updated_at = now()
			WHERE id = $1`, id, newDue); err != nil {
			return err
		}
		detail := map[string]string{"from_due": cur.due.Format(time.DateOnly), "to_due": due}
		return addHistory(ctx, tx, a, id, string(OpChangeDue), cur.status, cur.status, reason, detail)
	})
}

// lockFor trava o projeto, confere o status visto (S5) e a regra da ação.
func (s Store) lockFor(ctx context.Context, tx pgx.Tx, a Actor, id int64, op Op, seen string) (current, error) {
	cur, err := lockProject(ctx, tx, id)
	if err != nil {
		return cur, err
	}
	if cur.status != seen {
		return cur, ErrStatus
	}
	m, err := loadManager(ctx, tx, a, cur.approver)
	if err != nil {
		return cur, err
	}
	if m.hasAdmin { // o administrador só age no projeto que pode abrir
		if m.hasAdmin, err = canSee(ctx, tx, a, id); err != nil {
			return cur, err
		}
	}
	return cur, checkOp(op, m, cur.state)
}

// setArchived liga ou desliga a marca de arquivado e grava o histórico.
func setArchived(ctx context.Context, tx pgx.Tx, a Actor, id int64, status string, archived bool, action, reason string) error {
	tag, err := tx.Exec(ctx, `UPDATE pmo.projects SET archived = $2, updated_at = now()
		WHERE id = $1 AND archived <> $2`, id, archived)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrStatus
	}
	return addHistory(ctx, tx, a, id, action, status, status, reason, nil)
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// loadManager tira o retrato do ator: permissões atuais e se é substituto do aprovador.
func loadManager(ctx context.Context, q querier, a Actor, approver int64) (manager, error) {
	m := manager{actor: a}
	if a.BreakGlass {
		return m, nil
	}
	err := q.QueryRow(ctx, `SELECT `+hasPerm("$1", "'project.manage'")+`, `+hasPerm("$1", "'project.create'")+`,
		`+hasPerm("$1", "'project.approve'")+`, `+hasPerm("$1", "'activity.update_own'")+`,
		EXISTS (SELECT 1 FROM pmo.approver_substitutes WHERE approver_user_id = $2 AND substitute_user_id = $1),
		`+hasPerm("$1", "'admin.identity.manage'"),
		a.ID, approver).Scan(&m.hasManage, &m.hasCreate, &m.hasApprove, &m.hasUpdateOwn, &m.isSubstitute, &m.hasAdmin)
	return m, err
}
