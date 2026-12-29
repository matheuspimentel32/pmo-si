package itest

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"pmo-si/internal/auth"
	"pmo-si/internal/notify"
	"pmo-si/internal/project"
	"pmo-si/internal/seed"
)

// cancelledDraftFlow cobre a 12.1: rascunho cancelado continua visível só para quem via o rascunho,
// em cada perfil e em cada tela, também depois de arquivado.
func cancelledDraftFlow(t *testing.T, p pools, users auth.PgUsers, creds []seed.Credential) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	s := newSite(t, p, users, creds)
	if _, err := p.app.Exec(ctx, `UPDATE pmo.users SET failed_logins = 0, locked_until = NULL`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.app.Exec(ctx, `INSERT INTO pmo.approver_substitutes (approver_user_id, substitute_user_id, updated_by)
		VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, w.ana, w.bruno, w.fab); err != nil {
		t.Fatal(err)
	}
	const secret = "F12.1: segredo"
	input := func(title string) project.Input {
		return project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: title, Objective: "Objetivo",
			OwnerID: w.carla, ApproverID: w.ana, Due: w.due}
	}
	draft := func(title string) int64 {
		t.Helper()
		id, err := w.st.Create(ctx, as(w.diego), input(title))
		w.ok(err)
		return id
	}
	pending := func(title string) int64 {
		t.Helper()
		id, err := p.sent(t, as(w.diego), input(title))
		w.ok(err)
		return id
	}
	cancel := func(id int64) { t.Helper(); w.ok(w.st.CancelDraft(ctx, as(w.diego), id, "Duplicado")) }

	direct := draft(secret + " direto")
	p.fill(t, direct, w.fab) // quem tem atividade no rascunho também não vê
	cancel(direct)
	returned := pending(secret + " devolvido")
	w.ok(w.st.Decide(ctx, as(w.ana), returned, project.Return, "Falta o fornecedor"))
	cancel(returned)
	withdrawn := pending(secret + " retirado")
	w.ok(w.st.Act(ctx, as(w.diego), withdrawn, project.OpWithdraw, project.StatusPending, ""))
	cancel(withdrawn)
	archived := draft(secret + " arquivado")
	cancel(archived)
	w.ok(w.st.Act(ctx, as(w.diego), archived, project.OpArchive, project.StatusCancelled, ""))
	hidden := []int64{direct, returned, withdrawn, archived}

	const public = "F12.1: enviado e cancelado"
	open := pending(public)
	w.ok(w.st.Decide(ctx, as(w.ana), open, project.Cancel, "Fora do orçamento"))

	denied := func() int {
		return count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'access.denied' AND detail->>'reason' = 'draft'`)
	}
	lists := []string{"/", "/projetos", "/projetos?status=cancelled", "/projetos?q=segredo", "/arquivados", "/arquivados?q=segredo",
		"/relatorios/projetos.csv", "/relatorios/atividades.csv", "/travando", "/meus-itens", "/alertas"}
	for name, involved := range map[string]bool{"diego.ramos": true, "carla.nunes": true, "ana.prado": true,
		"bruno.teles": false /* substituto de Ana */, "elisa.faria": false, "fabio.lins": false} {
		b := s.login(name)
		for _, id := range hidden {
			for _, path := range []string{"", "/exportar", "/exportar.csv"} {
				before := denied()
				code, body := b.get("/projetos/" + itoa(id) + path)
				if involved && code != http.StatusOK {
					t.Errorf("%s perdeu o projeto %d em %q: %d", name, id, path, code)
				}
				if !involved && (code != http.StatusNotFound || strings.Contains(body, secret) || denied() != before+1) {
					t.Errorf("%s abre o rascunho cancelado %d em %q: %d", name, id, path, code)
				}
			}
			if code, body := b.get("/projetos/" + itoa(id) + "/duplicar"); !involved && (code == http.StatusOK || strings.Contains(body, secret)) {
				t.Errorf("%s duplica o rascunho cancelado %d: %d", name, id, code)
			}
		}
		for _, path := range lists {
			if _, body := b.get(path); !involved && strings.Contains(body, secret) {
				t.Errorf("%s vê o título em %s", name, path)
			}
		}
		if _, body := b.get("/projetos?status=cancelled"); involved && !strings.Contains(body, secret+" direto") || !strings.Contains(body, public) {
			t.Errorf("%s: a lista de cancelados perdeu projeto que a pessoa pode ver", name)
		}
		if code, _ := b.get("/projetos/" + itoa(open)); code != http.StatusOK {
			t.Errorf("%s: pedido enviado e cancelado pelo aprovador: %d", name, code)
		}
	}
	if list, err := w.st.List(ctx, project.ListFilter{Status: project.StatusCancelled, Viewer: w.root}); err != nil ||
		!slices.ContainsFunc(list, func(x project.Project) bool { return x.ID == direct }) {
		t.Errorf("o root vê tudo: %v", err)
	}

	// Alerta antigo que cita o projeto: quem administra não lê o título.
	if _, err := p.app.Exec(ctx, `INSERT INTO pmo.outbox (channel, user_id, kind, lang, items, dedupe_key)
		VALUES ('email', $1, 'daily', 'pt-BR', jsonb_build_array(jsonb_build_object('event', 'comment', 'project_id', $2::bigint)), 'teste-f121')`,
		w.carla, direct); err != nil {
		t.Fatal(err)
	}
	n := notify.Store{Pool: p.app, Projects: w.st}
	for viewer, want := range map[int64]string{w.carla: secret + " direto", w.fab: ""} {
		ms, err := n.Messages(ctx, as(viewer), 0, 1)
		w.ok(err)
		if len(ms) != 1 || len(ms[0].Items) != 1 || ms[0].Items[0].Project != want {
			t.Errorf("título no alerta para %d: %+v", viewer, ms)
		}
	}
}
