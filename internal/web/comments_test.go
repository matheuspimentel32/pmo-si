package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"pmo-si/internal/project"
)

func TestCommentsOnProjectView(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	_, body := get(t, c, e.srv.URL+"/projetos/5")
	wantAll(t, body, "Falta o &lt;b&gt;fornecedor", "Comentário removido", `action="/projetos/5/comentarios"`, `/comentarios/31/remover"`)
	if strings.Contains(body, `/comentarios/32/remover"`) || strings.Contains(body, `/comentarios/33/remover"`) {
		t.Error("remover só aparece no próprio comentário ainda no ar")
	}
	resp, _ := post(t, c, e.srv.URL+"/projetos/5/comentarios", url.Values{"csrf": {tok}, "body": {"Olá"}})
	if call, _ := e.proj.last(); resp.Header.Get("Location") != "/projetos/5?m=comment_added#comentarios" || call.Op != "comment" || call.Actor.ID != 3 || call.Arg != "Olá" {
		t.Fatalf("comentar: %d %+v", resp.StatusCode, call)
	}
	resp, _ = post(t, c, e.srv.URL+"/projetos/5/comentarios/31/remover", url.Values{"csrf": {tok}})
	if call, _ := e.proj.last(); resp.StatusCode != http.StatusSeeOther || call.Op != "comment_remove" || call.Arg != "31" {
		t.Fatalf("remover: %d %+v", resp.StatusCode, call)
	}
	for err, want := range map[error]int{project.ErrComment: 400, project.ErrNotCommenter: 403, project.ErrNotAuthor: 403,
		project.ErrStatus: 409, project.ErrNotFound: 404, errors.New("banco"): 500} {
		e.proj.nextErr = err
		resp, body := post(t, c, e.srv.URL+"/projetos/5/comentarios", url.Values{"csrf": {tok}, "body": {"texto <i>"}})
		if resp.StatusCode != want || want < 404 && !strings.Contains(body, "texto &lt;i&gt;</textarea>") {
			t.Errorf("%v: %d", err, resp.StatusCode)
		}
	}
	_, n := e.proj.last()
	if resp, _ := post(t, c, e.srv.URL+"/projetos/5/comentarios", url.Values{"body": {"x"}}); resp.StatusCode != 403 {
		t.Errorf("sem CSRF: %d", resp.StatusCode)
	}
	if _, now := e.proj.last(); now != n {
		t.Error("sem CSRF nada é gravado")
	}
	c2 := e.client(t)
	e.login(t, c2, "fabio.lins@example.com")
	e.proj.status = project.StatusInProgress
	if code, body := get(t, c2, e.srv.URL+"/projetos/5"); code != 200 || strings.Contains(body, `/comentarios"`) {
		t.Error("quem só lê não vê o campo")
	}
}

func TestHealth(t *testing.T) {
	e := newEnv(t)
	code, body := get(t, e.client(t), e.srv.URL+"/health")
	if code != 200 || body != "ok\n" {
		t.Fatalf("saúde: %d %q", code, body)
	}
	down := &Server{d: Deps{Logger: slog.New(slog.DiscardHandler), Ping: func(context.Context) error { return errors.New("senha do banco") }}}
	w := httptest.NewRecorder()
	down.health(w, httptest.NewRequest("GET", "/health", nil))
	if w.Code != 503 || w.Body.String() != "unavailable\n" {
		t.Errorf("banco fora: %d %q", w.Code, w.Body.String())
	}
}
