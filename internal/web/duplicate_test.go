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

func (m *memProjects) Duplicate(_ context.Context, a project.Actor, src int64, c project.CopyInput) (project.Copied, error) {
	return project.Copied{ID: 43, Moved: m.moved}, m.record(projCall{Op: "duplicate", Actor: a, ID: src, Arg: fmt.Sprint(c.Title, "|", c.OwnerID, "|", c.ApproverID, "|", c.Due)})
}

func TestDuplicateScreen(t *testing.T) {
	e := newEnv(t)
	e.proj.status = project.StatusRejected
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	page := e.srv.URL + "/projetos/5/duplicar"
	_, body := get(t, c, e.srv.URL+"/projetos/5")
	wantAll(t, body, `href="/projetos/5/duplicar"`)
	_, body = get(t, c, page)
	wantAll(t, body, `value="Cópia de Revisão de acessos &lt;b&gt;"`, `<option value="1" selected>`, `<option value="3" selected>`, `value="2027-03-31"`)

	f := url.Values{"csrf": {tok}, "title": {" Nova "}, "owner_id": {"3"}, "approver_id": {"1"}, "due": {"2027-04-30"}}
	resp, _ := post(t, c, page, f)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/projetos/43?m=duplicated" {
		t.Errorf("copiar: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if call, _ := e.proj.last(); call.Op != "duplicate" || call.ID != 5 || call.Arg != "Nova|3|1|2027-04-30" {
		t.Errorf("chamada: %+v", call)
	}
	e.proj.moved = 2
	if resp, _ := post(t, c, page, f); resp.Header.Get("Location") != "/projetos/43?m=duplicated_moved" {
		t.Errorf("com atividades passadas ao responsável: %s", resp.Header.Get("Location"))
	}
	for err, want := range map[error]int{project.ErrSoD: 403, project.ErrApproverRole: 403, project.ErrOwnerRole: 403, project.ErrAssigneeRole: 403,
		project.ErrInvalid: 400, project.ErrNotFound: 404} {
		e.proj.nextErr = err
		if resp, body := post(t, c, page, f); resp.StatusCode != want || (want != 404 && !strings.Contains(body, `value="Nova"`)) {
			t.Errorf("%v: %d", err, resp.StatusCode)
		}
	}
	_, before := e.proj.last()
	f.Set("due", "2020-01-01")
	f.Set("title", "")
	resp, body = post(t, c, page, f)
	if resp.StatusCode != http.StatusBadRequest || strings.Count(body, `class="field-error"`) != 2 {
		t.Errorf("campos inválidos: %d", resp.StatusCode)
	}
	if _, n := e.proj.last(); n != before {
		t.Error("campos inválidos não chegam ao armazenamento")
	}
}

// Quem aprova a origem vira solicitante da cópia: não é sugerido nem oferecido como aprovador (SD1).
func TestDuplicateByApprover(t *testing.T) {
	e := newEnv(t)
	e.users.perms[1] = append(e.users.perms[1], "project.create")
	e.proj.status = project.StatusInProgress
	c := e.client(t)
	e.login(t, c, "ana.prado@example.com")
	_, body := get(t, c, e.srv.URL+"/projetos/5/duplicar")
	_, approvers, _ := strings.Cut(body, `name="approver_id"`)
	if approvers == "" || strings.Contains(approvers, `<option value="1"`) || strings.Contains(approvers, " selected") {
		t.Error("a própria pessoa não é opção de aprovador")
	}
}

func TestDuplicateNeedsCreate(t *testing.T) {
	e := newEnv(t)
	e.users.perms[3] = []string{"project.view"}
	e.proj.status = project.StatusDone
	c := e.client(t)
	e.login(t, c, "carla.nunes@example.com")
	if _, body := get(t, c, e.srv.URL+"/projetos/5"); strings.Contains(body, "/duplicar") {
		t.Error("botão só para quem cadastra projeto")
	}
	if code, _ := get(t, c, e.srv.URL+"/projetos/5/duplicar"); code != http.StatusForbidden {
		t.Errorf("sem permissão: %d", code)
	}
}
