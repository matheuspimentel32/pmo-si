package web

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"pmo-si/internal/project"
)

// projectRoutesInSource lê do código toda rota com o id do projeto: rota nova entra no teste sozinha.
func projectRoutesInSource(t *testing.T) [][2]string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`h\("(GET|POST) (/(?:projetos|aprovacoes)/\{id\}[^"]*)"`)
	var out [][2]string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			out = append(out, [2]string{m[1], m[2]})
		}
	}
	// As das dependências são montadas com uma constante.
	const base = "/projetos/{id}/atividades/{item}/dependencias"
	out = append(out, [2]string{"GET", base}, [2]string{"POST", base}, [2]string{"POST", base + "/{dep}/remover"}, [2]string{"POST", base + "/{dep}/resolver"})
	if len(out) < 30 {
		t.Fatalf("só %d rotas encontradas: o padrão do teste envelheceu", len(out))
	}
	return out
}

// TestDraftHiddenOnEveryRoute: para quem não é envolvido, rascunho e projeto inexistente são iguais (F7.5).
func TestDraftHiddenOnEveryRoute(t *testing.T) {
	e := newEnv(t)
	e.users.perms[6] = []string{"project.view", "project.create", "project.manage", "project.approve", "activity.update_own"}
	c := e.client(t)
	tok := e.login(t, c, "fabio.lins@example.com")
	f := projectForm(tok, "draft")
	for k, v := range map[string]string{"op": "pause", "dir": "up", "status": "in_progress", "decision": "approve", "reason": "Motivo", "body": "Olá", "name": "E"} {
		f.Set(k, v)
	}
	clean := func(body, path string) string { // o link do idioma leva o endereço da página
		return strings.NewReplacer(path, "", strings.ToLower(url.QueryEscape(path)), "").Replace(body)
	}
	for _, route := range projectRoutesInSource(t) {
		ask := func(id string) (int, string) {
			path := strings.NewReplacer("{id}", id, "{item}", "21", "{dep}", "1").Replace(route[1])
			if route[0] == "GET" {
				code, body := get(t, c, e.srv.URL+path)
				return code, clean(body, path)
			}
			resp, body := post(t, c, e.srv.URL+path, f)
			return resp.StatusCode, clean(body, path)
		}
		code, body := ask("5")
		none, noneBody := ask("77")
		if code != http.StatusNotFound || none != code || body != noneBody {
			t.Errorf("%s %s: rascunho %d, inexistente %d, corpo igual: %t", route[0], route[1], code, none, body == noneBody)
		}
	}
	if call, n := e.proj.last(); n != 0 {
		t.Errorf("nada deveria chegar ao armazenamento: %+v", call)
	}
	if !e.audit.has("access.denied") {
		t.Error("a recusa deveria virar evento")
	}
	e.proj.status = project.StatusPending
	for _, path := range []string{"", "/exportar", "/exportar.csv", "/exportar.pdf"} {
		if code, _ := get(t, c, e.srv.URL+"/projetos/5"+path); code != 200 {
			t.Errorf("depois do envio, %q: %d", path, code)
		}
	}
}

func TestDraftOpenToInvolved(t *testing.T) {
	for _, email := range []string{"carla.nunes@example.com", "ana.prado@example.com", "root@pmo-si.invalid"} {
		e := newEnv(t)
		c := e.client(t)
		e.login(t, c, email)
		for _, path := range []string{"", "/exportar", "/exportar.pdf"} {
			if code, _ := get(t, c, e.srv.URL+"/projetos/5"+path); code != 200 {
				t.Errorf("%s em %q: %d", email, path, code)
			}
		}
	}
}

// A ficha diz quem pode ver: rascunho e rascunho cancelado não prometem "todas as pessoas" (12.1).
func TestDraftSaysWhoSees(t *testing.T) {
	const onlyThree, everyone = "ele é um rascunho ou foi cancelado como rascunho", "Todas as pessoas com acesso aos projetos"
	for name, tc := range map[string]struct {
		status, action string
		draft          bool
	}{
		"rascunho":                 {project.StatusDraft, "", true},
		"cancelado como rascunho":  {project.StatusCancelled, project.ActCancelDraft, true},
		"cancelado pelo aprovador": {project.StatusCancelled, "cancel", false},
	} {
		e, c, _ := planEnv(t, "carla.nunes@example.com")
		e.proj.status, e.proj.history = tc.status, []project.HistoryEntry{{Action: "create"}}
		if tc.action != "" {
			e.proj.history = append(e.proj.history, project.HistoryEntry{Action: tc.action})
		}
		_, body := get(t, c, e.srv.URL+"/projetos/5")
		if strings.Contains(body, onlyThree) != tc.draft || strings.Contains(body, everyone) == tc.draft {
			t.Errorf("%s: texto de quem pode ver", name)
		}
		if strings.Contains(body, "Visibilidade depois do envio") != (tc.status == project.StatusDraft) {
			t.Errorf("%s: visibilidade depois do envio", name)
		}
	}
}
