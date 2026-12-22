package rbac

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"pmo-si/internal/audit"
)

func TestBreakGlassHasEverythingIncludingApprove(t *testing.T) {
	s := BreakGlassSet()
	for _, p := range All {
		if !s.Has(p) {
			t.Fatalf("root sem %s", p)
		}
	}
	if !s.Has(ProjectApprove) {
		t.Fatal("root deveria aprovar (D1.1)")
	}
}

func TestFromCodesIgnoresUnknown(t *testing.T) {
	s := FromCodes([]string{"project.view", "hack.all"})
	if !s.Has(ProjectView) || len(s) != 1 {
		t.Fatalf("conjunto errado: %v", s)
	}
}

type rec struct{ events []audit.Event }

func (r *rec) Record(_ context.Context, e audit.Event) error {
	r.events = append(r.events, e)
	return nil
}

func run(p *Principal, perm Permission) (*httptest.ResponseRecorder, *rec) {
	rc := &rec{}
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	no := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(403) })
	req := httptest.NewRequest("GET", "/aprovacoes", nil)
	if p != nil {
		req = req.WithContext(WithPrincipal(req.Context(), p))
	}
	w := httptest.NewRecorder()
	Require(rc, perm, no, ok).ServeHTTP(w, req)
	return w, rc
}

func TestRequireDeniesAndAudits(t *testing.T) {
	admin := &Principal{UserID: 6, Perms: FromCodes([]string{"admin.access", "project.view"})}
	w, rc := run(admin, ProjectApprove)
	if w.Code != 403 {
		t.Fatalf("admin não pode aprovar: %d", w.Code)
	}
	if len(rc.events) != 1 || rc.events[0].Type != audit.AccessDenied || *rc.events[0].ActorID != 6 {
		t.Fatal("negação sem evento correto")
	}
	if w, _ := run(nil, ProjectView); w.Code != 403 {
		t.Fatal("anônimo deveria ser negado")
	}
}

func TestRequireAllows(t *testing.T) {
	approver := &Principal{UserID: 1, Perms: FromCodes([]string{"project.approve"})}
	if w, rc := run(approver, ProjectApprove); w.Code != 200 || len(rc.events) != 0 {
		t.Fatal("aprovador deveria passar sem evento de negação")
	}
}
