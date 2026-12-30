package itest

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"pmo-si/internal/auth"
	"pmo-si/internal/notify"
	"pmo-si/internal/project"
	"pmo-si/internal/seed"
)

// acceptanceFlow cobre a 14.2.
func acceptanceFlow(t *testing.T, p pools, users auth.PgUsers, creds []seed.Credential) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	const kind, run, wait, done = project.KindAcceptance, project.StatusInProgress, project.StatusAcceptance, project.StatusDone
	get := func(id int64) project.Project {
		t.Helper()
		pr, _, err := w.st.Get(ctx, id)
		w.ok(err)
		return pr
	}
	last := func(id int64) project.HistoryEntry {
		t.Helper()
		hist, err := w.st.History(ctx, w.root, id)
		w.ok(err)
		return hist[len(hist)-1]
	}
	events := func(ty, result string, id int64) int {
		t.Helper()
		return count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = $1 AND result = $2 AND detail->>'project_id' = $3`, ty, result, itoa(id))
	}
	send := func(a project.Actor, id int64, reason string) error {
		return w.st.RequestAcceptance(ctx, a, id, run, reason, 0)
	}
	decide := func(a project.Actor, id int64, ok bool, reason string) error {
		return w.st.DecideRequest(ctx, a, id, w.pending(id, kind).ID, kind, ok, reason)
	}

	t.Run("enviar, devolver, enviar de novo e aceitar", func(t *testing.T) {
		id, acts := w.project("F14.2: aceite", "Pronta", "Aberta")
		a := acts["Pronta"]
		w.ok(w.st.SetActivityStatus(ctx, as(w.diego), id, a.ID, a.Version, project.StatusChange{Status: project.ActivityDone, Reason: "Feito"}))
		w.want("aprovador envia", send(as(w.ana), id, "Motivo"), project.ErrNotManager)
		w.want("atividade aberta sem justificativa", send(as(w.carla), id, ""), project.ErrOpenActivities)
		w.want("tela antiga", w.st.RequestAcceptance(ctx, as(w.carla), id, "paused", "Motivo", 0), project.ErrStatus)
		w.ok(send(as(w.carla), id, "O resto foi dispensado"))
		if h := last(id); get(id).Status != wait || h.Action != "acceptance_request" || h.OpenAtDone != "1" || h.Reason != "O resto foi dispensado" || h.ActorName != "Carla Nunes" {
			t.Errorf("envio: %s, %+v", get(id).Status, h)
		}
		asks, err := w.st.PendingRequests(ctx, as(w.ana))
		w.ok(err)
		i := slices.IndexFunc(asks, func(r project.PendingRequest) bool { return r.Project.ID == id })
		if i < 0 || asks[i].Kind != kind || len(asks[i].OpenItems) != 1 || asks[i].OpenItems[0].Title != "Aberta" || asks[i].Reason != "O resto foi dispensado" {
			t.Errorf("quem decide vê a justificativa e as atividades abertas: %+v", asks)
		}
		w.want("responsável aceita", decide(as(w.carla), id, true, "Motivo"), project.ErrNotApprover)
		w.want("sem comentário", decide(as(w.ana), id, true, ""), project.ErrInvalid)
		w.ok(decide(as(w.ana), id, false, "Falta o relatório"))
		if h := last(id); get(id).Status != run || h.Action != "acceptance_refuse" || h.Reason != "Falta o relatório" {
			t.Errorf("devolução: %s, %+v", get(id).Status, h)
		}
		w.ok(send(as(w.carla), id, "Relatório incluído"))
		w.ok(decide(as(w.bruno), id, true, "Conferido"))
		if h := last(id); get(id).Status != done || h.Action != "acceptance_approve" || h.ActorName != "Bruno Teles" || !h.Substitute || h.Reason != "Conferido" {
			t.Errorf("aceite: %s, %+v", get(id).Status, h)
		}
		if events("project.acceptance_request", "success", id) != 2 || events("project.acceptance_request", "denied", id) != 2 ||
			events("project.acceptance_refuse", "success", id) != 1 || events("project.acceptance_approve", "success", id) != 1 || events("project.acceptance_approve", "denied", id) != 1 {
			t.Error("envios, decisões e recusas na trilha")
		}
		// S6: reaberto, precisa de novo aceite.
		w.ok(w.st.Act(ctx, as(w.carla), id, project.OpReopen, done, "Faltou um item"))
		w.finish(w.carla, id, "Agora sim")
	})

	t.Run("aguardando aceite, o projeto não muda", func(t *testing.T) {
		id, acts := w.project("F14.2: parado", "A")
		pr, a := get(id), acts["A"]
		w.ok(w.st.SetReference(ctx, as(w.carla), id, "PAR-1"))
		pl, err := w.st.Plan(ctx, id)
		w.ok(err)
		w.ok(send(as(w.carla), id, "Motivo do envio"))
		in := project.EditInput{Title: "Outro", Objective: "Outro", Details: project.NotApplicable()}
		edit, _, err := w.st.Get(ctx, id)
		w.ok(err)
		det, err := w.st.Details(ctx, id)
		w.ok(err)
		tag := project.EditInput{Title: edit.Title, Objective: edit.Objective, Details: det}.Tag()
		for name, err := range map[string]error{
			"pausar":              w.st.Act(ctx, as(w.carla), id, project.OpPause, wait, "Motivo"),
			"cancelar":            w.st.Act(ctx, as(w.ana), id, project.OpCancel, wait, "Motivo"),
			"arquivar":            w.st.Act(ctx, as(w.carla), id, project.OpArchive, wait, ""),
			"editar":              w.st.Edit(ctx, as(w.carla), id, tag, in, "Motivo"),
			"pedir prazo":         w.st.RequestDue(ctx, as(w.carla), id, project.DueInput{SeenStatus: wait, SeenDue: w.due, Due: pr.Due.AddDate(0, 1, 0).Format("2006-01-02"), Reason: "Motivo"}),
			"trocar responsável":  w.st.ChangeOwner(ctx, as(w.carla), id, wait, w.carla, w.diego, "Motivo"),
			"trocar aprovador":    w.st.ChangeApprover(ctx, w.root, id, wait, w.ana, w.bruno, "Motivo"),
			"criar etapa":         w.st.CreateStage(ctx, as(w.carla), id, "Nova"),
			"criar atividade":     w.st.CreateActivity(ctx, as(w.carla), id, project.ActivityInput{StageID: pl[0].ID, Title: "X", AssigneeID: w.diego, Due: w.due}),
			"remover atividade":   w.st.RemoveActivity(ctx, as(w.carla), id, a.ID, a.Version, "Motivo"),
			"concluir atividade":  w.st.SetActivityStatus(ctx, as(w.diego), id, a.ID, a.Version, project.StatusChange{Status: project.ActivityDone, Reason: "Feito"}),
			"criar dependência":   w.st.AddDependency(ctx, as(w.carla), id, a.ID, project.DepInput{Kind: project.DepExternal, Party: "Fornecedor"}),
			"mudar referência":    w.st.SetReference(ctx, as(w.carla), id, "PAR-2"),
			"root cria etapa":     w.st.CreateStage(ctx, w.root, id, "Nova"),
			"enviar de novo":      w.st.RequestAcceptance(ctx, as(w.carla), id, wait, "Motivo", 0),
			"enviar, tela antiga": send(as(w.carla), id, "Motivo"),
		} {
			w.want(name, err, project.ErrStatus)
		}
		w.ok(w.st.AddComment(ctx, as(w.carla), id, "Comentário continua possível"))
		mustFail(t, p.app, "concluir sem aceite", `UPDATE pmo.projects SET status = 'done' WHERE id = $1`, id)
		r := w.pending(id, kind)
		w.want("aprovador retira", w.st.WithdrawRequest(ctx, as(w.ana), id, r.ID, kind), project.ErrNotAuthorOfAsk)
		w.ok(w.st.WithdrawRequest(ctx, as(w.carla), id, r.ID, kind))
		if h := last(id); get(id).Status != run || h.Action != "acceptance_withdraw" {
			t.Errorf("retirada: %s %+v", get(id).Status, h)
		}
		mustFail(t, p.app, "em andamento direto a concluído", `UPDATE pmo.projects SET status = 'done' WHERE id = $1`, id)
	})

	t.Run("a root não aceita o que ela enviou", func(t *testing.T) {
		id, _ := w.project("F14.2: root")
		w.ok(send(w.root, id, ""))
		w.want("root aceita", decide(w.root, id, true, "Motivo"), project.ErrSoD)
		if get(id).Status != wait || events("project.acceptance_approve", "denied", id) != 1 {
			t.Error("a recusa fica na trilha e o projeto continua aguardando")
		}
		w.accept(id)
	})

	t.Run("listas, relatório, resumo e alerta", func(t *testing.T) {
		id, _ := w.project("F14.2: listas", "Aberta no relatório")
		w.ok(send(as(w.carla), id, "Motivo do envio"))
		list, err := w.st.List(ctx, project.ListFilter{Status: wait, Viewer: as(w.fab)})
		w.ok(err)
		if !slices.ContainsFunc(list, func(x project.Project) bool { return x.ID == id }) {
			t.Error("filtro Aguardando aceite")
		}
		rep, err := w.st.ActivityReport(ctx, w.root)
		w.ok(err)
		if !slices.ContainsFunc(rep, func(a project.MyActivity) bool { return a.ProjectID == id && a.ProjectStatus == wait }) {
			t.Error("relatório de atividades")
		}
		alerts := notify.Store{Pool: p.app, Projects: w.st}
		for range 2 {
			w.ok(alerts.Approvals(ctx))
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.outbox WHERE kind = 'approval' AND items->0->>'event' = 'acceptance_approval' AND items->0->>'project_id' = $1`, itoa(id)); n != 2 {
			t.Errorf("alerta ao aprovador e ao substituto, uma vez cada: %d", n)
		}
		w.accept(id)
	})

	t.Run("pela tela", func(t *testing.T) {
		s := newSite(t, p, users, creds)
		if _, err := p.app.Exec(ctx, `UPDATE pmo.users SET failed_logins = 0, locked_until = NULL`); err != nil {
			t.Fatal(err)
		}
		id, _ := w.project("F14.2: tela")
		path := "/projetos/" + itoa(id)
		carla, ana := s.login("carla.nunes"), s.login("ana.prado")
		if code, _ := carla.post(path+"/acao", url.Values{"op": {"complete"}, "seen": {run}, "reason": {"Fim"}}); code != http.StatusForbidden || get(id).Status != run || events("project.complete", "denied", id) != 1 {
			t.Errorf("conclusão direta: %d, %s", code, get(id).Status)
		}
		if code, _ := carla.post(path+"/pedidos/aceite", url.Values{"seen": {run}}); code != http.StatusSeeOther || get(id).Status != wait {
			t.Fatalf("enviar: %d", code)
		}
		decision := path + "/pedidos/" + itoa(w.pending(id, kind).ID) + "/decidir"
		form := func() url.Values {
			return url.Values{"kind": {kind}, "decision": {"approve"}, "reason": {"Conferido"}}
		}
		if code, _ := carla.post(decision, form()); code != http.StatusForbidden || get(id).Status != wait {
			t.Errorf("o responsável não chega a Concluído sozinho: %d, %s", code, get(id).Status)
		}
		if _, body := ana.get("/aprovacoes"); !strings.Contains(body, decision) {
			t.Error("a entrega aparece em Aprovações")
		}
		for _, screen := range []string{"/projetos?status=pending_acceptance", "/relatorios/projetos.csv?status=pending_acceptance", "/painel"} {
			if _, body := ana.get(screen); !strings.Contains(body, "Aguardando aceite") {
				t.Errorf("%s sem Aguardando aceite", screen)
			}
		}
		if code, _ := ana.post(decision, form()); code != http.StatusSeeOther || get(id).Status != done {
			t.Errorf("aceitar: %d, %s", code, get(id).Status)
		}
	})
}
