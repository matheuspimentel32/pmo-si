package itest

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"pmo-si/internal/auth"
	"pmo-si/internal/notify"
	"pmo-si/internal/project"
	"pmo-si/internal/seed"
)

// forceDue põe o prazo na data da expressão SQL (só trecho fixo do teste) sem passar pelo pedido, para simular o tempo passando.
// Só o dono do schema consegue, desligando o gatilho; a aplicação não.
func (p pools) forceDue(t *testing.T, id int64, date string) {
	t.Helper()
	ctx := context.Background()
	tx, err := p.mig.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, sql := range []string{`ALTER TABLE pmo.projects DISABLE TRIGGER projects_guard_update`,
		`UPDATE pmo.projects SET due_date = ` + date + ` WHERE id = ` + itoa(id), `ALTER TABLE pmo.projects ENABLE TRIGGER projects_guard_update`} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

// askDue pede outro prazo em nome de Carla e devolve o pedido.
func (w world) askDue(id int64, due string, named int64) project.Request {
	w.t.Helper()
	ctx := context.Background()
	pr, _, err := w.st.Get(ctx, id)
	w.ok(err)
	w.ok(w.st.RequestDue(ctx, as(w.carla), id, project.DueInput{SeenStatus: pr.Status, SeenDue: pr.Due.Format(time.DateOnly),
		Due: due, Reason: "Fornecedor atrasou", Named: named}))
	return *w.pending(id, project.KindDue)
}

func (w world) pending(id int64, kind string) *project.Request {
	w.t.Helper()
	list, err := w.st.Requests(context.Background(), w.root, id)
	w.ok(err)
	return project.PendingOf(list, kind)
}

// changeDue muda o prazo pelo caminho inteiro: Carla pede e Ana aprova.
func (w world) changeDue(id int64, due string) {
	w.t.Helper()
	r := w.askDue(id, due, 0)
	w.ok(w.st.DecideRequest(context.Background(), as(w.ana), id, r.ID, project.KindDue, true, "De acordo"))
}

// accept aceita a entrega em nome de Ana.
func (w world) accept(id int64) {
	w.t.Helper()
	w.ok(w.st.DecideRequest(context.Background(), as(w.ana), id, w.pending(id, project.KindAcceptance).ID, project.KindAcceptance, true, "Entrega conferida"))
}

// finish conclui o projeto pelo caminho inteiro: o responsável envia e Ana aceita.
func (w world) finish(owner, id int64, reason string) {
	w.t.Helper()
	w.ok(w.st.RequestAcceptance(context.Background(), as(owner), id, project.StatusInProgress, reason, 0))
	w.accept(id)
}

// dueRequestFlow cobre a 14.1.
func dueRequestFlow(t *testing.T, p pools, users auth.PgUsers, creds []seed.Credential) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	const kind, run = project.KindDue, project.StatusInProgress
	today := project.Today(time.Now())
	later, sooner := today.AddDate(0, 2, 0).Format(time.DateOnly), today.AddDate(0, 0, 10).Format(time.DateOnly)
	get := func(id int64) project.Project {
		t.Helper()
		pr, _, err := w.st.Get(ctx, id)
		w.ok(err)
		return pr
	}
	due := func(id int64) string { t.Helper(); return get(id).Due.Format(time.DateOnly) }
	events := func(ty, result string, id int64) int {
		t.Helper()
		return count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = $1 AND result = $2 AND detail->>'project_id' = $3`, ty, result, itoa(id))
	}
	last := func(id int64) project.HistoryEntry {
		t.Helper()
		hist, err := w.st.History(ctx, w.root, id)
		w.ok(err)
		return hist[len(hist)-1]
	}
	decide := func(who int64, id, req int64, ok bool) error {
		return w.st.DecideRequest(ctx, as(who), id, req, kind, ok, "Motivo da decisão")
	}
	in := func(d string) project.DueInput {
		return project.DueInput{SeenStatus: run, SeenDue: w.due, Due: d, Reason: "Fornecedor atrasou"}
	}

	t.Run("pedir não muda o prazo; aprovar muda e guarda a linha de base", func(t *testing.T) {
		id, _ := w.project("F14.1: aprovar")
		base := *get(id).Baseline
		for name, c := range map[string]struct {
			who  project.Actor
			in   project.DueInput
			want error
		}{
			"sem motivo":        {as(w.carla), project.DueInput{SeenStatus: run, SeenDue: w.due, Due: later}, project.ErrInvalid},
			"no passado":        {as(w.carla), in(today.AddDate(0, 0, -1).Format(time.DateOnly)), project.ErrInvalid},
			"mesmo prazo":       {as(w.carla), in(w.due), project.ErrNoChange},
			"quem não conduz":   {as(w.diego), in(later), project.ErrNotManager},
			"aprovador":         {as(w.ana), in(later), project.ErrNotManager},
			"tela antiga":       {as(w.carla), project.DueInput{SeenStatus: run, SeenDue: later, Due: sooner, Reason: "Motivo"}, project.ErrDueChanged},
			"indica a si mesmo": {as(w.carla), project.DueInput{SeenStatus: run, SeenDue: w.due, Due: later, Reason: "Motivo", Named: w.carla}, project.ErrNamedPerson},
			"indica sem papel":  {as(w.carla), project.DueInput{SeenStatus: run, SeenDue: w.due, Due: later, Reason: "Motivo", Named: w.diego}, project.ErrNamedPerson},
		} {
			w.want(name, w.st.RequestDue(ctx, c.who, id, c.in), c.want)
		}
		r := w.askDue(id, later, 0)
		if due(id) != w.due || r.Reason != "Fornecedor atrasou" || r.Requester != "Carla Nunes" || r.DueTo.Format(time.DateOnly) != later {
			t.Errorf("com o pedido pendente, vale o prazo atual: %s, %+v", due(id), r)
		}
		w.want("segundo pedido", w.st.RequestDue(ctx, as(w.carla), id, in(sooner)), project.ErrRequestPending)
		w.want("responsável decide", decide(w.carla, id, r.ID, true), project.ErrNotApprover)
		w.want("quem não aprova decide", decide(w.diego, id, r.ID, true), project.ErrNotApprover)
		w.want("sem motivo", w.st.DecideRequest(ctx, as(w.ana), id, r.ID, kind, true, ""), project.ErrInvalid)
		w.want("pedido de outro projeto", decide(w.ana, id+1, r.ID, true), project.ErrNotFound)
		w.ok(decide(w.ana, id, r.ID, true))
		if pr := get(id); due(id) != later || !pr.Baseline.Equal(base) || pr.Slip() <= 0 {
			t.Errorf("aprovado: prazo %s, linha de base %v, desvio %d", due(id), pr.Baseline, pr.Slip())
		}
		h := last(id)
		by := slices.ContainsFunc(h.Changes, func(c project.Change) bool { return c.Field == "requested_by" && c.To == "Carla Nunes" })
		if h.Action != "due_approve" || h.ActorName != "Ana Prado" || !by || h.DueFrom.Format(time.DateOnly) != w.due || h.DueTo.Format(time.DateOnly) != later {
			t.Errorf("histórico: anterior, novo, quem pediu e quem aprovou: %+v", h)
		}
		w.want("decidir de novo", decide(w.ana, id, r.ID, false), project.ErrStatus)
		if events("project.due_request", "success", id) != 1 || events("project.due_request", "denied", id) != 5 ||
			events("project.due_approve", "success", id) != 1 || events("project.due_approve", "denied", id) != 2 {
			t.Error("pedido, decisão e recusas na trilha")
		}
	})

	t.Run("recusar mantém o prazo; antecipar também passa pelo pedido", func(t *testing.T) {
		id, _ := w.project("F14.1: recusar")
		r := w.askDue(id, sooner, 0)
		w.ok(decide(w.bruno, id, r.ID, false)) // substituto
		h := last(id)
		if due(id) != w.due || h.Action != "due_refuse" || h.Reason != "Motivo da decisão" || !h.Substitute {
			t.Errorf("recusado: prazo %s, %+v", due(id), h)
		}
		w.changeDue(id, sooner)
		if due(id) != sooner || get(id).Slip() >= 0 {
			t.Errorf("antecipado: %s, desvio %d", due(id), get(id).Slip())
		}
	})

	t.Run("retirar e encerrar com o cancelamento", func(t *testing.T) {
		id, _ := w.project("F14.1: retirar")
		r := w.askDue(id, later, 0)
		w.want("aprovador retira", w.st.WithdrawRequest(ctx, as(w.ana), id, r.ID, kind), project.ErrNotAuthorOfAsk)
		w.want("root retira o de outra pessoa", w.st.WithdrawRequest(ctx, w.root, id, r.ID, kind), project.ErrNotAuthorOfAsk)
		w.ok(w.st.WithdrawRequest(ctx, as(w.carla), id, r.ID, kind))
		w.want("aprovar o retirado", decide(w.ana, id, r.ID, true), project.ErrStatus)
		w.askDue(id, later, 0)
		w.want("concluir com pedido pendente", w.st.RequestAcceptance(ctx, as(w.carla), id, run, "Fim", 0), project.ErrRequestPending)
		w.ok(w.st.Act(ctx, as(w.ana), id, project.OpCancel, run, "Prioridade mudou"))
		if w.pending(id, kind) != nil || due(id) != w.due || last(id).Action != "cancel" {
			t.Error("o cancelamento encerra o pedido e não muda o prazo")
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.project_history WHERE project_id = $1 AND action = 'due_close'`, id); n != 1 {
			t.Errorf("encerramento no histórico: %d", n)
		}
	})

	t.Run("a root não decide o próprio pedido", func(t *testing.T) {
		id, _ := w.project("F14.1: root")
		w.ok(w.st.RequestDue(ctx, w.root, id, in(later)))
		r := w.pending(id, kind)
		w.want("root aprova o que pediu", w.st.DecideRequest(ctx, w.root, id, r.ID, kind, true, "Motivo"), project.ErrSoD)
		if due(id) != w.due || events("project.due_approve", "denied", id) != 1 {
			t.Error("a recusa fica na trilha e o prazo não muda")
		}
		w.ok(decide(w.ana, id, r.ID, true))
		r2 := w.askDue(id, sooner, 0)
		w.ok(w.st.DecideRequest(ctx, w.root, id, r2.ID, kind, true, "Exceção da root"))
		if h := last(id); !h.BreakGlass || due(id) != sooner {
			t.Errorf("root decide o de outra pessoa, com marca: %+v", h)
		}
	})

	named := func(list []project.Person, id int64) bool {
		return slices.ContainsFunc(list, func(p project.Person) bool { return p.ID == id })
	}
	t.Run("pessoa indicada", func(t *testing.T) {
		// Bruno deixa de ser substituto: só decide se for indicado.
		w.ok(w.st.RemoveSubstitute(ctx, as(w.fab), w.ana))
		defer func() { w.ok(w.st.SetSubstitute(ctx, as(w.fab), w.ana, w.bruno)) }()
		id, _ := w.project("F14.1: indicado")
		r := w.askDue(id, later, 0)
		w.want("aprovador de outro projeto", decide(w.bruno, id, r.ID, true), project.ErrNotApprover)
		w.ok(w.st.WithdrawRequest(ctx, as(w.carla), id, r.ID, kind))
		r = w.askDue(id, later, w.bruno)
		mine, err := w.st.PendingRequests(ctx, as(w.bruno))
		w.ok(err)
		if i := slices.IndexFunc(mine, func(m project.PendingRequest) bool { return m.ID == r.ID }); i < 0 || !mine[i].AsNamed || mine[i].Project.ID != id {
			t.Errorf("o indicado vê o pedido em Aprovações: %+v", mine)
		}
		// Projeto que passa a restrito: o indicado que não o abre deixa de decidir (D2 = A).
		w.ok(w.st.SetRestricted(ctx, as(w.carla), id, true))
		w.want("indicado sem acesso ao projeto", decide(w.bruno, id, r.ID, true), project.ErrNotApprover)
		if mine, _ = w.st.PendingRequests(ctx, as(w.bruno)); slices.ContainsFunc(mine, func(m project.PendingRequest) bool { return m.ID == r.ID }) {
			t.Error("sem acesso, o pedido some da lista")
		}
		if list, err := w.st.NamedChoices(ctx, as(w.carla), id); err != nil || len(list) != 0 {
			t.Errorf("em projeto restrito, só quem já o abre: %v %v", list, err)
		}
		w.ok(w.st.SetRestricted(ctx, as(w.carla), id, false))
		if list, err := w.st.NamedChoices(ctx, as(w.carla), id); err != nil || !named(list, w.bruno) || named(list, w.ana) || named(list, w.carla) || named(list, w.diego) {
			t.Errorf("quem pode ser indicado: %v %v", list, err)
		}
		w.ok(decide(w.bruno, id, r.ID, true))
		if due(id) != later || last(id).Substitute {
			t.Error("o indicado decide, e não como substituto")
		}
	})

	t.Run("prazo proposto que passou só pode ser recusado", func(t *testing.T) {
		id, _ := w.project("F14.1: vencido")
		r := w.askDue(id, sooner, 0)
		old := w.st
		old.Now = func() time.Time { return time.Now().AddDate(0, 0, 30) }
		w.want("aprovar", old.DecideRequest(ctx, as(w.ana), id, r.ID, kind, true, "Motivo"), project.ErrDuePast)
		w.ok(old.DecideRequest(ctx, as(w.ana), id, r.ID, kind, false, "Motivo"))
	})

	t.Run("duas decisões ao mesmo tempo: só uma vale", func(t *testing.T) {
		id, _ := w.project("F14.1: corrida")
		r := w.askDue(id, later, 0)
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i, who := range []int64{w.ana, w.bruno} {
			wg.Go(func() { errs[i] = decide(who, id, r.ID, i == 0) })
		}
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("esperado um sucesso e uma recusa: %v", errs)
		}
	})

	t.Run("o banco também recusa", func(t *testing.T) {
		id, _ := w.project("F14.1: banco")
		mustFail(t, p.app, "prazo sem pedido", `UPDATE pmo.projects SET due_date = due_date + 1 WHERE id = $1`, id)
		r := w.askDue(id, later, 0)
		mustFail(t, p.app, "prazo com pedido pendente", `UPDATE pmo.projects SET due_date = $2 WHERE id = $1`, id, later)
		mustFail(t, p.app, "quem pediu aprova", `UPDATE pmo.project_requests SET status = 'approved', decided_by = requested_by, decision_reason = 'x', decided_at = now() WHERE id = $1`, r.ID)
		mustFail(t, p.app, "trocar o prazo pedido", `UPDATE pmo.project_requests SET proposed_due = proposed_due + 1 WHERE id = $1`, r.ID)
		mustFail(t, p.app, "apagar pedido", `DELETE FROM pmo.project_requests WHERE id = $1`, r.ID)
		w.ok(decide(w.ana, id, r.ID, false))
		mustFail(t, p.app, "reabrir pedido decidido", `UPDATE pmo.project_requests SET status = 'pending', decided_by = NULL, decided_at = NULL, decision_reason = NULL WHERE id = $1`, r.ID)
	})

	t.Run("alerta de aprovação pendente", func(t *testing.T) {
		id, _ := w.project("F14.1: alerta")
		w.askDue(id, later, 0)
		alerts := notify.Store{Pool: p.app, Projects: w.st}
		for _, who := range []int64{w.ana, w.bruno, w.carla} { // outro teste desliga os avisos imediatos
			w.ok(alerts.SetPrefs(ctx, who, notify.Prefs{Immediate: true, Lang: "pt-BR"}))
		}
		for range 2 {
			w.ok(alerts.Approvals(ctx))
		}
		told := func(user int64) int {
			return count(t, p.app, `SELECT count(*) FROM pmo.outbox WHERE kind = 'approval' AND user_id = $1
				AND items->0->>'event' = 'due_approval' AND items->0->>'project_id' = $2`, user, itoa(id))
		}
		if told(w.ana) != 1 || told(w.bruno) != 1 || told(w.carla) != 0 {
			t.Errorf("aprovador e substituto, uma vez cada: %d %d %d", told(w.ana), told(w.bruno), told(w.carla))
		}
	})

	t.Run("pela tela", func(t *testing.T) {
		s := newSite(t, p, users, creds)
		if _, err := p.app.Exec(ctx, `UPDATE pmo.users SET failed_logins = 0, locked_until = NULL`); err != nil {
			t.Fatal(err)
		}
		id, _ := w.project("F14.1: tela")
		path := "/projetos/" + itoa(id)
		carla, ana := s.login("carla.nunes"), s.login("ana.prado")
		form := url.Values{"seen": {run}, "seen_due": {w.due}, "due": {later}, "reason": {"Fornecedor atrasou"}}
		// O responsável não muda o prazo por envio direto, sem pedido.
		if code, _ := carla.post(path+"/prazo", form); code != http.StatusForbidden || due(id) != w.due || events("project.change_due", "denied", id) != 1 {
			t.Errorf("troca direta: %d, prazo %s", code, due(id))
		}
		if code, _ := carla.post(path+"/pedidos/prazo", form); code != http.StatusSeeOther || due(id) != w.due {
			t.Fatalf("pedir: %d, prazo %s", code, due(id))
		}
		r := w.pending(id, kind)
		decision := path + "/pedidos/" + itoa(r.ID) + "/decidir"
		approve := func() url.Values {
			return url.Values{"kind": {kind}, "decision": {"approve"}, "reason": {"De acordo"}}
		}
		// Quem pediu não vê a decisão nem consegue decidir por envio direto.
		if _, body := carla.get(path); strings.Contains(body, "/decidir") || !strings.Contains(body, "/retirar") {
			t.Error("quem pediu só pode retirar")
		}
		denied := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'access.denied' AND actor_user_id = $1 AND result = 'denied'`, w.carla)
		if code, _ := carla.post(decision, approve()); code != http.StatusForbidden || due(id) != w.due {
			t.Errorf("quem pediu aprova por envio direto: %d", code)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'access.denied' AND actor_user_id = $1 AND result = 'denied'`, w.carla); n != denied+1 {
			t.Error("a recusa fica na trilha")
		}
		if _, body := ana.get("/aprovacoes"); !strings.Contains(body, decision) {
			t.Error("o pedido aparece em Aprovações")
		}
		if code, _ := ana.post(decision, approve()); code != http.StatusSeeOther || due(id) != later {
			t.Errorf("aprovar: %d, prazo %s", code, due(id))
		}
		if _, body := ana.get(path); !strings.Contains(body, "Prazo alterado, pedido aprovado") {
			t.Error("a decisão aparece no histórico")
		}
	})
}
