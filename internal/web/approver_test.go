package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"pmo-si/internal/project"
)

func (m *memProjects) ChangeApprover(_ context.Context, a project.Actor, pid int64, seen string, seenApprover, approver int64, reason string) error {
	return m.record(projCall{Op: "approver", Actor: a, ID: pid, Arg: fmt.Sprint(seen, "|", seenApprover, "|", approver, "|", reason)})
}

// open devolve a resposta do GET, para conferir o redirecionamento.
func open(t *testing.T, c *http.Client, u string) *http.Response {
	t.Helper()
	resp, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestChangeApproverScreen(t *testing.T) {
	e := newEnv(t)
	e.proj.status = project.StatusPending
	c := e.client(t)
	tok := e.login(t, c, "ana.prado@example.com")
	page := e.srv.URL + "/projetos/5/aprovador"
	f := url.Values{"csrf": {tok}, "seen": {"pending_approval"}, "seen_approver": {"1"}, "approver_id": {"2"}, "reason": {"Férias"}}

	_, body := get(t, c, e.srv.URL+"/projetos/5")
	wantAll(t, body, `href="/projetos/5/aprovador"`)
	posted, _ := post(t, c, page, f)
	for name, resp := range map[string]*http.Response{"GET": open(t, c, page), "POST": posted} {
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/reauth?next=/projetos/5/aprovador" {
			t.Errorf("%s sem confirmar a senha: %d %s", name, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	if _, n := e.proj.last(); n != 0 {
		t.Error("sem confirmar a senha, nada muda")
	}
	reauth(t, e, c, tok)
	_, body = get(t, c, page)
	wantAll(t, body, "Aprovador atual", "Ana Prado", `name="seen_approver" value="1"`)
	if strings.Contains(body, `<option value="1">`) || strings.Contains(body, `<option value="3">`) {
		t.Error("o atual, quem cadastrou e o responsável não são opção")
	}
	resp, _ := post(t, c, page, f)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/projetos/5?m=approver" {
		t.Errorf("troca: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if e.alerts.sent != 1 {
		t.Errorf("o novo aprovador é avisado na hora: %d", e.alerts.sent)
	}
	if last, _ := e.proj.last(); last.Op != "approver" || last.Arg != "pending_approval|1|2|Férias" {
		t.Errorf("chamada: %+v", last)
	}
	for err, want := range map[error]int{project.ErrApproverChanged: 409, project.ErrStatus: 409, project.ErrSoD: 403, project.ErrApproverRole: 403,
		project.ErrSelfAssign: 403, project.ErrNotApprover: 403, project.ErrNoChange: 400, project.ErrInvalid: 400, project.ErrNotFound: 404} {
		e.proj.nextErr = err
		if resp, body := post(t, c, page, f); resp.StatusCode != want || (want != 404 && !strings.Contains(body, "Férias</textarea>")) {
			t.Errorf("%v: %d", err, resp.StatusCode)
		}
	}
	_, before := e.proj.last()
	f.Set("reason", " ")
	if resp, _ := post(t, c, page, f); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("sem motivo: %d", resp.StatusCode)
	}
	if _, n := e.proj.last(); n != before {
		t.Error("sem motivo não chega ao armazenamento")
	}

	c2 := e.client(t)
	e.login(t, c2, "carla.nunes@example.com")
	if _, body := get(t, c2, e.srv.URL+"/projetos/5"); strings.Contains(body, "/projetos/5/aprovador") {
		t.Error("o responsável não troca o aprovador")
	}
	if resp := open(t, c2, page); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/projetos/5" {
		t.Errorf("quem não pode volta à ficha: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}
