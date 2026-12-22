package project

import (
	"errors"
	"testing"
)

func TestChangeOwnerRule(t *testing.T) {
	s := state{people: people{requester: 1, owner: 2, approver: 3}, status: StatusInProgress, executed: true}
	cases := []struct {
		name string
		m    manager
		want error
	}{
		{"responsável atual", manager{actor: Actor{ID: 2}, hasManage: true}, nil},
		{"aprovador indicado", manager{actor: Actor{ID: 3}, hasApprove: true}, nil},
		{"substituto do aprovador", manager{actor: Actor{ID: 4}, hasApprove: true, isSubstitute: true}, nil},
		{"root", manager{actor: Actor{ID: 9, BreakGlass: true}}, nil},
		{"outro responsável", manager{actor: Actor{ID: 5}, hasManage: true}, ErrNotApprover},
		{"outro aprovador", manager{actor: Actor{ID: 6}, hasApprove: true}, ErrNotApprover},
		{"solicitante que é substituto", manager{actor: Actor{ID: 1}, hasApprove: true, isSubstitute: true}, ErrSoD},
		{"responsável que perdeu o papel", manager{actor: Actor{ID: 2}}, ErrNotApprover},
	}
	for _, c := range cases {
		if err := checkOp(OpChangeOwner, c.m, s); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, esperado %v", c.name, err, c.want)
		}
	}
	s.status = StatusDone
	if err := checkOp(OpChangeOwner, cases[0].m, s); !errors.Is(err, ErrStatus) {
		t.Errorf("projeto encerrado: %v", err)
	}
	if ValidStatusOp("change_owner") {
		t.Error("a troca não passa pela rota de status")
	}
}
