package itest

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"pmo-si/internal/auth"
	"pmo-si/internal/project"
	"pmo-si/internal/seed"
)

// projectFlow cobre o plano F1.2 §6 e o G3-0003 §6. Roda depois do identityFlow (usa o Gabriel criado lá).
func projectFlow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	st := project.Store{Pool: p.app}
	uid := func(subject string) int64 {
		u, found, err := users.BySubject(ctx, subject)
		if err != nil || !found {
			t.Fatalf("%s não encontrado: %v", subject, err)
		}
		return u.ID
	}
	events := func(ty, result string) int {
		return count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = $1 AND result = $2`, ty, result)
	}
	statusOf := func(id int64) string {
		var s string
		if err := p.app.QueryRow(ctx, `SELECT status FROM pmo.projects WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	ana, bruno, carla, diego := uid("ana.prado"), uid("bruno.teles"), uid("carla.nunes"), uid("diego.ramos")
	elisa, fabio, root, gabriel := uid("elisa.faria"), uid("fabio.lins"), uid("root"), uid("gabriel.souza")
	as := func(id int64) project.Actor { return project.Actor{ID: id} }
	asRoot := project.Actor{ID: root, BreakGlass: true}
	due := project.Today(time.Now()).AddDate(0, 1, 0).Format(time.DateOnly)
	input := func(title string, owner, approver int64) project.Input {
		return project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: title, Objective: "Objetivo sintético", OwnerID: owner, ApproverID: approver, Due: due}
	}
	create := func(a project.Actor, in project.Input, submit bool) int64 {
		t.Helper()
		send := p.sent
		if !submit {
			send = func(_ *testing.T, a project.Actor, in project.Input) (int64, error) { return st.Create(ctx, a, in) }
		}
		id, err := send(t, a, in)
		if err != nil {
			t.Fatalf("criar %q: %v", in.Title, err)
		}
		return id
	}

	t.Run("seed: projetos, histórico e substituto", func(t *testing.T) {
		if n := count(t, p.app, `SELECT count(*) FROM pmo.projects`); n != len(seed.Projects) {
			t.Errorf("projetos do seed: %d, esperado %d", n, len(seed.Projects))
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.project_history WHERE action = 'seed' AND detail->>'seed' = 'true'`); n != len(seed.Projects)+len(seed.Plans) {
			t.Errorf("histórico do seed: %d", n)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.approver_substitutes WHERE approver_user_id = $1 AND substitute_user_id = $2`, ana, bruno); n != 1 {
			t.Error("Bruno deveria substituir Ana")
		}
	})

	t.Run("cadastro com histórico; SD1 e SD3", func(t *testing.T) {
		id := create(as(carla), input("Integração: rascunho", diego, ana), false)
		if statusOf(id) != project.StatusDraft {
			t.Error("rascunho deveria nascer draft")
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.project_history WHERE project_id = $1 AND action = 'create'`, id); n != 1 {
			t.Error("cadastro sem histórico")
		}
		bad := map[string]struct {
			in   project.Input
			want error
		}{
			"solicitante = aprovador": {input("Integração: x1", diego, carla), project.ErrSoD},
			"responsável = aprovador": {input("Integração: x2", ana, ana), project.ErrSoD},
			"aprovador sem papel":     {input("Integração: x3", diego, elisa), project.ErrApproverRole},
			"responsável sem papel":   {input("Integração: x4", elisa, ana), project.ErrOwnerRole},
			"root como aprovador":     {input("Integração: x5", diego, root), project.ErrApproverRole},
			"root como responsável":   {input("Integração: x6", root, ana), project.ErrOwnerRole},
		}
		for name, c := range bad {
			if _, err := p.sent(t, as(carla), c.in); !errors.Is(err, c.want) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.projects WHERE title LIKE 'Integração: x%'`); n != 0 {
			t.Errorf("%d projetos recusados foram gravados", n)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = $1 AND result = 'denied'
			AND detail->>'reason' = 'sod'`, project.EvCreate); n != 2 {
			t.Errorf("eventos denied/sod: %d", n)
		}
	})

	t.Run("rascunho: só o solicitante; enviar uma vez", func(t *testing.T) {
		id := create(as(carla), input("Integração: envio", diego, ana), false)
		if err := st.UpdateDraft(ctx, as(diego), id, input("Integração: envio", diego, ana), false); !errors.Is(err, project.ErrNotRequester) {
			t.Errorf("outra pessoa editando: %v", err)
		}
		if err := st.UpdateDraft(ctx, as(carla), id, input("Integração: envio editado", carla, bruno), false); err != nil {
			t.Fatalf("editar: %v", err)
		}
		if err := st.Submit(ctx, as(carla), id); !errors.Is(err, project.ErrNoActivities) {
			t.Errorf("enviar sem atividade: %v", err)
		}
		if err := st.UpdateDraft(ctx, as(carla), id, input("Integração: envio editado", carla, bruno), true); !errors.Is(err, project.ErrNoActivities) {
			t.Errorf("salvar e enviar sem atividade: %v", err)
		}
		defer p.fill(t, id, diego)()
		if err := st.Submit(ctx, as(carla), id); err != nil {
			t.Fatalf("enviar: %v", err)
		}
		if err := st.Submit(ctx, as(carla), id); !errors.Is(err, project.ErrStatus) {
			t.Errorf("enviar de novo: %v", err)
		}
		if err := st.CancelDraft(ctx, as(carla), id, "Não precisa mais"); !errors.Is(err, project.ErrStatus) {
			t.Errorf("S5: enviado não se edita: %v", err)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.project_history WHERE project_id = $1`, id); n != 3 {
			t.Errorf("histórico create+update+submit: %d", n)
		}
		draft := create(as(carla), input("Integração: cancelar", diego, ana), false)
		if err := st.CancelDraft(ctx, as(carla), draft, "Duplicado"); err != nil || statusOf(draft) != project.StatusCancelled {
			t.Errorf("cancelar rascunho: %v", err)
		}
	})

	t.Run("decisão: SD2, substituto, root e linha de base", func(t *testing.T) {
		id := create(as(carla), input("Integração: decisão", diego, ana), true)
		for name, a := range map[string]project.Actor{"leitora": as(elisa), "administrador": as(fabio), "solicitante": as(carla)} {
			if err := st.Decide(ctx, a, id, project.Approve, "Motivo de integração"); !errors.Is(err, project.ErrNotApprover) && !errors.Is(err, project.ErrSoD) {
				t.Errorf("%s decidindo: %v", name, err)
			}
		}
		if err := st.Decide(ctx, as(ana), id, project.Approve, "ok"); !errors.Is(err, project.ErrInvalid) {
			t.Errorf("motivo curto: %v", err)
		}
		if err := st.Decide(ctx, as(ana), id, project.Approve, "Motivo de integração"); err != nil {
			t.Fatalf("aprovar: %v", err)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.projects WHERE id = $1 AND status = 'in_progress'
			AND baseline_due_date = due_date`, id); n != 1 {
			t.Error("aprovar deveria gravar a linha de base")
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = $1 AND result = 'success'
			AND detail->>'as_substitute' = 'false'`, project.EvApprove); n != 1 {
			t.Error("faltou evento de aprovação")
		}

		bySub := create(as(diego), input("Integração: substituto", carla, ana), true)
		if err := st.Decide(ctx, as(bruno), bySub, project.Reject, "Motivo de integração"); err != nil {
			t.Fatalf("substituto reprovando: %v", err)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.project_history WHERE project_id = $1 AND action = 'reject'
			AND detail->>'as_substitute' = 'true'`, bySub); n != 1 {
			t.Error("histórico sem a marca de substituto")
		}

		subIsRequester := create(as(bruno), input("Integração: substituto solicitante", carla, ana), true)
		if err := st.Decide(ctx, as(bruno), subIsRequester, project.Approve, "Motivo de integração"); !errors.Is(err, project.ErrSoD) {
			t.Errorf("substituto que é solicitante: %v", err)
		}
		if err := st.Decide(ctx, asRoot, subIsRequester, project.Cancel, "Motivo de integração"); err != nil {
			t.Fatalf("root decidindo: %v", err)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.project_history WHERE project_id = $1 AND break_glass`, subIsRequester); n != 1 {
			t.Error("decisão do root sem marca no histórico")
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = $1 AND break_glass`, project.EvCancel); n != 1 {
			t.Error("decisão do root sem evento de break glass")
		}

		// F11, D1: o root não decide o pedido que ele mesmo cadastrou, nem o vê em Aprovações.
		own := create(asRoot, input("Integração: pedido do root", diego, ana), true)
		for _, dec := range []project.Decision{project.Approve, project.Return, project.Reject, project.Cancel} {
			if err := st.Decide(ctx, asRoot, own, dec, "Motivo de integração"); !errors.Is(err, project.ErrSoD) {
				t.Errorf("root em %s no próprio pedido: %v", dec, err)
			}
		}
		other := create(as(carla), input("Integração: pedido de outra pessoa", diego, ana), true)
		seen := map[int64]bool{}
		pending, err := st.Pending(ctx, asRoot)
		if err != nil {
			t.Fatal(err)
		}
		for _, pd := range pending {
			seen[pd.ID] = true
		}
		if seen[own] || !seen[other] {
			t.Errorf("Aprovações do root: próprio %v, de outra pessoa %v", seen[own], seen[other])
		}
		pr, _, err := st.Get(ctx, own)
		if err != nil {
			t.Fatal(err)
		}
		if ops, err := st.Allowed(ctx, asRoot, pr); err != nil || ops[project.AllowDecide] || !ops[string(project.OpWithdraw)] {
			t.Errorf("ações do root no próprio pedido: %v %v", ops, err)
		}
		if err := st.Decide(ctx, as(ana), own, project.Approve, "Motivo de integração"); err != nil {
			t.Errorf("a aprovadora decide o pedido do root: %v", err)
		}
	})

	t.Run("decisões simultâneas: só uma vence", func(t *testing.T) {
		id := create(as(carla), input("Integração: concorrência", diego, ana), true)
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, a := range []project.Actor{as(ana), as(bruno)} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = st.Decide(ctx, a, id, project.Approve, "Motivo de integração")
			}()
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
			t.Fatalf("decisões aceitas: %d, esperado 1", ok)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.project_history WHERE project_id = $1 AND action = 'approve'`, id); n != 1 {
			t.Errorf("histórico de aprovação: %d", n)
		}
	})

	t.Run("aprovador que perdeu o papel não decide", func(t *testing.T) {
		id := create(as(carla), input("Integração: perdeu o papel", diego, gabriel), true)
		if _, err := p.mig.Exec(ctx, `DELETE FROM pmo.user_groups WHERE user_id = $1`, gabriel); err != nil {
			t.Fatal(err)
		}
		if err := st.Decide(ctx, as(gabriel), id, project.Approve, "Motivo de integração"); !errors.Is(err, project.ErrNotApprover) {
			t.Errorf("sem o papel: %v", err)
		}
		if statusOf(id) != project.StatusPending {
			t.Error("pedido deveria continuar aguardando (S7)")
		}
	})

	t.Run("substitutos (D1 = A)", func(t *testing.T) {
		for name, c := range map[string][2]int64{"o próprio": {ana, ana}, "sem papel": {ana, elisa}, "root": {ana, root}, "titular sem papel": {elisa, ana}} {
			if err := st.SetSubstitute(ctx, as(fabio), c[0], c[1]); !errors.Is(err, project.ErrSubstitute) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if err := st.SetSubstitute(ctx, as(fabio), bruno, ana); err != nil {
			t.Fatalf("definir: %v", err)
		}
		if err := st.SetSubstitute(ctx, as(fabio), bruno, ana); !errors.Is(err, project.ErrNoChange) {
			t.Errorf("definir de novo: %v", err)
		}
		if err := st.RemoveSubstitute(ctx, as(fabio), bruno); err != nil {
			t.Fatalf("remover: %v", err)
		}
		if err := st.RemoveSubstitute(ctx, as(fabio), bruno); !errors.Is(err, project.ErrNoChange) {
			t.Errorf("remover de novo: %v", err)
		}
		if events(project.EvSubstituteSet, "success") != 1 || events(project.EvSubstituteRemove, "success") != 1 ||
			events(project.EvSubstituteSet, "denied") != 4 {
			t.Error("eventos de substituto")
		}
	})

	t.Run("P5 na escolha de substituto (adendo F1.2)", func(t *testing.T) {
		setP5 := func(on bool) {
			t.Helper()
			if _, err := p.mig.Exec(ctx, `UPDATE pmo.identity_settings SET allow_self_assign = $1 WHERE id`, on); err != nil {
				t.Fatal(err)
			}
		}
		selfDenied := func() int {
			return count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = $1 AND result = 'denied'
				AND detail->>'reason' = 'self_assign'`, project.EvSubstituteSet)
		}
		setP5(false)
		defer setP5(false)
		if err := st.SetSubstitute(ctx, as(ana), bruno, ana); !errors.Is(err, project.ErrSelfAssign) {
			t.Errorf("a si mesmo, P5 desligada: %v", err)
		}
		if selfDenied() != 1 {
			t.Error("recusa deveria gravar evento denied com motivo self_assign")
		}
		if err := st.SetSubstitute(ctx, as(bruno), bruno, ana); err != nil { // S15: delegar continua permitido
			t.Errorf("indicar outro como substituto de si: %v", err)
		}
		if err := st.RemoveSubstitute(ctx, as(bruno), bruno); err != nil {
			t.Fatal(err)
		}
		setP5(true)
		if err := st.SetSubstitute(ctx, as(ana), bruno, ana); err != nil {
			t.Errorf("a si mesmo, P5 ligada: %v", err)
		}
		if err := st.RemoveSubstitute(ctx, as(ana), bruno); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("0003: barreiras do banco", func(t *testing.T) {
		mustFail(t, p.mig, "SoD no INSERT", `INSERT INTO pmo.projects (title, objective, requester_user_id, owner_user_id, approver_user_id, due_date)
			VALUES ('x', 'x', $1, $2, $1, current_date)`, carla, diego)
		mustFail(t, p.mig, "SoD no UPDATE", `UPDATE pmo.projects SET approver_user_id = owner_user_id WHERE status = 'draft'`)
		mustFail(t, p.mig, "reprovado → em andamento", `UPDATE pmo.projects SET status = 'in_progress', baseline_due_date = due_date WHERE status = 'rejected'`)
		mustFail(t, p.mig, "reprovado → rascunho", `UPDATE pmo.projects SET status = 'draft' WHERE status = 'rejected'`) // só aguardando volta (F10)
		mustFail(t, p.mig, "em andamento → rascunho", `UPDATE pmo.projects SET status = 'draft', baseline_due_date = NULL WHERE status = 'in_progress'`)
		mustFail(t, p.mig, "linha de base antes da aprovação", `UPDATE pmo.projects SET baseline_due_date = due_date WHERE status = 'pending_approval'`)
		mustFail(t, p.mig, "aprovado sem linha de base", `UPDATE pmo.projects SET status = 'in_progress' WHERE status = 'pending_approval'`)
		mustFail(t, p.mig, "linha de base muda", `UPDATE pmo.projects SET baseline_due_date = baseline_due_date + 1 WHERE baseline_due_date IS NOT NULL`)
		mustFail(t, p.mig, "solicitante muda", `UPDATE pmo.projects SET requester_user_id = owner_user_id WHERE requester_user_id <> owner_user_id`)
		mustFail(t, p.mig, "arquivar em andamento", `UPDATE pmo.projects SET archived = true WHERE status = 'in_progress'`)
		mustFail(t, p.app, "DELETE projeto (app)", `DELETE FROM pmo.projects`)
		mustFail(t, p.mig, "DELETE projeto (migrator)", `DELETE FROM pmo.projects`)
		mustFail(t, p.mig, "TRUNCATE projeto (migrator)", `TRUNCATE pmo.projects CASCADE`)
		mustFail(t, p.app, "UPDATE histórico (app)", `UPDATE pmo.project_history SET reason = 'x'`)
		mustFail(t, p.app, "DELETE histórico (app)", `DELETE FROM pmo.project_history`)
		mustFail(t, p.mig, "DELETE histórico (migrator)", `DELETE FROM pmo.project_history`)
		mustFail(t, p.mig, "TRUNCATE histórico (migrator)", `TRUNCATE pmo.project_history`)
		mustFail(t, p.mig, "substituto = titular", `INSERT INTO pmo.approver_substitutes (approver_user_id, substitute_user_id, updated_by) VALUES ($1, $1, $1)`, bruno)
		mustFail(t, p.mig, "segundo substituto", `INSERT INTO pmo.approver_substitutes (approver_user_id, substitute_user_id, updated_by) VALUES ($1, $2, $2)`, ana, carla)
		if _, err := p.mig.Exec(ctx, `UPDATE pmo.projects SET archived = true WHERE status = 'rejected'`); err != nil {
			t.Errorf("arquivar reprovado deveria passar: %v", err)
		}
	})

	t.Run("eventos sem motivo nem dados pessoais (G3-S5)", func(t *testing.T) {
		n := count(t, p.app, `SELECT count(*) FROM pmo.security_events
			WHERE (event_type LIKE 'project.%' OR event_type LIKE 'identity.substitute.%')
			AND (detail::text ILIKE '%@%' OR detail::text ILIKE '%Motivo%' OR detail::text ILIKE '%Integração%')`)
		if n != 0 {
			t.Errorf("%d eventos com motivo, título ou e-mail", n)
		}
	})
}
