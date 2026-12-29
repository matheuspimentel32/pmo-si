package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"pmo-si/internal/project"
)

func TestNewFormErrors(t *testing.T) {
	sod := &notice{"error", "project.err.sod"}
	for name, c := range map[string]struct {
		n     *notice
		errs  project.FieldErrors
		title string
		items int
	}{
		"só campos":                       {nil, project.FieldErrors{"due": "x", "title": "y"}, "form.err.summary", 2},
		"aviso e campos":                  {&notice{"error", "details.err.submit"}, project.FieldErrors{"detail_scope": "x"}, "details.err.submit", 1},
		"aviso igual ao campo não repete": {sod, project.FieldErrors{"approver_id": sod.Key}, "form.err.summary", 1},
		"só aviso":                        {sod, nil, sod.Key, 0},
	} {
		got := newFormErrors(c.n, c.errs)
		if got == nil || got.Title != c.title || len(got.Items) != c.items {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if newFormErrors(nil, project.FieldErrors{}) != nil {
		t.Error("sem erro, não há aviso")
	}
	if got := newFormErrors(nil, project.FieldErrors{"due": "x", "title": "y"}); got.Items[0].Anchor != "campo-title" {
		t.Errorf("os campos saem na ordem da tela: %+v", got.Items)
	}
}

// Cada link do resumo leva a um campo que existe na página, uma vez só.
func TestErrorSummaryLinksToFields(t *testing.T) {
	e, c, tok := planEnv(t, "carla.nunes@example.com")
	link := regexp.MustCompile(`<li><a href="#(campo-[a-z_]+)">`)
	for path, tc := range map[string]struct {
		status string
		form   url.Values
		want   int
	}{
		"/projetos/novo":              {project.StatusInProgress, url.Values{"action": {"draft"}}, 5},
		"/projetos/5/editar":          {project.StatusDraft, url.Values{"action": {"submit"}, "title": {"X"}, "objective": {"X"}, "owner_id": {"3"}, "approver_id": {"1"}, "due": {"2027-01-31"}, "risk_data": {"yes"}, "risk_vendor": {"no"}, "risk_access": {"no"}}, len(project.Sections)},
		"/projetos/5/dados":           {project.StatusInProgress, url.Values{"detail_scope": {"a"}, "na_scope": {"1"}}, 3},
		"/projetos/5/atividades/nova": {project.StatusInProgress, url.Values{"weight": {"0"}, "reference": {"a\nb"}}, 6},
	} {
		e.proj.status = tc.status
		tc.form.Set("csrf", tok)
		resp, body := post(t, c, e.srv.URL+path, tc.form)
		links := link.FindAllStringSubmatch(body, -1)
		if resp.StatusCode != http.StatusBadRequest || len(links) != tc.want {
			t.Errorf("%s: %d, %d campos no resumo, esperado %d", path, resp.StatusCode, len(links), tc.want)
		}
		for _, l := range links {
			if n := strings.Count(body, ` id="`+l[1]+`"`); n != 1 {
				t.Errorf("%s: %s aparece %d vezes", path, l[1], n)
			}
		}
	}
}
