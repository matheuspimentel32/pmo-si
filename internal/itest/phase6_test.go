package itest

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/auth"
	"pmo-si/internal/identity"
	"pmo-si/internal/project"
)

// phase6Flow cobre o plano F6: plano no rascunho, edição, detalhes, evidência e importação.
func phase6Flow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	st := w.st
	input := func(title string) project.Input {
		return project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: title, Objective: "Objetivo", OwnerID: w.diego, ApproverID: w.ana, Due: w.due}
	}
	history := func(id int64) project.HistoryEntry {
		h, err := st.History(ctx, project.Actor{BreakGlass: true}, id)
		w.ok(err)
		return h[len(h)-1]
	}

	t.Run("rascunho: quem cadastrou monta; aguardando, ninguém", func(t *testing.T) {
		id, err := st.Create(ctx, as(w.carla), input("F6: rascunho")) // Diego é o responsável
		w.ok(err)
		w.want("responsável no rascunho", st.CreateStage(ctx, as(w.diego), id, "E"), project.ErrNotRequester)
		w.ok(st.CreateStage(ctx, as(w.carla), id, "E"))
		pl, err := st.Plan(ctx, id)
		w.ok(err)
		in := project.ActivityInput{StageID: pl[0].ID, Title: "A", AssigneeID: w.diego, Due: w.due}
		w.ok(st.CreateActivity(ctx, as(w.carla), id, in))
		a := w.activities(id)["A"]
		w.want("dependência no rascunho", st.AddDependency(ctx, as(w.carla), id, a.ID, project.DepInput{Kind: "external", Party: "X"}), project.ErrStatus)
		w.want("status no rascunho", st.SetActivityStatus(ctx, as(w.diego), id, a.ID, a.Version, project.StatusChange{Status: project.ActivityInProgress}), project.ErrStatus)
		mine, err := st.MyActivities(ctx, w.diego)
		w.ok(err)
		for _, m := range mine {
			if m.ProjectID == id {
				t.Error("atividade de rascunho aparece em Meus itens")
			}
		}
		w.ok(st.Submit(ctx, as(w.carla), id))
		for name, who := range map[string]project.Actor{"solicitante": as(w.carla), "responsável": as(w.diego), "root": w.root} {
			w.want(name+" aguardando", st.CreateStage(ctx, who, id, "X"), project.ErrStatus)
		}
		pr, _, err := st.Get(ctx, id)
		w.ok(err)
		for name, c := range map[string]struct {
			who  project.Actor
			want bool
		}{"aprovadora": {as(w.ana), true}, "substituto": {as(w.bruno), true}, "solicitante": {as(w.carla), false}, "responsável": {as(w.diego), false}, "administrador": {as(w.fab), false}} {
			if ops, err := st.Allowed(ctx, c.who, pr); err != nil || ops[project.AllowDecide] != c.want {
				t.Errorf("decidir na ficha, %s: %v %v", name, ops, err)
			}
		}
		w.ok(st.Decide(ctx, as(w.ana), id, project.Approve, "Aprovado"))
		w.want("solicitante depois da aprovação", st.CreateStage(ctx, as(w.carla), id, "X"), project.ErrNotManager)
		w.ok(st.CreateStage(ctx, as(w.diego), id, "E2"))
	})

	t.Run("envio exige detalhes e pessoas com papel", func(t *testing.T) {
		in := input("F6: incompleto")
		in.Risk = project.Risk{"data": true, "vendor": false, "access": false}
		in.Details = project.Details{"scope": {Text: "Só o escopo"}}
		_, err := p.sent(t, as(w.carla), in)
		w.want("criar e enviar", err, project.ErrDetailsMissing)
		id, err := st.Create(ctx, as(w.carla), in)
		w.ok(err)
		w.want("enviar", st.Submit(ctx, as(w.carla), id), project.ErrDetailsMissing)
		w.want("salvar e enviar", st.UpdateDraft(ctx, as(w.carla), id, in, true), project.ErrDetailsMissing)
		in.Details = project.NotApplicable()
		in.Details["data"] = project.Detail{Text: "Nome e e-mail"}
		w.ok(st.UpdateDraft(ctx, as(w.carla), id, in, false))
		if d, err := st.Details(ctx, id); err != nil || !d["scope"].NA || d["scope"].Text != "" || len(d) != len(project.Sections) {
			t.Errorf("detalhes: %+v %v", d, err)
		}
		w.ok(st.CreateStage(ctx, as(w.carla), id, "E"))
		pl, err := st.Plan(ctx, id)
		w.ok(err)
		w.ok(st.CreateActivity(ctx, as(w.carla), id, project.ActivityInput{StageID: pl[0].ID, Title: "A", AssigneeID: w.diego, Due: w.due}))
		if _, err := p.app.Exec(ctx, `UPDATE pmo.activities SET assignee_user_id = $1 WHERE project_id = $2`, w.fab, id); err != nil {
			t.Fatal(err)
		}
		w.want("pessoa sem papel", st.Submit(ctx, as(w.carla), id), project.ErrAssigneeRole)
	})

	t.Run("edição depois da aprovação", func(t *testing.T) {
		id, _ := w.project("F6: edição")
		old := project.EditInput{Title: "F6: edição", Objective: "Objetivo sintético", Details: project.NotApplicable()}
		in := project.EditInput{Title: "F6: editado", Objective: strings.Repeat("á", 4000), Details: project.NotApplicable()}
		in.Details["risks"] = project.Detail{Text: strings.Repeat("ç", 4000)}
		w.want("aprovadora edita", st.Edit(ctx, as(w.ana), id, old.Tag(), in, "Motivo"), project.ErrNotManager)
		w.want("sem motivo", st.Edit(ctx, as(w.carla), id, old.Tag(), in, ""), project.ErrInvalid)
		w.want("tela antiga", st.Edit(ctx, as(w.carla), id, in.Tag(), in, "Motivo"), project.ErrTextChanged)
		w.want("nada mudou", st.Edit(ctx, as(w.carla), id, old.Tag(), old, "Motivo"), project.ErrNoChange)
		w.ok(st.Edit(ctx, as(w.carla), id, old.Tag(), in, "Escopo revisto"))
		h := history(id)
		got := map[string]project.TextChange{}
		for _, c := range h.Texts {
			got[c.Field] = c
		}
		if h.Action != "edit" || h.Reason != "Escopo revisto" || len(got) != 3 || got["title"].Old != old.Title || got["objective"].New != in.Objective || !got["risks"].OldNA {
			t.Errorf("histórico: %s %d", h.Action, len(got))
		}
		mustFail(t, p.app, "mudar texto do histórico", `UPDATE pmo.project_text_changes SET new_text = 'x'`)
		mustFail(t, p.app, "apagar detalhe", `DELETE FROM pmo.project_details WHERE project_id = $1`, id)
		mustFail(t, p.app, "texto com não se aplica", `UPDATE pmo.project_details SET content = 'x', not_applicable = true WHERE project_id = $1`, id)
		mustFail(t, p.app, "seção inventada", `INSERT INTO pmo.project_details (project_id, section) VALUES ($1, 'cor')`, id)
		w.ok(st.Act(ctx, as(w.carla), id, project.OpComplete, "in_progress", "Fim"))
		w.want("concluído", st.Edit(ctx, as(w.carla), id, in.Tag(), old, "Motivo"), project.ErrStatus)
	})

	t.Run("evidência", func(t *testing.T) {
		id, acts := w.project("F6: evidência", "A", "B")
		other, _ := w.project("F6: outro")
		a, b := acts["A"], acts["B"]
		pdf := &project.File{Name: "laudo.pdf", Content: append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte{0, 255}, 1000)...)}
		w.want("sem evidência", st.SetActivityStatus(ctx, as(w.diego), id, a.ID, a.Version, project.StatusChange{Status: project.ActivityDone}), project.ErrEvidence)
		w.want("outra pessoa", st.SetActivityStatus(ctx, as(w.bruno), id, a.ID, a.Version, project.StatusChange{Status: project.ActivityDone, File: pdf}), project.ErrNotAssignee)
		w.ok(st.SetActivityStatus(ctx, as(w.diego), id, a.ID, a.Version, project.StatusChange{Status: project.ActivityDone, File: pdf}))
		evs, err := st.Evidences(ctx, id)
		w.ok(err)
		e := evs[a.ID][0]
		if e.FileName != "laudo.pdf" || e.Size != len(pdf.Content) || e.By != "Diego Ramos" || len(e.SHA256) != 64 {
			t.Errorf("evidência: %+v", e)
		}
		if h := history(id); len(h.Changes) != 1 || h.Changes[0].To != "laudo.pdf" {
			t.Errorf("histórico: %+v", h)
		}
		_, content, err := st.EvidenceFile(ctx, as(w.carla), id, e.ID)
		w.ok(err)
		if !bytes.Equal(content, pdf.Content) {
			t.Error("o arquivo voltou diferente")
		}
		_, _, err = st.EvidenceFile(ctx, as(w.carla), other, e.ID)
		w.want("pelo id de outro projeto", err, project.ErrNotFound)
		for _, ev := range []string{"project.evidence_add", "project.evidence_download"} {
			if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = $1 AND detail->>'evidence_id' = $2::text AND detail::text NOT LIKE '%laudo%'`, ev, itoa(e.ID)); n != 1 {
				t.Errorf("%s: %d eventos", ev, n)
			}
		}
		// Reabrir mantém a evidência; concluir de novo pede outra.
		w.ok(st.SetActivityStatus(ctx, as(w.diego), id, a.ID, a.Version+1, project.StatusChange{Status: project.ActivityInProgress}))
		w.want("concluir de novo", st.SetActivityStatus(ctx, as(w.diego), id, a.ID, a.Version+2, project.StatusChange{Status: project.ActivityDone}), project.ErrEvidence)
		w.ok(st.SetActivityStatus(ctx, as(w.diego), id, a.ID, a.Version+2, project.StatusChange{Status: project.ActivityDone, Reason: "Refeito"}))
		if evs, _ = st.Evidences(ctx, id); len(evs[a.ID]) != 2 {
			t.Errorf("evidências: %d", len(evs[a.ID]))
		}
		mustFail(t, p.app, "concluir sem evidência", `UPDATE pmo.activities SET status = 'done', version = version + 1 WHERE id = $1`, b.ID)
		mustFail(t, p.app, "alterar evidência", `UPDATE pmo.activity_evidence SET comment = 'x'`)
		mustFail(t, p.mig, "apagar evidência", `DELETE FROM pmo.activity_evidence`)
		mustFail(t, p.mig, "truncar evidência", `TRUNCATE pmo.activity_evidence`)
		mustFail(t, p.app, "evidência vazia", `INSERT INTO pmo.activity_evidence (activity_id, activity_version, created_by) VALUES ($1, 9, $2)`, b.ID, w.diego)
		mustFail(t, p.app, "arquivo pela metade", `INSERT INTO pmo.activity_evidence (activity_id, activity_version, file_name, comment, created_by) VALUES ($1, 9, 'a.pdf', 'x', $2)`, b.ID, w.diego)
	})

	t.Run("importação", func(t *testing.T) {
		day := project.Today(time.Now()).AddDate(0, 0, 20).Format("02/01/2006")
		file := func(owner, approver, person string) []byte {
			return []byte("tipo;nome;descricao;etapa;responsavel;aprovador;prazo;peso;referencia\n" +
				"projeto;F6: importado;Objetivo;;" + owner + ";" + approver + ";" + day + ";;SEC-9\n" +
				"risco;dados;sim\nrisco;fornecedor;não\nrisco;acesso;não\ndetalhe;backup;Diário\netapa;Primeira\n" +
				"atividade;A;;Primeira;" + person + ";;" + day + ";4;\natividade;B;;Segunda;" + person + ";;" + day + "\n")
		}
		projects := func() int {
			return count(t, p.app, `SELECT count(*) FROM pmo.projects WHERE title = 'F6: importado'`)
		}
		for name, c := range map[string]struct{ owner, approver, person, key string }{
			"aprovador é quem importa": {"diego.ramos@example.com", "ana.prado@example.com", "diego.ramos@example.com", "project.err.sod"},
			"responsável inexistente":  {"x@example.com", "bruno.teles@example.com", "diego.ramos@example.com", "import.err.owner"},
			"aprovador sem papel":      {"carla.nunes@example.com", "diego.ramos@example.com", "diego.ramos@example.com", "import.err.approver"},
			"root na atividade":        {"carla.nunes@example.com", "bruno.teles@example.com", "root@pmo-si.invalid", "import.err.assignee"},
		} {
			id, errs, err := st.ImportProject(ctx, as(w.ana), file(c.owner, c.approver, c.person))
			if err != nil || id != 0 || len(errs) == 0 || errs[0].Key != c.key || errs[0].Line == 0 {
				t.Errorf("%s: %d %v %v", name, id, errs, err)
			}
		}
		good := file("diego.ramos@example.com", "Ana.Prado@example.com", "carla.nunes@example.com")
		im, errs, err := st.PreviewImport(ctx, as(w.carla), good)
		if err != nil || len(errs) > 0 || im.Owner != "Diego Ramos" || im.Stages[1].Activities[0].Person != "Carla Nunes" {
			t.Fatalf("conferência: %+v %v %v", im, errs, err)
		}
		if projects() != 0 {
			t.Error("conferir ou errar não grava nada")
		}
		id, errs, err := st.ImportProject(ctx, as(w.carla), good)
		if err != nil || len(errs) > 0 {
			t.Fatal(errs, err)
		}
		pr, _, err := st.Get(ctx, id)
		w.ok(err)
		acts := w.activities(id)
		if pr.Status != project.StatusDraft || pr.RequesterID != w.carla || pr.Reference != "SEC-9" || pr.Risk.Answer("data") != "yes" || pr.Risk.Answer("access") != "no" || len(acts) != 2 || acts["A"].Weight != 4 || history(id).Action != "import" {
			t.Errorf("importado: %+v %+v", pr, acts)
		}
		w.want("não pula os detalhes", st.Submit(ctx, as(w.carla), id), project.ErrDetailsMissing)
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'project.import' AND result = 'success' AND detail->>'project_id' = $1`, itoa(id)); n != 1 {
			t.Error("importação sem evento")
		}
	})

	t.Run("excluir quem tem atividade num pedido aguardando", func(t *testing.T) {
		id, err := st.Create(ctx, as(w.carla), input("F6: exclusão"))
		w.ok(err)
		w.ok(st.CreateStage(ctx, as(w.carla), id, "E"))
		pl, err := st.Plan(ctx, id)
		w.ok(err)
		ident := identity.Store{Pool: p.app}
		uid, _, err := ident.CreateUser(ctx, identity.Actor{ID: w.fab}, identity.UserInput{Subject: "f6.pessoa", DisplayName: "F6 Pessoa", Email: "f6.pessoa@example.com"})
		w.ok(err)
		if _, err := p.app.Exec(ctx, `INSERT INTO pmo.user_groups SELECT $1, id FROM pmo.groups WHERE name = 'Equipe SI'`, uid); err != nil {
			t.Fatal(err)
		}
		w.ok(st.CreateActivity(ctx, as(w.carla), id, project.ActivityInput{StageID: pl[0].ID, Title: "A", AssigneeID: uid, Due: w.due}))
		w.ok(st.Submit(ctx, as(w.carla), id))
		_, err = ident.DeleteUser(ctx, identity.Actor{ID: w.fab}, uid)
		w.want("exclusão", err, identity.ErrOpenDuties)
	})
}

func itoa(id int64) string { return strconv.FormatInt(id, 10) }
