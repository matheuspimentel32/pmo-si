package itest

import (
	"context"
	"errors"
	"testing"

	"pmo-si/internal/auth"
	"pmo-si/internal/project"
	"pmo-si/internal/settings"
)

// snapshotFlow cobre o plano F2.1: retratos imutáveis e limites da saúde.
func snapshotFlow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	st := project.Store{Pool: p.app}
	for range 2 { // refazer no mesmo dia não duplica
		if err := st.TakeSnapshots(ctx); err != nil {
			t.Fatal(err)
		}
	}
	activeN := count(t, p.app, `SELECT count(*) FROM pmo.projects WHERE status IN ('in_progress', 'paused', 'blocked', 'pending_acceptance')`)
	if n := count(t, p.app, `SELECT count(*) FROM pmo.project_snapshots
		WHERE snapshot_date = (now() AT TIME ZONE 'America/Sao_Paulo')::date`); n != activeN || n == 0 {
		t.Errorf("fotos de hoje: %d, projetos ativos: %d", n, activeN)
	}
	id := int64(count(t, p.app, `SELECT id FROM pmo.projects WHERE title = 'Implantação de MFA na VPN'`))
	recent, err := st.RecentSnapshots(ctx, []int64{id, 1 << 40})
	if err != nil || len(recent) != 1 || len(recent[id]) == 0 {
		t.Errorf("retratos do Início: %+v %v", recent, err)
	}
	snaps, err := st.Snapshots(ctx, id)
	if err != nil || len(snaps) != 21 || !snaps[0].Day.Before(snaps[20].Day) {
		t.Fatalf("20 fotos do seed mais a de hoje: %d %v", len(snaps), err)
	}
	if s := snaps[20]; s.Total != 6 || s.Planned != 3 || s.Done != 1 {
		t.Errorf("foto de hoje: %+v", s)
	}
	mustFail(t, p.app, "mudar foto antiga", `UPDATE pmo.project_snapshots SET done_weight = 0 WHERE snapshot_date < current_date - 2`)
	mustFail(t, p.app, "apagar foto", `DELETE FROM pmo.project_snapshots`)
	mustFail(t, p.mig, "apagar foto pelo migrador", `DELETE FROM pmo.project_snapshots`)

	fabio, _, err := users.BySubject(ctx, "fabio.lins")
	if err != nil {
		t.Fatal(err)
	}
	set, admin := settings.Store{Pool: p.app}, settings.Actor{ID: fabio.ID}
	old, err := set.GetHealth(ctx)
	if err != nil || old != (settings.Health{StalledDays: 7, Tolerance: 10, SoonDays: 2}) {
		t.Fatalf("padrão: %+v %v", old, err)
	}
	if err := set.SetHealth(ctx, admin, old); !errors.Is(err, settings.ErrNoChange) {
		t.Errorf("sem mudança: %v", err)
	}
	if err := set.SetHealth(ctx, admin, settings.Health{}); !errors.Is(err, settings.ErrInvalid) {
		t.Errorf("inválido: %v", err)
	}
	if err := set.SetHealth(ctx, admin, settings.Health{StalledDays: 7, Tolerance: 100, SoonDays: 30}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'params.health.update'
		AND detail->>'from_tolerance' = '10' AND detail->>'to_tolerance' = '100' AND NOT detail ? 'to_stalled_days'`); n != 1 {
		t.Errorf("evento com o antes e o depois: %d", n)
	}
	if err := set.SetHealth(ctx, admin, old); err != nil {
		t.Fatal(err)
	}
}
