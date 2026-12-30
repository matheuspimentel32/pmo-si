package project

import (
	"errors"
	"testing"
)

// Regra única de quem decide um pedido (F14): aprovador, substituto ou pessoa indicada; nunca quem pediu,
// quem cadastrou nem o responsável, e isso vale também para o root.
func TestCheckRequest(t *testing.T) {
	p := people{requester: 2, owner: 3, approver: 1}
	who := func(id int64, sub bool) decider {
		return decider{actor: Actor{ID: id}, hasApprove: true, isSubstitute: sub}
	}
	root := func(id int64) decider { return decider{actor: Actor{ID: id, BreakGlass: true}} }
	cases := []struct {
		name  string
		d     decider
		by    int64
		named bool
		want  error
	}{
		{"aprovador", who(1, false), 3, false, nil},
		{"substituto", who(6, true), 3, false, nil},
		{"pessoa indicada", who(7, false), 3, true, nil},
		{"root, pedido de outra pessoa", root(99), 3, false, nil},
		{"root, o próprio pedido", root(99), 99, false, ErrSoD},
		{"root indicada no próprio pedido", root(99), 99, true, ErrSoD},
		{"outro aprovador, sem indicação", who(7, false), 3, false, ErrNotApprover},
		{"indicado sem o papel", decider{actor: Actor{ID: 7}}, 3, true, ErrNotApprover},
		{"responsável", who(3, true), 9, true, ErrSoD},
		{"quem cadastrou", who(2, true), 3, true, ErrSoD},
		{"quem pediu e hoje é o aprovador", who(1, false), 1, false, ErrSoD},
	}
	for _, c := range cases {
		if err := checkRequest(c.d, p, c.by, c.named); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, esperado %v", c.name, err, c.want)
		}
	}
}

func TestRequestErrorsAreDenied(t *testing.T) {
	for _, err := range []error{ErrRequestPending, ErrDuePast, ErrNamedPerson, ErrNotAuthorOfAsk} {
		if !IsDenied(err) {
			t.Errorf("%v deveria ir para a trilha como recusa", err)
		}
	}
	if !ValidRequestKind(KindDue) || ValidRequestKind("") || ValidRequestKind("x") {
		t.Error("tipos de pedido")
	}
}

func TestPendingOf(t *testing.T) {
	list := []Request{{ID: 1, Kind: KindDue, Status: RequestRefused}, {ID: 2, Kind: KindDue, Status: RequestPending}}
	if r := PendingOf(list, KindDue); r == nil || r.ID != 2 {
		t.Errorf("pendente: %+v", r)
	}
	if PendingOf(list[:1], KindDue) != nil {
		t.Error("pedido decidido não é pendente")
	}
}
