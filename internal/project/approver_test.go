package project

import (
	"errors"
	"testing"
)

// D1 = A da F10: aprovador, substituto, administrador e root; quem cadastrou e o responsável, nunca.
func TestChangeApproverRule(t *testing.T) {
	admin := func(id int64) manager { return manager{actor: Actor{ID: id}, hasAdmin: true} }
	cases := []struct {
		name string
		m    manager
		want error
	}{
		{"aprovador", approverM, nil},
		{"substituto", subM, nil},
		{"administrador", admin(8), nil},
		{"root", rootM, nil},
		{"administrador que cadastrou", admin(2), ErrNotApprover},
		{"administrador responsável", admin(3), ErrNotApprover},
		{"administrador e aprovador que cadastrou", manager{actor: Actor{ID: 2}, hasAdmin: true, hasApprove: true}, ErrSoD},
		{"solicitante", requestM, ErrNotApprover},
		{"responsável", ownerM, ErrNotApprover},
		{"outro aprovador", manager{actor: Actor{ID: 7}, hasApprove: true}, ErrNotApprover},
		{"aprovador sem o papel", manager{actor: Actor{ID: 1}}, ErrNotApprover},
	}
	for _, status := range []string{StatusPending, StatusInProgress, StatusPaused, StatusBlocked} {
		for _, c := range cases {
			if err := checkOp(OpChangeApprover, c.m, st(status, false, false)); !errors.Is(err, c.want) {
				t.Errorf("%s em %s: %v, esperado %v", c.name, status, err, c.want)
			}
		}
	}
	for _, status := range []string{StatusDraft, StatusDone, StatusRejected, StatusCancelled} {
		if err := checkOp(OpChangeApprover, rootM, st(status, false, false)); !errors.Is(err, ErrStatus) {
			t.Errorf("em %s: %v, esperado ErrStatus", status, err)
		}
	}
	if ValidStatusOp("change_approver") {
		t.Error("a troca não passa pela rota de status")
	}
}
