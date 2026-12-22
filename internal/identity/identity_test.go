package identity

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestValidateUser(t *testing.T) {
	ok := UserInput{Subject: "gabriel.souza", DisplayName: "Gabriel Souza", Email: "gabriel.souza@example.com"}
	if errs := ValidateUser(ok, true); len(errs) != 0 {
		t.Fatalf("válido recusado: %v", errs)
	}
	cases := map[string]struct {
		in    UserInput
		field string
	}{
		"subject vazio":       {UserInput{"", "Nome", "a@example.com"}, "subject"},
		"subject com espaço":  {UserInput{"a b", "Nome", "a@example.com"}, "subject"},
		"subject não ASCII":   {UserInput{"joão", "Nome", "a@example.com"}, "subject"},
		"subject longo":       {UserInput{strings.Repeat("a", 256), "Nome", "a@example.com"}, "subject"},
		"nome vazio":          {UserInput{"x", "", "a@example.com"}, "display_name"},
		"nome com controle":   {UserInput{"x", "Nome\u0000", "a@example.com"}, "display_name"},
		"nome longo":          {UserInput{"x", strings.Repeat("é", 201), "a@example.com"}, "display_name"},
		"e-mail sem @":        {UserInput{"x", "Nome", "example.com"}, "email"},
		"e-mail com dois @":   {UserInput{"x", "Nome", "a@b@example.com"}, "email"},
		"e-mail sem domínio":  {UserInput{"x", "Nome", "a@"}, "email"},
		"e-mail sem ponto":    {UserInput{"x", "Nome", "a@localhost"}, "email"},
		"e-mail com espaço":   {UserInput{"x", "Nome", "a b@example.com"}, "email"},
		"e-mail começa com @": {UserInput{"x", "Nome", "@example.com"}, "email"},
		"e-mail domínio .":    {UserInput{"x", "Nome", "a@.example.com"}, "email"},
		"e-mail longo demais": {UserInput{"x", "Nome", strings.Repeat("a", 250) + "@example.com"}, "email"},
	}
	for name, c := range cases {
		if _, bad := ValidateUser(c.in, true)[c.field]; !bad {
			t.Errorf("%s: esperava erro em %s", name, c.field)
		}
	}
	// Na edição o subject não é conferido (S3).
	if errs := ValidateUser(UserInput{DisplayName: "Nome", Email: "a@example.com"}, false); len(errs) != 0 {
		t.Fatalf("edição sem subject deveria passar: %v", errs)
	}
}

func TestClean(t *testing.T) {
	in := UserInput{"  s ", " Nome ", " a@example.com "}.Clean()
	if in.Subject != "s" || in.DisplayName != "Nome" || in.Email != "a@example.com" {
		t.Fatalf("Clean não tirou espaços: %+v", in)
	}
	g := GroupInput{" G ", " d "}.Clean()
	if g.Name != "G" || g.Description != "d" {
		t.Fatalf("Clean de grupo: %+v", g)
	}
}

func TestValidateGroup(t *testing.T) {
	if errs := ValidateGroup(GroupInput{Name: "Resposta a incidentes"}); len(errs) != 0 {
		t.Fatalf("válido recusado: %v", errs)
	}
	if _, bad := ValidateGroup(GroupInput{Name: ""})["name"]; !bad {
		t.Error("nome vazio deveria falhar")
	}
	if _, bad := ValidateGroup(GroupInput{Name: strings.Repeat("g", 101)})["name"]; !bad {
		t.Error("nome longo deveria falhar")
	}
	if _, bad := ValidateGroup(GroupInput{Name: "G", Description: strings.Repeat("d", 501)})["description"]; !bad {
		t.Error("descrição longa deveria falhar")
	}
	if _, bad := ValidateGroup(GroupInput{Name: "G\n"})["name"]; !bad {
		t.Error("controle no nome deveria falhar")
	}
}

func TestValidRole(t *testing.T) {
	for _, r := range Roles {
		if !ValidRole(r) {
			t.Errorf("%s deveria ser válido", r)
		}
	}
	for _, r := range []string{"", "root", "ADMIN", "admin "} {
		if ValidRole(r) {
			t.Errorf("%q não deveria ser válido", r)
		}
	}
}

func TestCheckGuards(t *testing.T) {
	cases := []struct {
		name          string
		before, after guardState
		want          error
	}{
		{"nada muda", guardState{true, 2}, guardState{true, 2}, nil},
		{"tira o próprio acesso", guardState{true, 2}, guardState{false, 1}, ErrSelfLockout},
		{"último admin", guardState{false, 1}, guardState{false, 0}, ErrLastAdmin},
		{"já começou sem admin", guardState{false, 0}, guardState{false, 0}, nil},
		{"ganha acesso", guardState{false, 0}, guardState{true, 1}, nil},
	}
	for _, c := range cases {
		if got := checkGuards(c.before, c.after); !errors.Is(got, c.want) {
			t.Errorf("%s: veio %v, esperado %v", c.name, got, c.want)
		}
	}
}

func TestIsDeniedAndReason(t *testing.T) {
	for err, reason := range map[error]string{ErrBreakGlass: "break_glass", ErrSelfLockout: "self_lockout",
		ErrLastAdmin: "last_admin", ErrSelfAssign: "self_assign"} {
		wrapped := fmt.Errorf("x: %w", err)
		if !IsDenied(wrapped) || denyReason(wrapped) != reason {
			t.Errorf("%v: recusa não reconhecida", err)
		}
	}
	for _, err := range []error{nil, ErrInvalid, ErrDuplicate, ErrNotFound, ErrNoChange} {
		if IsDenied(err) {
			t.Errorf("%v não é recusa por regra", err)
		}
	}
}

func TestJoinIDs(t *testing.T) {
	if got := joinIDs([]int64{3, 5, 8}); got != "3,5,8" {
		t.Fatalf("joinIDs: %q", got)
	}
	ids := make([]int64, 200)
	for i := range ids {
		ids[i] = int64(100000 + i)
	}
	got := joinIDs(ids)
	if len(got) > 504 || !strings.HasSuffix(got, ",...") {
		t.Fatalf("lista longa não foi cortada: %d", len(got))
	}
}

func TestChangedFields(t *testing.T) {
	if changedFields(true, true) != "display_name,email" || changedFields(false, false) != "none" ||
		changedFields(true, false) != "display_name" || changedFields(false, true) != "email" {
		t.Fatal("changedFields")
	}
}

func TestCheckSelfAssign(t *testing.T) {
	user, root := Actor{ID: 6}, Actor{ID: 9, BreakGlass: true}
	cases := []struct {
		name               string
		a                  Actor
		targetsSelf, allow bool
		want               error
	}{
		{"desligada, a si mesmo", user, true, false, ErrSelfAssign},
		{"ligada, a si mesmo", user, true, true, nil},
		{"desligada, a outra pessoa", user, false, false, nil},
		{"root fica fora (S9)", root, true, false, nil},
	}
	for _, c := range cases {
		if got := checkSelfAssign(c.a, c.targetsSelf, c.allow); !errors.Is(got, c.want) {
			t.Errorf("%s: veio %v", c.name, got)
		}
	}
}
