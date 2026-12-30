package project

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Dependências entre atividades (funcionalidade 2.2, plano F2.2).

// Tipos de dependência (texto igual ao CHECK da migração 0006).
const (
	DepActivity = "activity"
	DepProject  = "project"
	DepExternal = "external"
)

// Situação da dependência, calculada na leitura (D2 = A).
const (
	DepWaiting = "waiting" // ainda travando
	DepReady   = "ready"   // resolvida
	DepOrphan  = "orphan"  // o item esperado foi removido ou encerrado sem concluir (S7)
)

// Eventos (só gravados quando recusados ou feitos pelo root) e ações do histórico.
const (
	EvDepAdd     = "project.dependency_add"
	EvDepRemove  = "project.dependency_remove"
	EvDepResolve = "project.dependency_resolve"
)

func init() {
	for _, ev := range []string{EvDepAdd, EvDepRemove, EvDepResolve} {
		breakGlassMarked[ev] = true
	}
}

const (
	maxDeps  = 20 // por atividade (S4)
	maxParty = 100
	maxNote  = 500
	depLock  = 5060022 // trava única: duas pessoas não criam um ciclo ao mesmo tempo (S2)
)

// Erros das dependências.
var (
	ErrCycle     = errors.New("project: a dependência criaria um ciclo")
	ErrDepExists = errors.New("project: a dependência já existe")
	ErrDepLimit  = errors.New("project: limite de dependências da atividade")
)

// Dependency diz o que uma atividade espera e quem está com a bola.
type Dependency struct {
	ID         int64
	ActivityID int64
	Kind       string
	Target     string // título da atividade ou do projeto, ou o nome externo
	ProjectID  int64  // projeto do item esperado (0 = externo)
	Ball       string // quem está com a bola (D4 = A)
	Note       string
	State      string
	Since      time.Time
	Version    int
	RemovedAt  *time.Time
	Hidden     bool // item de projeto que a pessoa não pode abrir: sem título, responsável nem link (S4)
}

// BlockedItem é uma linha da tela "O que está travando".
type BlockedItem struct {
	Dependency
	Activity     string
	Assignee     string
	OwnProjectID int64
	OwnProject   string
	Due          time.Time
}

// DepInput é o pedido de nova dependência. Só vale o campo do tipo escolhido.
type DepInput struct {
	Kind     string
	TargetID int64
	Party    string
	Note     string
}

// Clean tira espaços e apaga o que não é do tipo escolhido.
func (in DepInput) Clean() DepInput {
	in.Party, in.Note = strings.TrimSpace(in.Party), CleanReason(in.Note)
	if in.Kind == DepExternal {
		in.TargetID = 0
	} else {
		in.Party = ""
	}
	return in
}

// Valid confere o formulário.
func (in DepInput) Valid() bool {
	if in.Note != "" && !validText(in.Note, 1, maxNote, true) {
		return false
	}
	switch in.Kind {
	case DepActivity, DepProject:
		return in.TargetID > 0
	case DepExternal:
		return validText(in.Party, 1, maxParty, false)
	}
	return false
}

// --- leitura -----------------------------------------------------------------

// depSelect recebe quem lê, para esconder o item de projeto fora do alcance.
func depSelect(user, root string) string {
	return `SELECT d.id, d.activity_id, d.kind,
	coalesce(ba.title, bp.title, d.external_party) AS target, coalesce(ba.project_id, bp.id, 0) AS target_project,
	coalesce(bu.display_name, bo.display_name, d.external_party) AS ball, coalesce(d.note, '') AS note,
	CASE WHEN d.kind = 'external' THEN CASE WHEN d.resolved_at IS NULL THEN 'waiting' ELSE 'ready' END
	     WHEN d.kind = 'project' THEN CASE WHEN bp.status = 'done' THEN 'ready'
	          WHEN bp.status IN ('cancelled', 'rejected') THEN 'orphan' ELSE 'waiting' END
	     WHEN ba.removed_at IS NOT NULL THEN 'orphan'
	     WHEN ba.status = 'done' THEN 'ready'
	     WHEN bap.status IN ('done', 'cancelled', 'rejected') THEN 'orphan'
	     ELSE 'waiting' END AS state,
	d.created_at AS since, d.version AS version, d.removed_at AS removed_at,
	(d.kind = 'project' AND NOT ` + Visible("bp", user, root) + ` OR d.kind = 'activity' AND NOT ` + Visible("bap", user, root) + `) AS hidden`
}

