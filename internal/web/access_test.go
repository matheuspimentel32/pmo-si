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

// CanSee imita a regra da F7.5 e, no restrito, só os três do projeto. A regra completa está no itest.
func (m *memProjects) CanSee(_ context.Context, a project.Actor, id int64) (bool, error) {
	p, ok, _ := m.Get(context.Background(), id)
	open := p.Status != project.StatusDraft && !p.Restricted
	return ok && (open || a.BreakGlass || a.ID == p.RequesterID || a.ID == p.OwnerID || a.ID == p.ApproverID), nil
}
func sampleAccess() []project.AccessEntry {
	return []project.AccessEntry{{ID: 1, GroupID: 4, Name: "Leitores <b>", Level: project.LevelView},
		{ID: 2, UserID: 9, Name: "Elisa Faria", Level: project.LevelComment}}
}
func sampleAccessData() accessData {
	return accessData{Project: sampleProject(project.StatusPending), Entries: sampleAccess(), Users: samplePeople(), Groups: []project.Person{{ID: 7, Name: "Equipe"}}, Levels: accessLevels}
}
func (m *memProjects) Access(context.Context, int64) ([]project.AccessEntry, error) {
	return sampleAccess(), nil
}
func (m *memProjects) AccessChoices(context.Context) (users, groups []project.Person, err error) {
	return []project.Person{{ID: 3, Name: "Carla Nunes"}, {ID: 9, Name: "Elisa Faria"}, {ID: 6, Name: "Fábio Lins"}},
		[]project.Person{{ID: 4, Name: "Leitores"}, {ID: 7, Name: "Equipe"}}, nil
}
func (m *memProjects) SetRestricted(_ context.Context, a project.Actor, id int64, restricted bool) error {
	return m.record(projCall{Op: "restricted", Actor: a, ID: id, Arg: fmt.Sprint(restricted)})
}
func (m *memProjects) SetAccess(_ context.Context, a project.Actor, id, user, group int64, level string) error {
	return m.record(projCall{Op: "access_set", Actor: a, ID: id, Arg: fmt.Sprint(user, "|", group, "|", level)})
}
func (m *memProjects) RemoveAccess(_ context.Context, a project.Actor, id, item int64) error {
	return m.record(projCall{Op: "access_remove", Actor: a, ID: id, Arg: fmt.Sprint(item)})
}

const accessPath = "/projetos/5/acesso"

func TestAccessScreen(t *testing.T) {
	e, c, _ := planEnv(t, "carla.nunes@example.com")
	code, body := get(t, c, e.srv.URL+accessPath)
	wantAll(t, body, "Leitores &lt;b&gt;", `value="g4"`, `value="u9"`, `<option value="g7">Equipe</option>`, `<option value="u6">Fábio Lins</option>`)
	if code != 200 || strings.Contains(body, `<option value="u3">`) || strings.Contains(body, `<option value="u9">`) {
		t.Errorf("tela: %d; participante e quem já está na lista não aparecem para adicionar", code)
	}
	if _, body = get(t, c, e.srv.URL+"/projetos/5"); !strings.Contains(body, `href="`+accessPath+`"`) {
		t.Error("a ficha deveria ter o botão de alterar o acesso")
	}
	e, c, _ = planEnv(t, "fabio.lins@example.com") // vê o projeto aberto, mas não muda o acesso
	if resp, err := c.Get(e.srv.URL + accessPath); err != nil || resp.StatusCode != http.StatusSeeOther {
		t.Errorf("quem só vê deveria voltar à ficha: %v %v", resp.StatusCode, err)
	}
	if _, body = get(t, c, e.srv.URL+"/projetos/5"); strings.Contains(body, accessPath) || !strings.Contains(body, "Leitores") {
		t.Error("quem só vê lê a lista, sem o botão")
	}
}

