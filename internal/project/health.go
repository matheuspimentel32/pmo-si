package project

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"pmo-si/internal/settings"
)

// Saúde automática (funcionalidade 1.6, plano F1.6, spec §7). Calculada na leitura, nada é gravado.

// Saúdes, da mais grave à melhor. "" = sem saúde (só projeto em andamento tem: D2 = A).
const (
	HealthRed     = "red"
	HealthStalled = "stalled"
	HealthYellow  = "yellow"
	HealthGreen   = "green"
)

// HealthLevels são as saúdes, na ordem do filtro.
var HealthLevels = []string{HealthRed, HealthStalled, HealthYellow, HealthGreen}

// ValidHealth diz se o filtro de saúde é aceito ("" = todas).
func ValidHealth(s string) bool { return s == "" || contains(HealthLevels, s) }

// Motivos da saúde (final da chave do dicionário health.reason.*).
const (
	ReasonOverdue  = "overdue"
	ReasonLate     = "late"
	ReasonStalled  = "stalled"
	ReasonBehind   = "behind"
	ReasonSoon     = "soon"
	ReasonAfterDue = "after_due"
)

// healthFacts são os números do projeto usados nas regras.
type healthFacts struct {
	due        time.Time
	lastUpdate time.Time
	late       int // atividades vencidas e não concluídas
	soon       int // atividades sem início que vencem logo
	afterDue   int // atividades não concluídas com prazo depois do prazo final do projeto
	weight     int // peso total
	weightDue  int // peso das que tinham prazo até hoje
	weightDone int
}

// HealthReason é um motivo; Count é a quantidade de atividades ou de dias (0 = não se aplica).
type HealthReason struct {
	Key   string
	Count int
}

// Health é a saúde de um projeto em andamento.
type Health struct {
	Level   string
	Reasons []HealthReason
	HasPlan bool // há atividades: Planned e Done valem
	Planned int  // % do peso com prazo até hoje
	Done    int  // % do peso concluído
}

// OK diz se o projeto não precisa de atenção.
func (h Health) OK() bool { return h.Level == "" || h.Level == HealthGreen }

// Has diz se a saúde tem o motivo.
func (h Health) Has(key string) bool {
	for _, r := range h.Reasons {
		if r.Key == key {
			return true
		}
	}
	return false
}

// add registra o motivo e o nível, sem trocar um nível mais grave já escolhido (D1 = A).
func (h *Health) add(level, key string, count int) {
	if h.Level == "" {
		h.Level = level
	}
	h.Reasons = append(h.Reasons, HealthReason{key, count})
}

// assess aplica as regras, da mais grave à mais leve.
func assess(f healthFacts, today time.Time, lim settings.Health) Health {
	h := Health{HasPlan: f.weight > 0}
	if h.HasPlan {
		h.Planned, h.Done = f.weightDue*100/f.weight, f.weightDone*100/f.weight
	}
	if f.due.Before(today) {
		h.add(HealthRed, ReasonOverdue, 0)
	}
	if f.late > 0 {
		h.add(HealthRed, ReasonLate, f.late)
	}
	if idle := int(today.Sub(Today(f.lastUpdate)).Hours() / 24); idle >= lim.StalledDays {
		h.add(HealthStalled, ReasonStalled, idle)
	}
	// Conta com o peso, e não com o percentual arredondado, para o limite ser exato.
	if (f.weightDue-f.weightDone)*100 > lim.Tolerance*f.weight {
		h.add(HealthYellow, ReasonBehind, 0)
	}
	if f.soon > 0 {
		h.add(HealthYellow, ReasonSoon, f.soon)
	}
	if f.afterDue > 0 {
		h.add(HealthYellow, ReasonAfterDue, f.afterDue)
	}
	if h.Level == "" {
		h.Level = HealthGreen
	}
	return h
}

// Healths calcula a saúde dos projetos em andamento da lista. Os demais ficam fora do mapa.
func (s Store) Healths(ctx context.Context, projects []Project) (map[int64]Health, error) {
	out := map[int64]Health{}
	var ids []int64
	for _, p := range projects {
		if p.Status == StatusInProgress && !p.Archived {
			ids = append(ids, p.ID)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	lim, err := settings.Store{Pool: s.Pool}.GetHealth(ctx)
	if err != nil {
		return nil, err
	}
	today := Today(s.now())
	rows, err := s.Pool.Query(ctx, `SELECT p.id, p.due_date,
		COALESCE((SELECT max(h.occurred_at) FROM pmo.project_history h WHERE h.project_id = p.id), p.created_at),
		x.late, x.soon, x.after_due, x.weight, x.weight_due, x.weight_done
		FROM pmo.projects p
		CROSS JOIN LATERAL (
			SELECT count(*) FILTER (WHERE a.status <> 'done' AND a.due_date < $2::date) AS late,
			       count(*) FILTER (WHERE a.status = 'todo' AND a.due_date BETWEEN $2::date AND $3::date) AS soon,
			       count(*) FILTER (WHERE a.status <> 'done' AND a.due_date > p.due_date) AS after_due,
			       COALESCE(sum(a.weight), 0) AS weight,
			       COALESCE(sum(a.weight) FILTER (WHERE a.due_date <= $2::date), 0) AS weight_due,
			       COALESCE(sum(a.weight) FILTER (WHERE a.status = 'done'), 0) AS weight_done
			FROM pmo.activities a WHERE a.project_id = p.id AND a.removed_at IS NULL) x
		WHERE p.id = ANY($1)`, ids, today, today.AddDate(0, 0, lim.SoonDays))
	if err != nil {
		return nil, err
	}
	var id int64
	var f healthFacts
	_, err = pgx.ForEachRow(rows, []any{&id, &f.due, &f.lastUpdate, &f.late, &f.soon, &f.afterDue, &f.weight, &f.weightDue, &f.weightDone},
		func() error {
			out[id] = assess(f, today, lim)
			return nil
		})
	return out, err
}
