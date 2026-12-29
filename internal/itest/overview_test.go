package itest

import (
	"context"
	"testing"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/identity"
	"pmo-si/internal/overview"
	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

// overviewFlow cobre os indicadores da Administração (8.1): cada mudança move só o número dela.
func overviewFlow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	store := overview.Store{Pool: p.app}
	load := func() overview.Overview {
		t.Helper()
		o, err := store.Load(ctx)
		w.ok(err)
		return o
	}
	before := load()
	id, _, err := identity.Store{Pool: p.app}.CreateUser(ctx, identity.Actor{ID: w.fab},
		identity.UserInput{Subject: "visao.geral", DisplayName: "Visão Geral", Email: "visao.geral@example.com"})
	w.ok(err)
	rec := audit.PgRecorder{Pool: p.app}
	w.ok(rec.Record(ctx, audit.Event{ActorID: audit.ID(id), Type: audit.LoginFailure, Result: audit.Failure}))
	w.ok(rec.Record(ctx, audit.Event{ActorID: audit.ID(id), Type: audit.AccessDenied, Result: audit.Denied}))
	want := before
	want.Active++
	want.NoGroup++
	want.LoginFailuresDay++
	want.LoginFailuresWeek++
	want.DeniedWeek++
	// Toda recusa conta, não só access.denied; a do root gera dois eventos na mesma requisição e conta uma vez.
	w.ok(rec.Record(ctx, audit.Event{ActorID: audit.ID(id), Type: project.EvApprove, Result: audit.Denied}))
	want.DeniedWeek++
	req := audit.WithRequest(ctx, audit.Request{ID: "0123456789abcdef0123456789abcdef"})
	for _, typ := range []string{audit.BreakGlassUse, audit.AccessDenied} {
		w.ok(rec.Record(req, audit.Event{ActorID: audit.ID(w.root.ID), BreakGlass: true, Type: typ, Result: audit.Denied}))
	}
	want.DeniedWeek++
	if got := load(); got != want {
		t.Errorf("depois da conta nova: %+v, esperado %+v", got, want)
	}
	// Conta antiga que nunca entrou pede revisão; o login tira da lista.
	if _, err := p.mig.Exec(ctx, `UPDATE pmo.users SET created_at = now() - interval '91 days' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	want.Unused++
	if got := load(); got != want {
		t.Errorf("sem login há 90 dias: %+v, esperado %+v", got, want)
	}
	w.ok(rec.Record(ctx, audit.Event{ActorID: audit.ID(id), Type: audit.LoginSuccess, Result: audit.Success}))
	want.Unused--
	if got := load(); got != want {
		t.Errorf("depois do login: %+v, esperado %+v", got, want)
	}
	if u, _, err := (identity.Store{Pool: p.app}).GetUser(ctx, id); err != nil || u.LastLogin == nil {
		t.Errorf("último login: %+v %v", u, err)
	}
	ret, err := store.Retention(ctx)
	w.ok(err)
	if ret.Total == 0 || ret.Oldest == nil {
		t.Errorf("retenção: %+v", ret)
	}
	roles, err := rbac.Resolver{Pool: p.app}.RolePermissions(ctx)
	w.ok(err)
	if len(roles) != 5 || roles[4].Role != "admin" || len(roles[4].Perms) == 0 {
		t.Errorf("papéis: %+v", roles)
	}
}
