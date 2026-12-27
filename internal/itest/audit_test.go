package itest

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/identity"
	"pmo-si/internal/project"
	"pmo-si/internal/settings"
)

// auditFlow cobre a trilha de auditoria (8.2): origem em toda gravação, gravidade e filtros.
func auditFlow(t *testing.T, p pools, users auth.PgUsers) {
	w := newWorld(t, p, users)
	set := settings.Store{Pool: p.app}
	req := audit.Request{ID: strings.Repeat("c3", 16), IP: netip.MustParseAddr("192.0.2.44"), Method: "POST", Path: "/x", UserAgent: "teste"}
	ctx := audit.WithRequest(context.Background(), req)

	// Os quatro pacotes que gravam eventos levam a mesma origem.
	w.ok(audit.PgRecorder{Pool: p.app}.Record(ctx, audit.Event{ActorID: audit.ID(w.carla), Type: audit.AccessDenied, Result: audit.Denied}))
	h, err := set.GetHealth(ctx)
	w.ok(err)
	h.SoonDays = (h.SoonDays + 1) % 30
	w.ok(set.SetHealth(ctx, settings.Actor{ID: w.fab}, h))
	_, _, err = identity.Store{Pool: p.app}.CreateGroup(ctx, identity.Actor{ID: w.fab}, identity.GroupInput{Name: "Grupo da trilha"})
	w.ok(err)
	id, _ := w.project("Projeto da trilha")
	if err := w.st.Act(ctx, as(w.fab), id, project.OpPause, project.StatusInProgress, "Motivo"); !project.IsDenied(err) {
		t.Errorf("administrador pausou: %v", err) // a recusa é gravada fora da transação, também com a origem
	}
	list := func(f settings.EventFilter) []settings.Event {
		t.Helper()
		ev, err := set.Events(context.Background(), f, 1000)
		w.ok(err)
		return ev
	}
	got := map[string]string{}
	for _, e := range list(settings.EventFilter{RequestID: req.ID}) {
		if e.SourceIP != "192.0.2.44" || e.Method != "POST" || e.Path != "/x" || e.UserAgent != "teste" {
			t.Errorf("origem: %+v", e)
		}
		got[e.Type] = e.Severity
	}
	for typ, sev := range map[string]string{"access.denied": "critical", "params.health.update": "warning", "identity.group.create": "warning", "project.pause": "critical"} {
		if got[typ] != sev {
			t.Errorf("%s: gravidade %q, esperado %q", typ, got[typ], sev)
		}
	}

	// Cada filtro devolve só o que pediu, e alguma coisa.
	now := time.Now()
	for name, c := range map[string]struct {
		f     settings.EventFilter
		match func(settings.Event) bool
	}{
		"IP":        {settings.EventFilter{IP: req.IP}, func(e settings.Event) bool { return e.SourceIP == "192.0.2.44" }},
		"pessoa":    {settings.EventFilter{ActorID: w.carla}, func(e settings.Event) bool { return e.ActorID == w.carla }},
		"gravidade": {settings.EventFilter{Severity: "critical"}, func(e settings.Event) bool { return e.Severity == "critical" }},
		"período":   {settings.EventFilter{From: now.Add(-time.Minute), Until: now.Add(time.Minute)}, func(e settings.Event) bool { return e.At.After(now.Add(-time.Minute)) }},
	} {
		ev := list(c.f)
		if len(ev) == 0 || slices.ContainsFunc(ev, func(e settings.Event) bool { return !c.match(e) }) {
			t.Errorf("filtro por %s: %d eventos, algum fora do filtro ou nenhum", name, len(ev))
		}
	}
	if n := len(list(settings.EventFilter{Until: now.Add(-24 * time.Hour)})); n != 0 {
		t.Errorf("período antes dos testes: %d", n)
	}
	actors, err := set.EventActors(ctx)
	w.ok(err)
	if !slices.ContainsFunc(actors, func(a settings.EventActor) bool { return a.ID == w.carla }) {
		t.Error("a pessoa não está no filtro")
	}

	// O banco recusa origem fora do formato e gravidade informada.
	mustFail(t, p.app, "gravidade informada", `INSERT INTO pmo.security_events (event_type, result, severity) VALUES ('auth.login', 'success', 'info')`)
	mustFail(t, p.app, "requisição fora do formato", `INSERT INTO pmo.security_events (event_type, result, request_id) VALUES ('auth.login', 'success', 'x')`)
	mustFail(t, p.app, "trocar o IP de um evento", `UPDATE pmo.security_events SET source_ip = NULL WHERE request_id = $1`, req.ID)
}
