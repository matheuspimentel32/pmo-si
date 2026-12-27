package itest

import (
	"context"
	"testing"

	"pmo-si/internal/auth"
	"pmo-si/internal/project"
	"pmo-si/internal/settings"
)

// extrasFlow cobre modelos (2.4), Jira (3.4) e troca do responsável.
func extrasFlow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	set, admin := settings.Store{Pool: p.app}, settings.Actor{ID: w.fab}

	// Modelos.
	list, err := set.Templates(ctx, true)
	w.ok(err)
	if len(list) != 3 {
		t.Fatalf("modelos iniciais: %d", len(list))
	}
	w.ok(set.SaveTemplate(ctx, admin, settings.Template{Name: "Teste", Stages: []string{"Um", "Dois"}, Active: true}))
	w.want("nome repetido", set.SaveTemplate(ctx, admin, settings.Template{Name: "TESTE", Stages: []string{"Um"}}), settings.ErrDuplicate)
	old := list[0]
	old.Active = false
	w.ok(set.SaveTemplate(ctx, admin, old))
	w.want("versão antiga", set.SaveTemplate(ctx, admin, old), settings.ErrChanged)
	w.want("não existe", set.SaveTemplate(ctx, admin, settings.Template{ID: 1 << 40, Name: "X", Stages: []string{"Y"}}), settings.ErrNotFound)
	id, err := w.st.Create(ctx, as(w.carla), project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: "Com modelo", Objective: "Objetivo", OwnerID: w.carla, ApproverID: w.ana, Due: w.due}, true)
	w.ok(err)
	tid := int64(count(t, p.app, `SELECT id FROM pmo.project_templates WHERE name = 'Teste'`))
	w.want("antes da aprovação", w.st.ApplyTemplate(ctx, as(w.carla), id, tid), project.ErrStatus)
	w.ok(w.st.Decide(ctx, as(w.ana), id, project.Approve, "Aprovado"))
	w.want("quem não conduz", w.st.ApplyTemplate(ctx, as(w.diego), id, tid), project.ErrNotManager)
	w.want("modelo desativado", w.st.ApplyTemplate(ctx, as(w.carla), id, old.ID), project.ErrInvalid)
	w.ok(w.st.ApplyTemplate(ctx, as(w.carla), id, tid))
	w.want("só uma vez", w.st.ApplyTemplate(ctx, as(w.carla), id, tid), project.ErrHasStages)
	pl, err := w.st.Plan(ctx, id)
	w.ok(err)
	if len(pl) != 2 || pl[0].Name != "Um" || pl[1].Name != "Dois" {
		t.Errorf("etapas do modelo: %+v", pl)
	}
	w.ok(w.st.MoveStage(ctx, as(w.carla), id, pl[1].ID, pl[1].Version, true))

	// Jira.
	w.ok(w.st.SetJiraKey(ctx, as(w.carla), id, " sec-12 "))
	w.want("igual", w.st.SetJiraKey(ctx, as(w.carla), id, "SEC-12"), project.ErrNoChange)
	w.want("inválida", w.st.SetJiraKey(ctx, as(w.carla), id, "x"), project.ErrInvalid)
	in := project.ActivityInput{StageID: pl[0].ID, Title: "Com ticket", AssigneeID: w.diego, Due: w.due, Jira: "sec-13"}
	w.ok(w.st.CreateActivity(ctx, as(w.carla), id, in))
	act := w.activities(id)["Com ticket"]
	pr, _, err := w.st.Get(ctx, id)
	w.ok(err)
	if pr.JiraKey != "SEC-12" || act.JiraKey != "SEC-13" {
		t.Errorf("chaves: %q %q", pr.JiraKey, act.JiraKey)
	}
	in.Jira = ""
	w.ok(w.st.UpdateActivity(ctx, as(w.carla), id, act.ID, act.Version, in))
	if h, err := w.st.History(ctx, w.root, id); err != nil || h[len(h)-1].Changes[0] != (project.Change{Field: "jira", From: "SEC-13", To: "—"}) {
		t.Errorf("histórico da retirada: %v", err)
	}
	mustFail(t, p.app, "chave fora do formato", `UPDATE pmo.projects SET jira_key = 'javascript:x' WHERE id = $1`, id)
	w.ok(set.SetJira(ctx, admin, "https://jira.example.com"))
	w.want("sem mudança", set.SetJira(ctx, admin, "https://jira.example.com/"), settings.ErrNoChange)
	mustFail(t, p.app, "endereço sem https", `UPDATE pmo.jira_settings SET base_url = 'http://x'`)

	// Troca do responsável: Carla sai, Ana (aprovadora) passa para Diego.
	const run = project.StatusInProgress
	denied := `SELECT count(*) FROM pmo.security_events WHERE event_type = 'project.change_owner' AND result = $1`
	d0, s0 := count(t, p.app, denied, "denied"), count(t, p.app, denied, "success")
	w.want("terceiro", w.st.ChangeOwner(ctx, as(w.diego), id, run, w.carla, w.diego, "Quero"), project.ErrNotApprover)
	w.want("para o aprovador", w.st.ChangeOwner(ctx, as(w.carla), id, run, w.carla, w.ana, "Motivo"), project.ErrSoD)
	w.want("sem o papel", w.st.ChangeOwner(ctx, as(w.carla), id, run, w.carla, w.fab, "Motivo"), project.ErrOwnerRole)
	w.want("sem motivo", w.st.ChangeOwner(ctx, as(w.carla), id, run, w.carla, w.diego, " "), project.ErrInvalid)
	w.want("substituto indica a si mesmo", w.st.ChangeOwner(ctx, as(w.bruno), id, run, w.carla, w.bruno, "Motivo"), project.ErrSelfAssign)
	w.ok(w.st.ChangeOwner(ctx, as(w.ana), id, run, w.carla, w.diego, "Carla saiu da equipe"))
	w.want("tela antiga", w.st.ChangeOwner(ctx, as(w.ana), id, run, w.carla, w.diego, "De novo"), project.ErrOwnerChanged)
	w.want("a anterior não conduz mais", w.st.CreateStage(ctx, as(w.carla), id, "X"), project.ErrNotManager)
	w.ok(w.st.CreateStage(ctx, as(w.diego), id, "Nova"))
	if d, s := count(t, p.app, denied, "denied")-d0, count(t, p.app, denied, "success")-s0; d != 4 || s != 1 {
		t.Errorf("eventos: %d recusas e %d trocas", d, s)
	}
}
