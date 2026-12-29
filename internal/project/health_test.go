package project

import (
	"testing"
	"time"

	"pmo-si/internal/settings"
)

// testLimits são os limites padrão da migração 0005.
var testLimits = settings.Health{StalledDays: 7, Tolerance: 10, SoonDays: 2}

func TestAssess(t *testing.T) {
	today := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	at := func(daysAgo int) time.Time { return time.Date(2026, 12, 21, 12, 0, 0, 0, Zone).AddDate(0, 0, -daysAgo) }
	ok := healthFacts{due: today.AddDate(0, 1, 0), lastUpdate: at(0)}
	with := func(change func(*healthFacts)) healthFacts { f := ok; change(&f); return f }
	cases := []struct {
		name    string
		f       healthFacts
		level   string
		reasons []string
	}{
		{"em dia", ok, HealthGreen, nil},
		{"prazo final hoje", with(func(f *healthFacts) { f.due = today }), HealthGreen, nil},
		{"prazo final ontem", with(func(f *healthFacts) { f.due = today.AddDate(0, 0, -1) }), HealthRed, []string{ReasonOverdue}},
		{"atividade atrasada", with(func(f *healthFacts) { f.late = 2 }), HealthRed, []string{ReasonLate}},
		{"6 dias sem atualização", with(func(f *healthFacts) { f.lastUpdate = at(6) }), HealthGreen, nil},
		{"7 dias sem atualização", with(func(f *healthFacts) { f.lastUpdate = at(7) }), HealthStalled, []string{ReasonStalled}},
		{"10 pontos abaixo", with(func(f *healthFacts) { f.weight, f.weightDue, f.weightDone = 100, 50, 40 }), HealthGreen, nil},
		{"11 pontos abaixo", with(func(f *healthFacts) { f.weight, f.weightDue, f.weightDone = 100, 50, 39 }), HealthYellow, []string{ReasonBehind}},
		{"adiantado", with(func(f *healthFacts) { f.weight, f.weightDone = 100, 80 }), HealthGreen, nil},
		{"vence logo sem início", with(func(f *healthFacts) { f.soon = 1 }), HealthYellow, []string{ReasonSoon}},
		{"atividade depois do prazo final", with(func(f *healthFacts) { f.afterDue = 1 }), HealthYellow, []string{ReasonAfterDue}},
		{"depois do prazo final e atrasada", with(func(f *healthFacts) { f.afterDue, f.late = 1, 1 }), HealthRed, []string{ReasonLate, ReasonAfterDue}},
		{"o mais grave vence", with(func(f *healthFacts) { f.late, f.soon, f.lastUpdate = 1, 1, at(30) }), HealthRed,
			[]string{ReasonLate, ReasonStalled, ReasonSoon}},
		{"parado antes de amarelo", with(func(f *healthFacts) { f.soon, f.lastUpdate = 1, at(8) }), HealthStalled,
			[]string{ReasonStalled, ReasonSoon}},
	}
	for _, c := range cases {
		h := assess(c.f, today, testLimits)
		if h.Level != c.level || len(h.Reasons) != len(c.reasons) {
			t.Errorf("%s: %+v, esperado %s %v", c.name, h, c.level, c.reasons)
			continue
		}
		for _, r := range c.reasons {
			if !h.Has(r) {
				t.Errorf("%s: falta o motivo %s", c.name, r)
			}
		}
	}
}

func TestAssessPercentages(t *testing.T) {
	today := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	h := assess(healthFacts{due: today, lastUpdate: today, weight: 8, weightDue: 4, weightDone: 2}, today, testLimits)
	if !h.HasPlan || h.Planned != 50 || h.Done != 25 {
		t.Errorf("percentuais: %+v", h)
	}
	if assess(healthFacts{due: today, lastUpdate: today}, today, testLimits).HasPlan {
		t.Error("sem atividades não há percentual (S2)")
	}
}
