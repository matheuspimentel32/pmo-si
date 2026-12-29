package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/project"
)

// --- armazenamento falso (1.4): projeto 5 de Carla (3); a atividade 21 é de Ana (1) ---

func (m *memProjects) Plan(context.Context, int64) (project.Plan, error) {
	d := func(y int, mo time.Month, day int) time.Time { return time.Date(y, mo, day, 0, 0, 0, 0, time.UTC) }
	return project.Plan{
		{ID: 11, Name: "Preparo <i>", Position: 1, Version: 4, Activities: []project.Activity{
			{ID: 21, StageID: 11, Title: "Listar <b>contas", AssigneeID: 1, AssigneeName: "Ana Prado", Due: d(2020, 1, 2),
				Status: project.ActivityTodo, Weight: 3, Version: 7},
			{ID: 22, StageID: 11, Title: "Publicar", AssigneeID: 3, AssigneeName: "Carla Nunes", Due: d(2027, 4, 30),
				Status: project.ActivityDone, Weight: 1, Version: 1},
		}},
		{ID: 12, Name: "Vazia", Position: 2, Version: 1},
	}, nil
}
func (m *memProjects) PlanRights(_ context.Context, a project.Actor, p project.Project) (project.PlanRights, error) {
	return project.NewPlanRights(a, p, a.ID == 3, a.ID == 1 || a.ID == 3), nil
}
func (m *memProjects) Assignees(context.Context) ([]project.Person, error) {
	return samplePeople(), nil
}
func (m *memProjects) CreateStage(_ context.Context, a project.Actor, pid int64, name string) error {
	return m.record(projCall{Op: "stage_create", Actor: a, ID: pid, Arg: name})
}
func (m *memProjects) RenameStage(_ context.Context, a project.Actor, pid, id int64, v int, name string) error {
	return m.record(projCall{Op: "stage_rename", Actor: a, ID: pid, Arg: fmt.Sprint(id, "|", v, "|", name)})
}
func (m *memProjects) MoveStage(_ context.Context, a project.Actor, pid, id int64, v int, up bool) error {
	return m.record(projCall{Op: "stage_move", Actor: a, ID: pid, Arg: fmt.Sprint(id, "|", v, "|", up)})
}
func (m *memProjects) RemoveStage(_ context.Context, a project.Actor, pid, id int64, v int, reason string) error {
	return m.record(projCall{Op: "stage_remove", Actor: a, ID: pid, Arg: fmt.Sprint(id, "|", v, "|", reason)})
}
func (m *memProjects) CreateActivity(_ context.Context, a project.Actor, pid int64, in project.ActivityInput) error {
	return m.record(projCall{Op: "act_create", Actor: a, ID: pid, Arg: fmt.Sprintf("%+v", in)})
}
func (m *memProjects) UpdateActivity(_ context.Context, a project.Actor, pid, id int64, v int, in project.ActivityInput) error {
	return m.record(projCall{Op: "act_update", Actor: a, ID: pid, Arg: fmt.Sprintf("%d|%d|%+v", id, v, in)})
}
func (m *memProjects) RemoveActivity(_ context.Context, a project.Actor, pid, id int64, v int, reason string) error {
	return m.record(projCall{Op: "act_remove", Actor: a, ID: pid, Arg: fmt.Sprint(id, "|", v, "|", reason)})
}
func (m *memProjects) SetActivityStatus(_ context.Context, a project.Actor, pid, id int64, v int, ch project.StatusChange) error {
	m.file, m.depReason = ch.File, ch.DepReason
	return m.record(projCall{Op: "act_status", Actor: a, ID: pid, Arg: fmt.Sprint(id, "|", v, "|", ch.Status, "|", ch.Reason)})
}

func samplePlanView() planView {
	a := project.Activity{ID: 21, Title: "Listar", Status: project.ActivityBlocked, Weight: 2}
	return planView{Show: true, CanEdit: true, Total: 1, Open: 1, Stages: []stageView{{Stage: project.Stage{ID: 11, Name: "Preparo"},
		Items: []activityView{{Activity: a, Late: true, AfterDue: true, CanStatus: true, Next: otherStatuses(a.Status)}}, First: true}}}
}

