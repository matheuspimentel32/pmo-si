package itest

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/auth"
	"pmo-si/internal/pdf/pdftest"
	"pmo-si/internal/project"
	"pmo-si/internal/seed"
)

// dossierFlow cobre a 14.4 com o banco de verdade: o dossiê conta a mesma história da tela, e só para quem vê o projeto.
func dossierFlow(t *testing.T, p pools, users auth.PgUsers, creds []seed.Credential) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	long := strings.Repeat("Texto comprido com acentuação e <b>marcação</b>. ", 30)
	id, acts := w.project("F14.4: dossiê <b>ação</b>", "Com arquivo", "Sai do plano")
	w.ok(w.st.AddDependency(ctx, as(w.carla), id, acts["Com arquivo"].ID, project.DepInput{Kind: project.DepExternal, Party: "Fornecedor sintético", Note: "Contrato em análise"}))
	deps, err := w.st.Dependencies(ctx, as(w.carla), id)
	w.ok(err)
	dep := deps[acts["Com arquivo"].ID][0]
	w.ok(w.st.RemoveDependency(ctx, as(w.carla), id, acts["Com arquivo"].ID, dep.ID, dep.Version))
	w.ok(w.st.RemoveActivity(ctx, as(w.carla), id, acts["Sai do plano"].ID, acts["Sai do plano"].Version, "Não é mais necessária"))
	ask := w.askDue(id, w.due2(20), 0)
	w.ok(w.st.DecideRequest(ctx, as(w.ana), id, ask.ID, project.KindDue, false, "Sem justificativa suficiente"))
	w.changeDue(id, w.due2(30))
	w.ok(w.st.AddComment(ctx, as(w.carla), id, long))
	a := w.activities(id)["Com arquivo"]
	w.ok(w.st.SetActivityStatus(ctx, as(w.diego), id, a.ID, a.Version, project.StatusChange{Status: project.ActivityDone, Reason: "Relatório anexado",
		File: &project.File{Name: "relatório ação.pdf", Content: []byte("%PDF-1.7 sintético")}}))
	w.finish(w.carla, id, "Tudo entregue")
	w.ok(w.st.SetRestricted(ctx, as(w.carla), id, true))

	s := newSite(t, p, users, creds)
	path := "/projetos/" + itoa(id) + "/exportar.pdf"
	exports := func() int {
		return count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'report.export' AND detail->>'report' = 'dossie' AND detail->>'project_id' = $1`, itoa(id))
	}
	if code, body := s.login("elisa.faria").get(path); code != http.StatusNotFound || strings.HasPrefix(body, "%PDF") || exports() != 0 {
		t.Errorf("quem não vê o projeto restrito: %d, %d gerações", code, exports())
	}
	b := s.login("carla.nunes")
	resp, err := b.c.Get(s.srv.URL + path)
	w.ok(err)
	defer resp.Body.Close()
	file, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || exports() != 1 {
		t.Fatalf("participante: %d, %d gerações", resp.StatusCode, exports())
	}
	if dir := os.Getenv("PMO_TEST_KEEP_DIR"); dir != "" { // para conferir o arquivo com os olhos
		w.ok(os.WriteFile(dir+"/dossie.pdf", file, 0o600))
	}
	text := pdftest.Squeeze(pdftest.Text(t, file))
	hist, err := w.st.History(ctx, as(w.carla), id)
	w.ok(err)
	_, page := b.get("/projetos/" + itoa(id) + "/exportar")
	at := 0
	full := text[strings.LastIndex(text, "Históricocompleto"):]
	for _, h := range hist { // na mesma ordem, com quem fez e o motivo
		i := strings.Index(full[at:], pdftest.Squeeze(h.At.In(project.Zone).Format("02/01/2006 15:04")+"Por: "+h.ActorName))
		if i < 0 {
			t.Fatalf("faltou no histórico, ou fora de ordem: %+v", h)
		}
		at += i + 1
		if !strings.Contains(full[at:], pdftest.Squeeze(h.Reason)) || !strings.Contains(page, h.ActorName) {
			t.Errorf("motivo ou pessoa: %+v", h)
		}
	}
	evs, err := w.st.Evidences(ctx, id)
	w.ok(err)
	for _, want := range []string{"F14.4: dossiê <b>ação</b>", long, "relatório ação.pdf", evs[a.ID][0].SHA256, "Sai do plano [removido em", "Não é mais necessária",
		"Fornecedor sintético", "[removido em", "Contrato em análise", "Decisão: Recusado, prazo mantido", "Sem justificativa suficiente", "Decisão: Entrega aceita",
		"Prazo proposto: " + br(w.due2(30)), "Prazo final: " + br(w.due2(30)), "por Carla Nunes", "Página 1 de "} {
		if !strings.Contains(text, pdftest.Squeeze(want)) {
			t.Errorf("dossiê sem %q", want)
		}
	}
}

// due2 é uma data n dias depois do prazo do projeto de teste.
func (w world) due2(n int) string {
	d, _ := project.ParseDue(w.due)
	return d.AddDate(0, 0, n).Format(time.DateOnly)
}

func br(iso string) string {
	d, _ := project.ParseDue(iso)
	return d.Format("02/01/2006")
}
