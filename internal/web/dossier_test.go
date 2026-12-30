package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/pdf/pdftest"
	"pmo-si/internal/project"
)

func (m *memProjects) FullPlan(ctx context.Context, id int64) (project.Plan, error) {
	pl, err := m.Plan(ctx, id)
	at := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	return append(pl, project.Stage{ID: 13, Name: "Etapa antiga", RemovedAt: &at, Activities: []project.Activity{
		{ID: 23, StageID: 13, Title: "Atividade antiga", AssigneeName: "Diego Ramos", Due: at, Status: project.ActivityTodo, RemovedAt: &at}}}), err
}

func (m *memProjects) FullDependencies(ctx context.Context, a project.Actor, id int64) (map[int64][]project.Dependency, error) {
	return m.Dependencies(ctx, a, id)
}

// sampleDossier tem aprovação, prazo antigo, pedido de prazo, evidência, aceite, comentário removido e item removido.
func sampleDossier(t *testing.T) exportData {
	t.Helper()
	day := func(d int) time.Time { return time.Date(2027, 4, d, 0, 0, 0, 0, time.UTC) }
	at := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	p := sampleProject(project.StatusDone)
	base := day(1)
	p.Baseline, p.Due, p.Objective = &base, day(20), strings.Repeat("Objetivo comprido com acentuação. ", 80)
	mem := &memProjects{}
	plan, _ := mem.FullPlan(context.Background(), 5)
	deps, _ := mem.FullDependencies(context.Background(), project.Actor{}, 5)
	evs, _ := mem.Evidences(context.Background(), 5)
	comments, _ := mem.Comments(context.Background(), 5, 0)
	hist := append(sampleEdits(),
		project.HistoryEntry{At: at, ActorName: "Ana Prado", Action: "due_approve", Reason: "De acordo", DueFrom: day(12), DueTo: day(20),
			Changes: []project.Change{{Field: "requested_by", To: "Carla Nunes"}}},
		project.HistoryEntry{At: at, ActorName: "Carla Nunes", Action: "activity_status", Item: "Publicar", ItemFrom: "todo", ItemTo: "done", Reason: "Publicado no portal", ActivityID: 22},
		project.HistoryEntry{At: at, ActorName: "Carla Nunes", Action: "activity_remove", Item: "Atividade antiga", Reason: "Saiu do escopo", ActivityID: 23},
		project.HistoryEntry{At: at, ActorName: "Bruno Teles", Substitute: true, Action: "acceptance_approve", From: project.StatusAcceptance, To: project.StatusDone, Reason: "Entrega conferida"})
	asks := []project.Request{
		{Kind: project.KindDue, Status: project.RequestApproved, Requester: "Carla Nunes", At: at, Reason: "Fornecedor atrasou de novo", DueFrom: day(12), DueTo: day(20),
			Named: "Bruno Teles", Decider: "Ana Prado", DecidedAt: &at, Decision: "De acordo"},
		{Kind: project.KindDue, Status: project.RequestRefused, Requester: "Carla Nunes", At: at, Reason: "Férias", DueFrom: day(20), DueTo: day(28), Decider: "Ana Prado", DecidedAt: &at, Decision: "Sem motivo"},
		{Kind: project.KindAcceptance, Status: project.RequestApproved, Requester: "Carla Nunes", At: at, Reason: "Resto dispensado", Open: 1,
			Decider: "Bruno Teles", AsSubstitute: true, DecidedAt: &at, Decision: "Entrega conferida"}}
	return exportData{Project: p, Details: project.Details{"scope": {Text: "<script>alert(1)</script>"}}, Stages: exportStages(plan, deps, evs, false, at),
		History: hist, Comments: comments, Requests: asks, At: at, By: "Ana Prado"}
}

func TestDossierContent(t *testing.T) {
	dicts, _ := LoadDicts()
	for _, lang := range []string{LangPT, LangEN} {
		tr := func(k string) string { return dicts.T(lang, k) }
		d := sampleDossier(t)
		file, err := dossierDoc(tr, lang, d).Bytes()
		if err != nil {
			t.Fatal(err)
		}
		text := pdftest.Squeeze(pdftest.Text(t, file))
		has := func(what, want string) {
			t.Helper()
			if !strings.Contains(text, pdftest.Squeeze(want)) {
				t.Errorf("%s: %s sem %q", lang, what, want)
			}
		}
		for _, h := range d.History { // cada linha do histórico, igual à da tela
			has("histórico", tr("history."+h.Action)+" · "+formatDateTime(lang, h.At)+tr("dossier.by")+": "+h.ActorName+strings.ReplaceAll(historyText(tr, lang, h), "—", ""))
		}
		for _, want := range []string{d.Project.Objective, "<script>alert(1)</script>", "Listar <b>contas", "Preparo <i>", "Falta o <b>fornecedor", "laudo á.pdf", "abc123", tr("evidence.scan") + ": " + tr("evidence.scan.clean"),
			"2 KB (1500 bytes)", tr("project.baseline") + ": " + formatDate(lang, *d.Project.Baseline), tr("report.slip_days") + ": 19",
			"Etapa antiga [" + tr("dossier.removed"), "Atividade antiga [" + tr("dossier.removed"), tr("comments.one") + " [" + tr("dossier.removed"),
			tr("dossier.decision.due.approved"), tr("dossier.decision.due.refused"), tr("dossier.decision.acceptance.approved"),
			"Bruno Teles · " + tr("history.as_substitute"), "Carla Nunes · " + formatDateTime(lang, d.At) + " · Publicado no portal", "Saiu do escopo",
			tr("details.scope") + " · " + tr("history.before") + ": Antigo <i>", tr("plan.open") + ": 1"} {
			has("dossiê", want)
		}
		if strings.Contains(text, "dossier.") || strings.Contains(text, "history.") || strings.Contains(text, "%!") {
			t.Errorf("%s: chave sem tradução ou formato errado", lang)
		}
		pages := strings.Count(text, pdftest.Squeeze(formatDateTime(lang, d.At)+" "+map[string]string{LangPT: "por", LangEN: "by"}[lang]+" Ana Prado"))
		if pages < 3 {
			t.Errorf("%s: rodapé em %d páginas", lang, pages)
		}
	}
}

func TestDossierRoute(t *testing.T) {
	e, c, _ := planEnv(t, "fabio.lins@example.com") // quem vê o projeto pode gerar
	_, body := get(t, c, e.srv.URL+"/projetos/5")
	wantAll(t, body, `href="/projetos/5/exportar.pdf"`, "Exportar dossiê")
	resp, err := c.Get(e.srv.URL + "/projetos/5/exportar.pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/pdf" ||
		!strings.Contains(resp.Header.Get("Content-Disposition"), "pmo-si-dossie-5-2026-12-20.pdf") {
		t.Errorf("dossiê: %d %v", resp.StatusCode, resp.Header)
	}
	if ev, n := e.audit.last(audit.ReportExport); n != 1 || ev.Detail["report"] != "dossie" || ev.Detail["project_id"] != "5" || *ev.ActorID != 6 {
		t.Errorf("geração na trilha: %+v (%d)", ev, n)
	}
	e.audit.fail = audit.ReportExport // sem o registro, não há arquivo
	if code, body := get(t, c, e.srv.URL+"/projetos/5/exportar.pdf"); code != http.StatusInternalServerError || strings.HasPrefix(body, "%PDF") {
		t.Errorf("dossiê sem registro: %d", code)
	}
}