func planEnv(t *testing.T, email string) (*env, *http.Client, string) {
	t.Helper()
	e := newEnv(t)
	e.proj.status = project.StatusInProgress
	c := e.client(t)
	return e, c, e.login(t, c, email)
}

func TestPlanSectionByRole(t *testing.T) {
	e, c, _ := planEnv(t, "carla.nunes@example.com")
	_, body := get(t, c, e.srv.URL+"/projetos/5")
	for _, want := range []string{"Listar &lt;b&gt;contas", "Preparo &lt;i&gt;", "<strong>1/2</strong>", "Atrasada", "Depois do prazo do projeto",
		"Peso: 3", `action="/projetos/5/etapas"`, `href="/projetos/5/atividades/nova?etapa=11"`,
		`action="/projetos/5/atividades/21/status"`, "Atividades abertas: <strong>1</strong>"} {
		if !strings.Contains(body, want) {
			t.Errorf("responsável: ficha sem %q", want)
		}
	}
	e, c, _ = planEnv(t, "ana.prado@example.com") // dona só da atividade 21
	_, body = get(t, c, e.srv.URL+"/projetos/5")
	if !strings.Contains(body, "/atividades/21/status") || strings.Contains(body, "/atividades/22/status") ||
		strings.Contains(body, "/atividades/21/editar") || strings.Contains(body, `action="/projetos/5/etapas"`) {
		t.Error("dona da atividade muda só o status da dela")
	}
	e, c, _ = planEnv(t, "fabio.lins@example.com")
	_, body = get(t, c, e.srv.URL+"/projetos/5")
	if !strings.Contains(body, "Publicar") || strings.Contains(body, "/status") || strings.Contains(body, "/editar") {
		t.Error("leitor vê o plano, sem ações")
	}
}

func TestPlanReadOnlyWhileAwaitingApproval(t *testing.T) {
	e, c, _ := planEnv(t, "carla.nunes@example.com")
	e.proj.status = project.StatusPending
	if _, body := get(t, c, e.srv.URL+"/projetos/5"); !strings.Contains(body, `id="etapas"`) ||
		strings.Contains(body, `action="/projetos/5/etapas"`) || strings.Contains(body, "/atividades/nova") {
		t.Error("aguardando aprovação, o plano aparece sem ações (F6, D1 = A)")
	}
	if code, _ := get(t, c, e.srv.URL+"/projetos/5/atividades/nova"); code != http.StatusForbidden {
		t.Errorf("nova atividade antes da aprovação: %d", code)
	}
}

func TestPlanEditRequiresManager(t *testing.T) {
	e, c, tok := planEnv(t, "fabio.lins@example.com")
	for _, path := range []string{"/projetos/5/atividades/nova", "/projetos/5/atividades/21/editar", "/projetos/5/etapas/11/editar"} {
		if code, _ := get(t, c, e.srv.URL+path); code != http.StatusForbidden {
			t.Errorf("GET %s: %d", path, code)
		}
	}
	for _, path := range []string{"/projetos/5/etapas", "/projetos/5/etapas/11/mover", "/projetos/5/etapas/12/remover",
		"/projetos/5/atividades/nova", "/projetos/5/atividades/21/remover"} {
		f := url.Values{"csrf": {tok}, "name": {"X"}, "dir": {"up"}, "reason": {"motivo"}}
		if resp, _ := post(t, c, e.srv.URL+path, f); resp.StatusCode != http.StatusForbidden {
			t.Errorf("POST %s: %d", path, resp.StatusCode)
		}
	}
	if _, n := e.proj.last(); n != 0 {
		t.Error("nada deveria chegar ao store")
	}
}