// conceal apaga o que não pode aparecer.
func (d *Dependency) conceal() {
	if d.Hidden {
		d.Target, d.Ball, d.ProjectID = "", "", 0
	}
}

const depFrom = ` FROM pmo.dependencies d
	JOIN pmo.activities a      ON a.id = d.activity_id
	LEFT JOIN pmo.activities ba ON ba.id = d.blocking_activity_id
	LEFT JOIN pmo.projects bap  ON bap.id = ba.project_id
	LEFT JOIN pmo.users bu      ON bu.id = ba.assignee_user_id
	LEFT JOIN pmo.projects bp   ON bp.id = d.blocking_project_id
	LEFT JOIN pmo.users bo      ON bo.id = bp.owner_user_id `

func (d *Dependency) dest() []any {
	return []any{&d.ID, &d.ActivityID, &d.Kind, &d.Target, &d.ProjectID, &d.Ball, &d.Note, &d.State, &d.Since, &d.Version, &d.RemovedAt, &d.Hidden}
}

// Dependencies lista as dependências das atividades do projeto, pela atividade.
func (s Store) Dependencies(ctx context.Context, viewer Actor, projectID int64) (map[int64][]Dependency, error) {
	return s.loadDeps(ctx, viewer, projectID, false)
}

// FullDependencies devolve também as removidas, para o dossiê (14.4).
func (s Store) FullDependencies(ctx context.Context, viewer Actor, projectID int64) (map[int64][]Dependency, error) {
	return s.loadDeps(ctx, viewer, projectID, true)
}

func (s Store) loadDeps(ctx context.Context, viewer Actor, projectID int64, removed bool) (map[int64][]Dependency, error) {
	rows, err := s.Pool.Query(ctx, depSelect("$2::bigint", "$3::boolean")+depFrom+`WHERE a.project_id = $1
		AND ($4 OR a.removed_at IS NULL AND d.removed_at IS NULL) ORDER BY d.id`, projectID, viewer.ID, viewer.BreakGlass, removed)
	if err != nil {
		return nil, err
	}
	out := map[int64][]Dependency{}
	var d Dependency
	_, err = pgx.ForEachRow(rows, d.dest(), func() error {
		d.conceal()
		out[d.ActivityID] = append(out[d.ActivityID], d)
		return nil
	})
	return out, err
}

