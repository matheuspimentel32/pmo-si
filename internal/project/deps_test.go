package project

import (
	"errors"
	"strings"
	"testing"
)

func TestDepInput(t *testing.T) {
	cases := []struct {
		in DepInput
		ok bool
	}{
		{DepInput{Kind: DepActivity, TargetID: 1}, true},
		{DepInput{Kind: DepActivity}, false},
		{DepInput{Kind: DepProject, TargetID: 2, Party: "ignorado"}, true},
		{DepInput{Kind: DepExternal, Party: " Área X "}, true},
		{DepInput{Kind: DepExternal, TargetID: 5}, false},
		{DepInput{Kind: DepExternal, Party: strings.Repeat("a", 101)}, false},
		{DepInput{Kind: "x", TargetID: 1}, false},
		{DepInput{Kind: DepProject, TargetID: 2, Note: strings.Repeat("a", 501)}, false},
	}
	for _, c := range cases {
		if got := c.in.Clean().Valid(); got != c.ok {
			t.Errorf("%+v: %v", c.in, got)
		}
	}
	if in := (DepInput{Kind: DepProject, TargetID: 2, Party: "x"}).Clean(); in.Party != "" {
		t.Error("nome externo não vale para projeto")
	}
}

func TestCheckResolve(t *testing.T) {
	s := state{people: people{requester: 1, owner: 2, approver: 3}, status: StatusPaused}
	owner := manager{actor: Actor{ID: 2}, hasManage: true}
	doer := manager{actor: Actor{ID: 7}, hasUpdateOwn: true}
	if checkResolve(owner, s, 7) != nil || checkResolve(doer, s, 7) != nil || checkResolve(manager{actor: Actor{ID: 9, BreakGlass: true}}, s, 7) != nil {
		t.Error("responsável do projeto, da atividade e root resolvem")
	}
	if !errors.Is(checkResolve(doer, s, 8), ErrNotAssignee) || !errors.Is(checkResolve(manager{actor: Actor{ID: 7}}, s, 7), ErrNotAssignee) {
		t.Error("os demais não resolvem")
	}
	s.status = StatusDone
	if !errors.Is(checkResolve(owner, s, 7), ErrStatus) {
		t.Error("projeto encerrado não muda")
	}
}