func TestStageActions(t *testing.T) {
	e, c, tok := planEnv(t, "carla.nunes@example.com")
	cases := []struct {
		path    string
		f       url.Values
		op, arg string
		msg     string
	}{
		{"/projetos/5/etapas", url.Values{"name": {"Nova"}}, "stage_create", "Nova", "stage_saved"},
		{"/projetos/5/etapas/11/editar", url.Values{"name": {"Outro"}, "version": {"4"}}, "stage_rename", "11|4|Outro", "stage_saved"},
		{"/projetos/5/etapas/11/mover", url.Values{"dir": {"down"}, "version": {"4"}}, "stage_move", "11|4|false", "stage_moved"},
		{"/projetos/5/etapas/12/remover", url.Values{"reason": {" Não precisa "}, "version": {"x"}}, "stage_remove", "12|0|Não precisa", "stage_removed"},
	}
	for _, cs := range cases {
		cs.f.Set("csrf", tok)
		resp, _ := post(t, c, e.srv.URL+cs.path, cs.f)
		if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || loc != "/projetos/5?m="+cs.msg+"#etapas" {
			t.Errorf("%s: %d %s", cs.path, resp.StatusCode, loc)
		}
		call, _ := e.proj.last()
		if call.Op != cs.op || strings.ReplaceAll(call.Arg, " | ", "|") != cs.arg || call.ID != 5 || call.Actor.ID != 3 {
			t.Errorf("%s: chamada %+v", cs.path, call)
		}
	}
	errs := []struct {
		path string
		f    url.Values
		err  error
		code int
		msg  string
	}{
		{"/projetos/5/etapas", url.Values{"name": {""}}, project.ErrInvalid, 400, "Informe um nome"},
		{"/projetos/5/etapas", url.Values{"name": {"Digitada"}}, project.ErrLimit, 400, `value="Digitada"`},
		{"/projetos/5/etapas/11/editar", url.Values{"name": {"X"}}, project.ErrItemChanged, 409, "Este item foi alterado"},
		{"/projetos/5/etapas/12/remover", url.Values{"reason": {"motivo"}}, project.ErrStageNotEmpty, 400, "sem atividades"},
		{"/projetos/5/etapas", url.Values{"name": {"Preparo"}}, project.ErrStageExists, 400, "já tem uma etapa com esse nome"},
		{"/projetos/5/etapas/12/editar", url.Values{"name": {"Preparo"}}, project.ErrStageExists, 400, "já tem uma etapa com esse nome"},
		{"/projetos/5/etapas/12/remover", url.Values{"reason": {""}}, nil, 400, "Escreva o motivo"},
		{"/projetos/5/etapas/11/mover", url.Values{"dir": {"lado"}}, nil, 400, ""},
		{"/projetos/5/etapas/99/editar", url.Values{"name": {"X"}}, nil, 404, ""},
	}
	for _, cs := range errs {
		e.proj.nextErr = cs.err
		cs.f.Set("csrf", tok)
		resp, body := post(t, c, e.srv.URL+cs.path, cs.f)
		if resp.StatusCode != cs.code || !strings.Contains(body, cs.msg) {
			t.Errorf("%s %v: %d", cs.path, cs.err, resp.StatusCode)
		}
	}
}

func activityForm(tok string) url.Values {
	return url.Values{"csrf": {tok}, "title": {" Testar <x> "}, "stage_id": {"11"}, "assignee_id": {"1"}, "due": {"2027-02-01"}, "weight": {""}}
}