// pendingDeps diz se a atividade ainda espera algum item: pendente, ou removido e encerrado sem concluir.
func pendingDeps(ctx context.Context, tx pgx.Tx, activityID int64) (bool, error) {
	var waiting bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM (`+depSelect("0::bigint", "true")+depFrom+`
		WHERE d.activity_id = $1 AND d.removed_at IS NULL) x WHERE x.state <> 'ready')`, activityID).Scan(&waiting)
	return waiting, err
}

// Blocked lista o que está travando atividades abertas de projetos ativos, do mais antigo ao mais novo.
func (s Store) Blocked(ctx context.Context, viewer Actor) ([]BlockedItem, error) {
	rows, err := s.Pool.Query(ctx, `SELECT * FROM (`+depSelect("$3::bigint", "$4::boolean")+`,
		a.title AS activity, u.display_name AS assignee, p.id AS own_id, p.title AS own_title, a.due_date`+depFrom+`
		JOIN pmo.projects p ON p.id = a.project_id
		JOIN pmo.users u    ON u.id = a.assignee_user_id
		WHERE d.removed_at IS NULL AND a.removed_at IS NULL AND a.status <> 'done'
		  AND p.status = ANY($1) AND NOT p.archived AND `+Visible("p", "$3::bigint", "$4::boolean")+`) x WHERE x.state <> 'ready' ORDER BY x.since, x.id LIMIT $2`, active, MaxList, viewer.ID, viewer.BreakGlass)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (BlockedItem, error) {
		var b BlockedItem
		err := row.Scan(append(b.dest(), &b.Activity, &b.Assignee, &b.OwnProjectID, &b.OwnProject, &b.Due)...)
		b.conceal()
		return b, err
	})
}

// --- gravação ----------------------------------------------------------------

// makesCycle diz se o item esperado já depende, direta ou indiretamente, da atividade.
// Esperar um projeto conta como esperar todas as atividades dele (S2).
func makesCycle(ctx context.Context, tx pgx.Tx, activityID int64, in DepInput) (bool, error) {
	var cycle bool
	err := tx.QueryRow(ctx, `WITH RECURSIVE reach(id) AS (
		SELECT id FROM pmo.activities WHERE removed_at IS NULL
			AND CASE WHEN $2 = 'activity' THEN id = $3 ELSE project_id = $3 END
		UNION
		SELECT n.id FROM reach r
		JOIN pmo.dependencies d ON d.activity_id = r.id AND d.removed_at IS NULL
		JOIN pmo.activities n   ON n.removed_at IS NULL
			AND (n.id = d.blocking_activity_id OR n.project_id = d.blocking_project_id))
		SELECT EXISTS (SELECT 1 FROM reach WHERE id = $1)`, activityID, in.Kind, in.TargetID).Scan(&cycle)
	return cycle, err
}

// depTarget confere se o item esperado existe, ainda está aberto e o ator pode abrir o projeto dele, e devolve o título para o histórico.
func depTarget(ctx context.Context, tx pgx.Tx, a Actor, in DepInput) (string, error) {
	var title string
	var err error
	switch in.Kind {
	case DepExternal:
		return in.Party, nil
	case DepProject:
		err = tx.QueryRow(ctx, `SELECT p.title FROM pmo.projects p WHERE p.id = $1 AND p.status = ANY($2) AND NOT p.archived
			AND `+Visible("p", "$3::bigint", "$4::boolean"), in.TargetID, active, a.ID, a.BreakGlass).Scan(&title)
	default:
		err = tx.QueryRow(ctx, `SELECT a.title FROM pmo.activities a JOIN pmo.projects p ON p.id = a.project_id
			WHERE a.id = $1 AND a.removed_at IS NULL AND a.status <> 'done' AND p.status = ANY($2)
			AND `+Visible("p", "$3::bigint", "$4::boolean"), in.TargetID, active, a.ID, a.BreakGlass).Scan(&title)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrInvalid
	}
	return title, err
}

// AddDependency registra o que a atividade espera. Só o responsável do projeto (D1 = A) ou o root.
func (s Store) AddDependency(ctx context.Context, a Actor, projectID, activityID int64, in DepInput) error {
	in = in.Clean()
	if !in.Valid() {
		return ErrInvalid
	}
	return s.changePlan(ctx, a, projectID, EvDepAdd, func(tx pgx.Tx, h planHistory) error {
		if h.status == StatusDraft {
			return ErrStatus // dependência só depois da aprovação
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, depLock); err != nil {
			return err
		}
		act, err := lockActivity(ctx, tx, projectID, activityID)
		if err != nil {
			return err
		}
		target, err := depTarget(ctx, tx, a, in)
		if err != nil {
			return err
		}
		if in.Kind != DepExternal {
			cycle, err := makesCycle(ctx, tx, activityID, in)
			if err != nil {
				return err
			}
			if cycle {
				return ErrCycle
			}
		}
		var n int
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT count(*), coalesce(bool_or($2::bigint > 0 AND kind = $3
				AND coalesce(blocking_activity_id, blocking_project_id) = $2), false)
			FROM pmo.dependencies WHERE activity_id = $1 AND removed_at IS NULL`,
			activityID, in.TargetID, in.Kind).Scan(&n, &exists); err != nil {
			return err
		}
		if exists {
			return ErrDepExists
		}
		if n >= maxDeps {
			return ErrDepLimit
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO pmo.dependencies
			(activity_id, kind, blocking_activity_id, blocking_project_id, external_party, note)
			VALUES ($1, $2, CASE WHEN $2 = 'activity' THEN $3::bigint END, CASE WHEN $2 = 'project' THEN $3::bigint END,
			        nullif($4, ''), nullif($5, '')) RETURNING id`,
			activityID, in.Kind, in.TargetID, in.Party, in.Note).Scan(&id); err != nil {
			return err
		}
		return h.add(ctx, tx, in.Note, depDetail(act, id, target))
	})
}

func depDetail(act Activity, id int64, target string) map[string]string {
	return map[string]string{"activity_id": idText(act.ID), "item": act.Title, "dependency_id": idText(id), "to_dependency": target}
}

// lockDep busca a dependência não removida da atividade e confere a versão vista na tela.
func lockDep(ctx context.Context, tx pgx.Tx, activityID, id int64, version int) (Dependency, error) {
	d := Dependency{ID: id}
	var resolved bool
	err := tx.QueryRow(ctx, `SELECT d.kind, coalesce(ba.title, bp.title, d.external_party), d.resolved_at IS NOT NULL, d.version
		FROM pmo.dependencies d
		LEFT JOIN pmo.activities ba ON ba.id = d.blocking_activity_id
		LEFT JOIN pmo.projects bp   ON bp.id = d.blocking_project_id
		WHERE d.id = $1 AND d.activity_id = $2 AND d.removed_at IS NULL FOR UPDATE OF d`, id, activityID).
		Scan(&d.Kind, &d.Target, &resolved, &d.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	if err == nil && d.Version != version {
		err = ErrItemChanged
	}
	if resolved {
		d.State = DepReady
	}
	return d, err
}

// RemoveDependency tira a dependência da tela; a linha e o histórico ficam (S3).
func (s Store) RemoveDependency(ctx context.Context, a Actor, projectID, activityID, id int64, version int) error {
	return s.changePlan(ctx, a, projectID, EvDepRemove, func(tx pgx.Tx, h planHistory) error {
		act, err := lockActivity(ctx, tx, projectID, activityID)
		if err != nil {
			return err
		}
		d, err := lockDep(ctx, tx, activityID, id, version)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.dependencies SET removed_at = now(), version = version + 1, updated_at = now()
			WHERE id = $1`, id); err != nil {
			return err
		}
		return h.add(ctx, tx, "", depDetail(act, id, d.Target))
	})
}

