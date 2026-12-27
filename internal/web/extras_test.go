package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"pmo-si/internal/project"
	"pmo-si/internal/settings"
)

func sampleTemplates() []settings.Template {
	return []settings.Template{{ID: 1, Name: "Modelo <b>", Stages: []string{"Um", "Dois"}, Active: true, Version: 1}, {ID: 2, Name: "Antigo", Stages: []string{"X"}, Version: 3}}
}

func (m *memSettings) Templates(context.Context, bool) ([]settings.Template, error) {
	return sampleTemplates(), nil
}
func (m *memSettings) SaveTemplate(_ context.Context, _ settings.Actor, t settings.Template) error {
	m.saved = t
	return m.saveEr
}

func (m *memProjects) ApplyTemplate(_ context.Context, a project.Actor, pid, tid int64) error {
	return m.record(projCall{Op: "template", Actor: a, ID: pid, Arg: fmt.Sprint(tid)})
}
func (m *memProjects) SetReference(_ context.Context, a project.Actor, pid int64, key string) error {
	return m.record(projCall{Op: "reference", Actor: a, ID: pid, Arg: key})
}
func (m *memProjects) ChangeOwner(_ context.Context, a project.Actor, pid int64, seen string, seenOwner, owner int64, reason string) error {
	return m.record(projCall{Op: "owner", Actor: a, ID: pid, Arg: fmt.Sprint(seen, "|", seenOwner, "|", owner, "|", reason)})
}

func TestOwnerReferenceAndTemplateActions(t *testing.T) {
	e, c, tok := planEnv(t, "carla.nunes@example.com")
	base := e.srv.URL + "/projetos/5"
	_, body := get(t, c, base+"/editar")
	wantAll(t, body, `action="/projetos/5/referencia"`)
	post(t, c, base+"/responsavel", url.Values{"csrf": {tok}, "seen": {"in_progress"}, "seen_owner": {"3"}, "owner_id": {"4"}, "reason": {"Férias"}})
	if last, _ := e.proj.last(); last.Op != "owner" || last.Arg != "in_progress|3|4|Férias" {
		t.Errorf("responsável: %+v", last)
	}
	if resp, _ := post(t, c, base+"/responsavel", url.Values{"csrf": {tok}, "owner_id": {"4"}}); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("sem motivo: %d", resp.StatusCode)
	}
	for err, want := range map[error]int{project.ErrOwnerChanged: 409, project.ErrSoD: 403, project.ErrOwnerRole: 403, project.ErrSelfAssign: 403} {
		e.proj.nextErr = err
		if resp, _ := post(t, c, base+"/responsavel", url.Values{"csrf": {tok}, "owner_id": {"4"}, "reason": {"Motivo"}}); resp.StatusCode != want {
			t.Errorf("%v: %d", err, resp.StatusCode)
		}
	}
	post(t, c, base+"/referencia", url.Values{"csrf": {tok}, "reference": {"SEC-1"}})
	if last, _ := e.proj.last(); last.Op != "reference" || last.Arg != "SEC-1" {
		t.Errorf("referência: %+v", last)
	}
	e.proj.nextErr = project.ErrInvalid
	if resp, body := post(t, c, base+"/referencia", url.Values{"csrf": {tok}, "reference": {"x"}}); resp.StatusCode != 400 || !strings.Contains(body, "até 200 caracteres") {
		t.Errorf("chave inválida: %d", resp.StatusCode)
	}
	post(t, c, base+"/modelo", url.Values{"csrf": {tok}, "template_id": {"2"}})
	if last, _ := e.proj.last(); last.Op != "template" || last.Arg != "2" {
		t.Errorf("modelo: %+v", last)
	}
	e.proj.nextErr = project.ErrHasStages
	if resp, _ := post(t, c, base+"/modelo", url.Values{"csrf": {tok}, "template_id": {"2"}}); resp.StatusCode != 400 {
		t.Errorf("projeto com etapas: %d", resp.StatusCode)
	}
}

func TestTemplatesAdmin(t *testing.T) {
	e := newEnv(t)
	e.users.perms[6] = append(e.users.perms[6], "admin.params.manage")
	c := e.client(t)
	tok := e.login(t, c, "fabio.lins@example.com")
	reauth(t, e, c, tok)
	_, body := get(t, c, e.srv.URL+"/admin/modelos")
	wantAll(t, body, "Modelo &lt;b&gt;", "Um\nDois", "Desativado")
	post(t, c, e.srv.URL+"/admin/modelos", url.Values{"csrf": {tok}, "id": {"2"}, "version": {"3"}, "name": {" Novo "}, "stages": {"A\r\n\r\nB"}, "active": {"1"}})
	if s := e.settings.saved; s.ID != 2 || s.Version != 3 || s.Name != "Novo" || len(s.Stages) != 2 || !s.Active {
		t.Errorf("modelo: %+v", s)
	}
	e.settings.saveEr = settings.ErrDuplicate
	if resp, body := post(t, c, e.srv.URL+"/admin/modelos", url.Values{"csrf": {tok}, "name": {"Digitado"}, "stages": {"A"}}); resp.StatusCode != http.StatusConflict || !strings.Contains(body, "Digitado") {
		t.Errorf("nome repetido devolve o que foi digitado: %d", resp.StatusCode)
	}
	if code, _ := get(t, c, e.srv.URL+"/admin/parametros/jira"); code != http.StatusNotFound {
		t.Errorf("a tela do Jira saiu: %d", code)
	}
}