func TestActivityCreateAndUpdate(t *testing.T) {
	e, c, tok := planEnv(t, "carla.nunes@example.com")
	resp, _ := post(t, c, e.srv.URL+"/projetos/5/atividades/nova", activityForm(tok))
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("criar: %d", resp.StatusCode)
	}
	if call, _ := e.proj.last(); call.Op != "act_create" || call.Arg != "{StageID:11 Title:Testar <x> AssigneeID:1 Due:2027-02-01 Weight:1 Reference:}" {
		t.Errorf("chamada %+v", call)
	}
	_, n := e.proj.last()
	bad := activityForm(tok)
	bad.Set("due", "2020-01-02")
	resp, body := post(t, c, e.srv.URL+"/projetos/5/atividades/nova", bad)
	if _, now := e.proj.last(); resp.StatusCode != http.StatusBadRequest || now != n || !strings.Contains(body, "Testar &lt;x&gt;") {
		t.Errorf("prazo vencido na criação: %d", resp.StatusCode)
	}
	// Na edição, o prazo vencido que não mudou continua valendo.
	bad.Set("version", "7")
	if resp, _ := post(t, c, e.srv.URL+"/projetos/5/atividades/21/editar", bad); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("editar sem mexer no prazo: %d", resp.StatusCode)
	}
	if call, _ := e.proj.last(); call.Op != "act_update" || !strings.HasPrefix(call.Arg, "21|7|") {
		t.Errorf("chamada %+v", call)
	}
	e.proj.nextErr = project.ErrAssigneeRole
	resp, body = post(t, c, e.srv.URL+"/projetos/5/atividades/nova", activityForm(tok))
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "não pode receber atividades") {
		t.Errorf("pessoa sem papel: %d", resp.StatusCode)
	}
	resp, _ = post(t, c, e.srv.URL+"/projetos/5/atividades/21/remover", url.Values{"csrf": {tok}, "reason": {"Duplicada"}, "version": {"7"}})
	if call, _ := e.proj.last(); resp.StatusCode != http.StatusSeeOther || call.Op != "act_remove" {
		t.Errorf("remover: %d %+v", resp.StatusCode, call)
	}
}

func TestActivityStatus(t *testing.T) {
	e, c, tok := planEnv(t, "ana.prado@example.com")
	path := e.srv.URL + "/projetos/5/atividades/21/status"
	resp, _ := post(t, c, path, url.Values{"csrf": {tok}, "status": {"in_progress"}, "version": {"7"}})
	if call, _ := e.proj.last(); resp.StatusCode != http.StatusSeeOther || call.Op != "act_status" || call.Actor.ID != 1 {
		t.Fatalf("mudar status: %d %+v", resp.StatusCode, call)
	}
	_, n := e.proj.last()
	resp, body := post(t, c, path, url.Values{"csrf": {tok}, "status": {"blocked"}, "version": {"7"}})
	if _, now := e.proj.last(); resp.StatusCode != http.StatusBadRequest || now != n || !strings.Contains(body, "Escreva o motivo") ||
		!strings.Contains(body, `<option value="blocked" selected>`) {
		t.Errorf("bloquear sem motivo: %d", resp.StatusCode)
	}
	if resp, _ := post(t, c, path, url.Values{"csrf": {tok}, "status": {"apagar"}}); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status desconhecido: %d", resp.StatusCode)
	}
	if resp, _ := post(t, c, path, url.Values{"csrf": {"x"}, "status": {"done"}}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("CSRF: %d", resp.StatusCode)
	}
	for err, code := range map[error]int{project.ErrNotAssignee: 403, project.ErrItemChanged: 409, project.ErrNotFound: 404} {
		e.proj.nextErr = err
		if resp, _ := post(t, c, path, url.Values{"csrf": {tok}, "status": {"done"}, "version": {"7"}}); resp.StatusCode != code {
			t.Errorf("%v: %d", err, resp.StatusCode)
		}
	}
}

func TestCompleteWithOpenActivitiesAsksReason(t *testing.T) {
	e, c, tok := planEnv(t, "carla.nunes@example.com")
	e.proj.nextErr = project.ErrOpenActivities
	resp, body := post(t, c, e.srv.URL+"/projetos/5/acao", url.Values{"csrf": {tok}, "op": {"complete"}, "seen": {"in_progress"}})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Há atividades abertas") {
		t.Errorf("D4 = A: %d", resp.StatusCode)
	}
}

func TestPlanDictionaryKeys(t *testing.T) {
	dicts, err := LoadDicts()
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{"history.stage_create", "history.stage_update", "history.stage_move", "history.stage_remove",
		"history.activity_create", "history.activity_update", "history.activity_remove", "history.activity_status",
		"history.field.title", "history.field.assignee", "history.field.stage", "history.field.weight"}
	for _, st := range project.ActivityStatuses {
		keys = append(keys, "activity.status."+st)
	}
	for _, lang := range []string{LangPT, LangEN} {
		for _, k := range keys {
			if v := dicts.T(lang, k); v == "" || v == k {
				t.Errorf("%s sem %s", lang, k)
			}
		}
	}
}