// checkResolve: resolve a dependência externa o responsável do projeto ou da atividade, e o root (D2 = A).
func checkResolve(m manager, s state, assignee int64) error {
	if s.archived || !contains(active, s.status) {
		return ErrStatus
	}
	if m.actor.BreakGlass || ownerOnly(m, s) == nil || (m.hasUpdateOwn && m.actor.ID == assignee) {
		return nil
	}
	return ErrNotAssignee
}

// ResolveDependency marca à mão uma dependência externa como resolvida.
func (s Store) ResolveDependency(ctx context.Context, a Actor, projectID, activityID, id int64, version int) error {
	d := map[string]string{"project_id": idText(projectID), "activity_id": idText(activityID)}
	return s.run(ctx, a, EvDepResolve, d, func(tx pgx.Tx) error {
		cur, err := lockProject(ctx, tx, projectID)
		if err != nil {
			return err
		}
		act, err := lockActivity(ctx, tx, projectID, activityID)
		if err != nil {
			return err
		}
		m, err := loadManager(ctx, tx, a, cur.approver)
		if err != nil {
			return err
		}
		if err := checkResolve(m, cur.state, act.AssigneeID); err != nil {
			return err
		}
		dep, err := lockDep(ctx, tx, activityID, id, version)
		if err != nil {
			return err
		}
		if dep.Kind != DepExternal {
			return ErrInvalid
		}
		if dep.State == DepReady {
			return ErrNoChange
		}
		if _, err := tx.Exec(ctx, `UPDATE pmo.dependencies SET resolved_at = now(), version = version + 1, updated_at = now()
			WHERE id = $1`, id); err != nil {
			return err
		}
		h := planHistory{a, projectID, cur.status, historyAction(EvDepResolve)}
		return h.add(ctx, tx, "", depDetail(act, id, dep.Target))
	})
}

// CanResolve diz à tela se o ator pode marcar dependência externa da atividade como resolvida.
func (r PlanRights) CanResolve(a Activity) bool { return checkResolve(r.m, r.s, a.AssigneeID) == nil }

// Release é uma atividade aberta que não espera mais por nada.
type Release struct {
	ProjectID, ActivityID, AssigneeID, LastDepID int64
}

// Released lista as atividades abertas em que todas as dependências foram resolvidas (alertas, 2.3).
func (s Store) Released(ctx context.Context) ([]Release, error) {
	rows, err := s.Pool.Query(ctx, `SELECT a.project_id, a.id, a.assignee_user_id, max(x.id)
		FROM (`+depSelect("0::bigint", "true")+depFrom+`WHERE d.removed_at IS NULL) x
		JOIN pmo.activities a ON a.id = x.activity_id AND a.removed_at IS NULL AND a.status <> 'done'
		JOIN pmo.projects p   ON p.id = a.project_id AND p.status = ANY($1) AND NOT p.archived
		GROUP BY a.project_id, a.id, a.assignee_user_id HAVING bool_and(x.state = 'ready')`, active)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Release])
}
