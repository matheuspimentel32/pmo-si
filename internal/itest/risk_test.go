package itest

import (
	"context"
	"testing"

	"pmo-si/internal/auth"
	"pmo-si/internal/project"
)

// riskFlow cobre o plano F7.4 no banco: cada combinação de respostas, com e sem os detalhes.
func riskFlow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	st := w.st
	input := func(r project.Risk, d project.Details) project.Input {
		return project.Input{Risk: r, Details: d, Title: "F7.4", Objective: "Objetivo", OwnerID: w.carla, ApproverID: w.ana, Due: w.due}
	}
	for i := range 8 {
		r := project.Risk{"data": i&1 > 0, "vendor": i&2 > 0, "access": i&4 > 0}
		var want error
		if i > 0 {
			want = project.ErrDetailsMissing
		}
		_, err := p.sent(t, as(w.carla), input(r, nil))
		w.want("criar e enviar sem detalhes", err, want)
		id, err := st.Create(ctx, as(w.carla), input(r, nil))
		w.ok(err)
		pr, _, err := st.Get(ctx, id)
		w.ok(err)
		for _, q := range project.RiskQuestions {
			if pr.Risk.Answer(q) != r.Answer(q) {
				t.Errorf("combinação %d, %s: %q", i, q, pr.Risk.Answer(q))
			}
		}
		undo := p.fill(t, id, w.carla)
		if want != nil {
			w.want("salvar e enviar sem detalhes", st.UpdateDraft(ctx, as(w.carla), id, input(r, nil), true), want)
		}
		w.want("enviar sem detalhes", st.Submit(ctx, as(w.carla), id), want)
		undo()
		full, na := project.NotApplicable(), error(nil)
		if r["data"] {
			na = project.ErrDataDetail
		}
		_, err = p.sent(t, as(w.carla), input(r, full))
		w.want("seção de dados como não se aplica", err, na)
		full["data"] = project.Detail{Text: "Nome e e-mail"}
		_, err = p.sent(t, as(w.carla), input(r, full))
		w.ok(err)
	}

	id, err := st.Create(ctx, as(w.carla), input(nil, project.NotApplicable()))
	w.ok(err)
	w.want("enviar sem responder", st.Submit(ctx, as(w.carla), id), project.ErrRiskMissing)
	defer p.fill(t, id, w.carla)()
	w.want("resposta pela metade", st.UpdateDraft(ctx, as(w.carla), id, input(project.Risk{"data": true}, nil), false), project.ErrInvalid)
	mustFail(t, p.app, "resposta pela metade no banco", `UPDATE pmo.projects SET risk_data = true WHERE id = $1`, id)
	w.ok(st.UpdateDraft(ctx, as(w.carla), id, input(project.NoRisk(), nil), false))
	w.ok(st.UpdateDraft(ctx, as(w.carla), id, input(nil, nil), false))
	if pr, _, _ := st.Get(ctx, id); len(pr.Risk) != 0 {
		t.Errorf("voltar a não informado: %v", pr.Risk)
	}

	// Pedido enviado antes da 0018: fica "não informado" e segue normalmente (S2).
	w.ok(st.UpdateDraft(ctx, as(w.carla), id, input(project.NoRisk(), nil), true))
	if _, err := p.app.Exec(ctx, `UPDATE pmo.projects SET risk_data = NULL, risk_vendor = NULL, risk_access = NULL WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	w.ok(st.Decide(ctx, as(w.ana), id, project.Approve, "Aprovado"))
}