func TestAccessSave(t *testing.T) {
	e, c, tok := planEnv(t, "carla.nunes@example.com")
	send := func(kv ...string) int {
		t.Helper()
		f := url.Values{"csrf": {tok}}
		for i := 0; i < len(kv); i += 2 {
			f.Set(kv[i], kv[i+1])
		}
		resp, _ := post(t, c, e.srv.URL+accessPath, f)
		return resp.StatusCode
	}
	for _, tc := range []struct {
		op, arg string
		form    []string
	}{
		{"restricted", "true", []string{"op", "visibility", "visibility", "restricted"}},
		{"restricted", "false", []string{"op", "visibility", "visibility", "open"}},
		{"access_set", "0|4|view", []string{"op", "set", "target", "g4", "level", "view"}},
		{"access_set", "9|0|comment", []string{"op", "set", "target", "u9", "level", "comment"}},
		{"access_remove", "2", []string{"op", "remove", "entry", "2"}},
	} {
		code := send(tc.form...)
		if call, _ := e.proj.last(); code != http.StatusSeeOther || call.Op != tc.op || strings.ReplaceAll(call.Arg, " ", "") != tc.arg || call.Actor.ID != 3 {
			t.Errorf("%v: %d %+v", tc.form, code, call)
		}
	}
	_, before := e.proj.last()
	for _, form := range [][]string{{"op", "visibility"}, {"op", "visibility", "visibility", "x"}, {"op", "outra"}, {}} {
		if code := send(form...); code != http.StatusBadRequest {
			t.Errorf("%v: %d", form, code)
		}
	}
	if _, n := e.proj.last(); n != before {
		t.Error("entrada inválida não chega ao armazenamento")
	}
	for err, want := range map[error]int{project.ErrNotAccessManager: 403, project.ErrInvalid: 400, project.ErrAccessLimit: 400, project.ErrNoChange: 303, project.ErrNotFound: 404} {
		e.proj.nextErr = err
		if code := send("op", "set", "target", "u9", "level", "view"); code != want {
			t.Errorf("%v: %d, esperado %d", err, code, want)
		}
	}
}

// TestRestrictedHiddenOnEveryRoute: fora do alcance, projeto restrito é igual a inexistente em toda rota.
func TestRestrictedHiddenOnEveryRoute(t *testing.T) {
	e := newEnv(t)
	e.proj.status, e.proj.restricted = project.StatusInProgress, true
	e.users.perms[6] = []string{"project.view", "project.create", "project.manage", "project.approve", "activity.update_own"}
	c := e.client(t)
	tok := e.login(t, c, "fabio.lins@example.com")
	f := projectForm(tok, "draft")
	for k, v := range map[string]string{"op": "pause", "dir": "up", "status": "in_progress", "decision": "approve", "reason": "Motivo", "body": "Olá", "name": "E"} {
		f.Set(k, v)
	}
	for _, route := range projectRoutesInSource(t) {
		path := e.srv.URL + strings.NewReplacer("{id}", "5", "{item}", "21", "{dep}", "1").Replace(route[1])
		code := 0
		if route[0] == "GET" {
			code, _ = get(t, c, path)
		} else {
			resp, _ := post(t, c, path, f)
			code = resp.StatusCode
		}
		if code != http.StatusNotFound {
			t.Errorf("%s %s: %d", route[0], route[1], code)
		}
	}
	if call, n := e.proj.last(); n != 0 {
		t.Errorf("nada deveria chegar ao armazenamento: %+v", call)
	}
}

func TestTVShowsOnlyOpenProjects(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "root@pmo-si.invalid")
	get(t, c, e.srv.URL+"/painel")
	if e.proj.lastFilter.Viewer != (project.Actor{ID: 9, BreakGlass: true}) && !e.proj.lastFilter.Viewer.BreakGlass {
		t.Errorf("painel lê como a pessoa: %+v", e.proj.lastFilter.Viewer)
	}
	get(t, c, e.srv.URL+tvPath)
	if e.proj.lastFilter.Viewer != (project.Actor{}) {
		t.Errorf("modo TV só mostra projetos abertos: %+v", e.proj.lastFilter.Viewer)
	}
}

func TestProjectFormSendsVisibility(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	f := projectForm(e.login(t, c, "carla.nunes@example.com"), "draft")
	for v, want := range map[string]bool{"restricted": true, "open": false} {
		f.Set("visibility", v)
		post(t, c, e.srv.URL+"/projetos/novo", f)
		if call, _ := e.proj.last(); call.In.Restricted != want {
			t.Errorf("%s: %+v", v, call.In)
		}
	}
}
