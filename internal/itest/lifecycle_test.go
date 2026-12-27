package itest

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"pmo-si/internal/auth"
	"pmo-si/internal/project"
)

// lifecycleFlow cobre o plano F1.3 §6. Roda depois do projectFlow.
func lifecycleFlow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	st := project.Store{Pool: p.app}
	uid := func(subject string) int64 {
		u, found, err := users.BySubject(ctx, subject)
		if err != nil || !found {
			t.Fatalf("%s não encontrado: %v", subject, err)
		}
		return u.ID
	}
	ana, bruno, carla, diego := uid("ana.prado"), uid("bruno.teles"), uid("carla.nunes"), uid("diego.ramos")
	elisa, root := uid("elisa.faria"), uid("root")
	as := func(id int64) project.Actor { return project.Actor{ID: id} }
	asRoot := project.Actor{ID: root, BreakGlass: true}
	today := project.Today(time.Now())
	due := today.AddDate(0, 1, 0).Format(time.DateOnly)

	// approved cria um projeto de Diego, conduzido por Carla, aprovado por Ana.
	approved := func(title string) int64 {
		t.Helper()
		in := project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: title, Objective: "Objetivo sintético", OwnerID: carla, ApproverID: ana, Due: due}
		id, err := st.Create(ctx, as(diego), in, true)
		if err != nil {
			t.Fatalf("criar %q: %v", title, err)
		}
		if err := st.Decide(ctx, as(ana), id, project.Approve, "Aprovado no teste"); err != nil {
			t.Fatalf("aprovar %q: %v", title, err)
		}
		return id
	}
	get := func(id int64) project.Project {
		t.Helper()
		pr, found, err := st.Get(ctx, id)
		if err != nil || !found {
			t.Fatalf("projeto %d: %v", id, err)
		}
		return pr
	}
	denied := func(reason string) int {
		return count(t, p.app, `SELECT count(*) FROM pmo.security_events
			WHERE event_type LIKE 'project.%' AND result = 'denied' AND detail->>'reason' = $1`, reason)
	}
	want := func(t *testing.T, name string, got, want error) {
		t.Helper()
		if !errors.Is(got, want) {
			t.Errorf("%s: %v, esperado %v", name, got, want)
		}
	}

	t.Run("pausar, retomar e bloquear: só o responsável (D1 = A)", func(t *testing.T) {
		id := approved("Integração 1.3: condução")
		before := denied("not_manager")
		want(t, "leitor pausa", st.Act(ctx, as(elisa), id, project.OpPause, "in_progress", "Motivo do teste"), project.ErrNotManager)
		want(t, "solicitante pausa", st.Act(ctx, as(diego), id, project.OpPause, "in_progress", "Motivo do teste"), project.ErrNotManager)
		want(t, "aprovador pausa", st.Act(ctx, as(ana), id, project.OpPause, "in_progress", "Motivo do teste"), project.ErrNotManager)
		if n := denied("not_manager") - before; n != 3 {
			t.Errorf("recusas viram evento denied: %d", n)
		}
		want(t, "pausar sem motivo", st.Act(ctx, as(carla), id, project.OpPause, "in_progress", ""), project.ErrInvalid)
		want(t, "status visto desatualizado (S5)", st.Act(ctx, as(carla), id, project.OpPause, "paused", "Motivo do teste"), project.ErrStatus)
		if err := st.Act(ctx, as(carla), id, project.OpPause, "in_progress", "Aguardando fornecedor"); err != nil {
			t.Fatalf("pausar: %v", err)
		}
		if get(id).Status != project.StatusPaused {
			t.Fatal("deveria estar pausado")
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.project_history WHERE project_id = $1 AND action = 'pause'
			AND from_status = 'in_progress' AND to_status = 'paused' AND reason = 'Aguardando fornecedor' AND actor_user_id = $2`, id, carla); n != 1 {
			t.Error("pausa sem histórico completo")
		}
		want(t, "concluir pausado (S4)", st.Act(ctx, as(carla), id, project.OpComplete, "paused", ""), project.ErrStatus)
		if err := st.Act(ctx, as(carla), id, project.OpResume, "paused", ""); err != nil {
			t.Fatalf("retomar sem motivo (S3): %v", err)
		}
		if err := st.Act(ctx, as(carla), id, project.OpBlock, "in_progress", "Dependência externa"); err != nil {
			t.Fatalf("bloquear: %v", err)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'project.pause' AND result = 'success'`); n != 0 {
			t.Error("ação comum fica só no histórico, sem evento de segurança")
		}
	})

	t.Run("mudar prazo com justificativa; linha de base intocada (D4 = A)", func(t *testing.T) {
		id := approved("Integração 1.3: prazo")
		base := get(id).Baseline
		newDue := today.AddDate(0, 2, 0).Format(time.DateOnly)
		want(t, "sem justificativa", st.ChangeDue(ctx, as(carla), id, "in_progress", due, newDue, ""), project.ErrInvalid)
		want(t, "data no passado", st.ChangeDue(ctx, as(carla), id, "in_progress", due, today.AddDate(0, 0, -1).Format(time.DateOnly), "Justificativa"), project.ErrInvalid)
		want(t, "mesmo prazo (S6)", st.ChangeDue(ctx, as(carla), id, "in_progress", due, due, "Justificativa"), project.ErrNoChange)
		want(t, "solicitante muda prazo", st.ChangeDue(ctx, as(diego), id, "in_progress", due, newDue, "Justificativa"), project.ErrNotManager)
		if err := st.ChangeDue(ctx, as(carla), id, "in_progress", due, newDue, "Fornecedor atrasou"); err != nil {
			t.Fatalf("mudar prazo: %v", err)
		}
		want(t, "prazo visto desatualizado (S5)", st.ChangeDue(ctx, as(carla), id, "in_progress", due,
			today.AddDate(0, 3, 0).Format(time.DateOnly), "Justificativa"), project.ErrDueChanged)
		pr := get(id)
		if pr.Due.Format(time.DateOnly) != newDue || pr.Baseline == nil || !pr.Baseline.Equal(*base) || pr.Slip() <= 0 {
			t.Errorf("prazo %s, linha de base %v, escorregamento %d", pr.Due.Format(time.DateOnly), pr.Baseline, pr.Slip())
		}
		hist, err := st.History(ctx, project.Actor{BreakGlass: true}, id)
		if err != nil {
			t.Fatal(err)
		}
		last := hist[len(hist)-1]
		if last.Action != "change_due" || last.DueFrom.Format(time.DateOnly) != due || last.DueTo.Format(time.DateOnly) != newDue ||
			last.Reason != "Fornecedor atrasou" {
			t.Errorf("histórico da mudança de prazo: %+v", last)
		}
		mustFail(t, p.app, "linha de base não muda", `UPDATE pmo.projects SET baseline_due_date = due_date + 1 WHERE id = $1`, id)
	})

	t.Run("cancelar em andamento: só aprovador ou substituto (D2 = A)", func(t *testing.T) {
		id := approved("Integração 1.3: cancelar")
		want(t, "responsável cancela", st.Act(ctx, as(carla), id, project.OpCancel, "in_progress", "Motivo do teste"), project.ErrNotApprover)
		want(t, "cancelar sem motivo", st.Act(ctx, as(bruno), id, project.OpCancel, "in_progress", ""), project.ErrInvalid)
		if err := st.Act(ctx, as(bruno), id, project.OpCancel, "in_progress", "Prioridade mudou"); err != nil {
			t.Fatalf("substituto cancela: %v", err)
		}
		if get(id).Status != project.StatusCancelled {
			t.Fatal("deveria estar cancelado")
		}
	})

	t.Run("arquivar e desarquivar (D3 = A) e listas", func(t *testing.T) {
		id := approved("Integração 1.3: arquivar")
		want(t, "arquivar em andamento", st.Act(ctx, as(carla), id, project.OpArchive, "in_progress", ""), project.ErrStatus)
		if err := st.Act(ctx, as(carla), id, project.OpComplete, "in_progress", "Entregue"); err != nil {
			t.Fatalf("concluir: %v", err)
		}
		want(t, "solicitante arquiva projeto executado", st.Act(ctx, as(diego), id, project.OpArchive, "done", ""), project.ErrNotManager)
		if err := st.Act(ctx, as(carla), id, project.OpArchive, "done", ""); err != nil {
			t.Fatalf("arquivar: %v", err)
		}
		want(t, "arquivar de novo", st.Act(ctx, as(carla), id, project.OpArchive, "done", ""), project.ErrStatus)
		inList := func(archived bool, f project.ListFilter) bool {
			f.Archived = archived
			items, err := st.List(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			for _, it := range items {
				if it.ID == id {
					return true
				}
				if it.Status == project.StatusDraft || it.Archived != archived {
					t.Errorf("lista com projeto fora do filtro: %+v", it)
				}
			}
			return false
		}
		if inList(false, project.ListFilter{}) || !inList(true, project.ListFilter{}) {
			t.Error("arquivado deveria sair da lista ativa e entrar em Arquivados")
		}
		if !inList(true, project.ListFilter{Status: project.StatusDone, OwnerID: carla}) ||
			inList(true, project.ListFilter{OwnerID: diego}) || inList(true, project.ListFilter{Status: project.StatusCancelled}) {
			t.Error("filtros de status e responsável")
		}
		searchFlow(t, p, func(text string) bool { return inList(true, project.ListFilter{Text: text}) }, id)
		if err := st.Act(ctx, as(carla), id, project.OpUnarchive, "done", "Reabrir consulta"); err != nil {
			t.Fatalf("desarquivar: %v", err)
		}
		if !inList(false, project.ListFilter{}) {
			t.Error("desarquivado volta à lista ativa")
		}
		owners, err := st.ListOwners(ctx, project.Actor{BreakGlass: true}, false)
		if err != nil || len(owners) == 0 {
			t.Errorf("responsáveis do filtro: %v %v", owners, err)
		}
		for _, o := range owners {
			if o.ID == 0 || o.Name == "" {
				t.Errorf("responsável vazio no filtro: %+v", o)
			}
		}

		// Reprovado sem execução: quem cadastrou também arquiva.
		in := project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: "Integração 1.3: reprovado", Objective: "Objetivo sintético", OwnerID: carla, ApproverID: ana, Due: due}
		rid, err := st.Create(ctx, as(diego), in, true)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.Decide(ctx, as(ana), rid, project.Reject, "Fora do escopo"); err != nil {
			t.Fatal(err)
		}
		if err := st.Act(ctx, as(diego), rid, project.OpArchive, "rejected", ""); err != nil {
			t.Fatalf("solicitante arquiva reprovado: %v", err)
		}
	})

	t.Run("root: pode, com marca no histórico e evento", func(t *testing.T) {
		id := approved("Integração 1.3: root")
		if err := st.Act(ctx, asRoot, id, project.OpPause, "in_progress", "Emergência"); err != nil {
			t.Fatalf("root pausa: %v", err)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.project_history WHERE project_id = $1 AND action = 'pause' AND break_glass`, id); n != 1 {
			t.Error("uso do root sem marca no histórico")
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'project.break_glass'
			AND result = 'success' AND break_glass AND detail->>'action' = 'project.pause' AND detail->>'project_id' = $1`,
			strconv.FormatInt(id, 10)); n != 1 {
			t.Error("uso do root sem evento")
		}
	})

	t.Run("ações simultâneas: só uma vence (S5)", func(t *testing.T) {
		id := approved("Integração 1.3: corrida")
		var wg sync.WaitGroup
		errs := make([]error, 2)
		ops := []project.Op{project.OpComplete, project.OpPause}
		for i := range ops {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				errs[i] = st.Act(ctx, as(carla), id, ops[i], "in_progress", "Motivo do teste")
			}(i)
		}
		wg.Wait()
		ok := 0
		for _, err := range errs {
			if err == nil {
				ok++
			} else if !errors.Is(err, project.ErrStatus) {
				t.Errorf("erro inesperado: %v", err)
			}
		}
		if ok != 1 {
			t.Errorf("vencedores: %d", ok)
		}
	})

	t.Run("banco recusa transição inválida", func(t *testing.T) {
		id := approved("Integração 1.3: banco")
		if err := st.Act(ctx, as(carla), id, project.OpPause, "in_progress", "Motivo do teste"); err != nil {
			t.Fatal(err)
		}
		mustFail(t, p.app, "pausado → concluído", `UPDATE pmo.projects SET status = 'done' WHERE id = $1`, id)
		mustFail(t, p.app, "arquivar pausado", `UPDATE pmo.projects SET archived = true WHERE id = $1`, id)
	})
}
