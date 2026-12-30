package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/antivirus"
	"pmo-si/internal/audit"
	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
)

func (m *memProjects) ScanCounts(context.Context) (project.ScanCounts, error) {
	return project.ScanCounts{Pending: 2, Clean: 31, Infected: 1, Unverifiable: 4}, nil
}

type memAntivirus struct {
	st  antivirus.Status
	err error
}

func (m memAntivirus) Status(context.Context) (antivirus.Status, error) { return m.st, m.err }

func TestAntivirusScreen(t *testing.T) {
	e, c, _ := adminEnv(t)
	srv := e.srv.Config.Handler.(*Server)
	_, body := get(t, c, e.srv.URL+antivirusPath)
	wantAll(t, body, "Não configurado", "PMO_CLAMAV_ADDR", "<dd>31</dd>", "<dd>4</dd>")
	fresh := antivirus.Status{Engine: "ClamAV 1.5.5", Definitions: "28226", Updated: e.now.Add(-time.Hour)}
	srv.d.Antivirus = memAntivirus{st: fresh}
	_, body = get(t, c, e.srv.URL+antivirusPath)
	wantAll(t, body, "<strong>Ativo</strong>", "ClamAV 1.5.5", "28226", formatDateTime(LangPT, fresh.Updated))
	if strings.Contains(body, "freshclam") {
		t.Error("definições de hoje não pedem atenção")
	}
	fresh.Updated = e.now.Add(-8 * 24 * time.Hour)
	srv.d.Antivirus = memAntivirus{st: fresh}
	_, body = get(t, c, e.srv.URL+antivirusPath)
	wantAll(t, body, "<strong>Ativo</strong>", "mais de 7 dias")
	srv.d.Antivirus = memAntivirus{err: antivirus.ErrUnavailable}
	_, body = get(t, c, e.srv.URL+antivirusPath)
	wantAll(t, body, "Sem resposta", "todo arquivo de evidência é recusado")

	e, c, _ = planEnv(t, "carla.nunes@example.com")
	if code, _ := get(t, c, e.srv.URL+antivirusPath); code != http.StatusForbidden {
		t.Errorf("fora da Administração: %d", code)
	}
}

func TestEvidenceRefusals(t *testing.T) {
	e, c, tok := planEnv(t, "ana.prado@example.com")
	path := e.srv.URL + "/projetos/5/atividades/21/status"
	f := map[string]string{"csrf": tok, "status": "done", "version": "7", "note": "Feito"}
	for err, want := range map[error]struct {
		code int
		msg  string
	}{
		project.ErrInfected:        {400, "encontrou uma ameaça"},
		project.ErrFilePassword:    {400, "ZIP com senha"},
		project.ErrFileLimits:      {400, "limites da verificação"},
		project.ErrFileUnreadable:  {400, "abrir o ZIP"},
		project.ErrScanUnavailable: {503, "Tente mais tarde"},
	} {
		e.proj.nextErr = err
		if resp, body := upload(t, c, path, f, "laudo.pdf", []byte("%PDF-1.7")); resp.StatusCode != want.code || !strings.Contains(body, want.msg) {
			t.Errorf("%v: %d", err, resp.StatusCode)
		}
	}
	if resultOf(http.MethodPost, 503) != audit.Denied || resultOf(http.MethodGet, 503) != audit.Failure {
		t.Error("arquivo não aceito pelo antivírus fora do ar é recusa na trilha da root")
	}
}

// Sem verificação limpa: sem link, com a situação escrita, e o endereço direto recusa.
func TestBlockedEvidence(t *testing.T) {
	e, c, _ := planEnv(t, "ana.prado@example.com")
	for _, x := range []struct{ scan, threat, want string }{
		{"", "", "Aguardando verificação de vírus"},
		{"infected", "Teste.<b>", "Bloqueado, ameaça encontrada: Teste.&lt;b&gt;"},
		{"unverifiable", "password", "Bloqueado, não foi possível verificar: ZIP com senha"},
	} {
		ev := sampleEvidence()
		ev[0].Scan, ev[0].Threat = x.scan, x.threat
		e.proj.evidence = ev
		_, body := get(t, c, e.srv.URL+"/projetos/5")
		wantAll(t, body, "laudo á.pdf", x.want)
		if strings.Contains(body, "/evidencias/7") {
			t.Errorf("%q: link para baixar", x.scan)
		}
		_, body = get(t, c, e.srv.URL+"/projetos/5/exportar")
		wantAll(t, body, "Verificação de vírus: "+x.want, "abc123")
		if code, body := get(t, c, e.srv.URL+"/projetos/5/evidencias/7"); code != http.StatusConflict || !strings.Contains(body, "não pode ser baixado") {
			t.Errorf("%q pelo endereço: %d", x.scan, code)
		}
	}
	e.proj.evidence = nil
	_, body := get(t, c, e.srv.URL+"/projetos/5/exportar")
	wantAll(t, body, "Verificação de vírus: Limpo")
}

func TestAntivirusMenu(t *testing.T) {
	found := false
	for _, m := range visibleMenu(&rbac.Principal{Perms: rbac.Set{rbac.AdminAccess: true}}, antivirusPath) {
		for _, g := range m.Groups {
			for _, i := range g.Items {
				found = found || i.Href == antivirusPath && i.Current
			}
		}
	}
	if !found {
		t.Error("o menu da Administração não mostra o antivírus")
	}
}
