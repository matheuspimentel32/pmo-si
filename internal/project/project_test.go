package project

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// 20/12/2026 às 01:00 UTC ainda é dia 19 em São Paulo (UTC-3).
var now = time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)

func validInput() Input {
	return Input{Title: "Revisão de acessos", Objective: "Revisar acessos\nprivilegiados.", OwnerID: 3, ApproverID: 1, Due: "2027-03-31"}
}

func TestValidateAcceptsValidInput(t *testing.T) {
	if errs := Validate(validInput(), now); len(errs) != 0 {
		t.Fatalf("entrada válida recusada: %v", errs)
	}
}

func TestValidateFields(t *testing.T) {
	cases := map[string]func(*Input){
		"title":       func(in *Input) { in.Title = "" },
		"objective":   func(in *Input) { in.Objective = strings.Repeat("a", 4001) },
		"owner_id":    func(in *Input) { in.OwnerID = 0 },
		"approver_id": func(in *Input) { in.ApproverID = -1 },
		"due":         func(in *Input) { in.Due = "31/03/2027" },
	}
	for field, mut := range cases {
		in := validInput()
		mut(&in)
		if _, ok := Validate(in, now)[field]; !ok {
			t.Errorf("campo %s deveria ser recusado", field)
		}
	}
	in := validInput()
	in.Title = "a\x00b"
	if _, ok := Validate(in, now)["title"]; !ok {
		t.Error("caractere de controle no título deveria ser recusado")
	}
	in = validInput()
	in.Title = "linha\nquebrada"
	if _, ok := Validate(in, now)["title"]; !ok {
		t.Error("título não aceita quebra de linha")
	}
}

func TestDueWindowUsesSaoPauloDate(t *testing.T) {
	in := validInput()
	in.Due = "2026-12-19" // hoje em São Paulo (em UTC já é dia 20)
	if _, bad := Validate(in, now)["due"]; bad {
		t.Error("hoje (fuso de São Paulo) deveria ser aceito")
	}
	in.Due = "2026-12-18"
	if _, bad := Validate(in, now)["due"]; !bad {
		t.Error("ontem deveria ser recusado")
	}
	in.Due = "2031-12-19"
	if _, bad := Validate(in, now)["due"]; bad {
		t.Error("exatamente 5 anos deveria ser aceito")
	}
	in.Due = "2031-12-20"
	if _, bad := Validate(in, now)["due"]; !bad {
		t.Error("mais de 5 anos deveria ser recusado")
	}
}

func TestReason(t *testing.T) {
	for _, r := range []string{"", "ok", strings.Repeat("x", 1001), "a\x07bc"} {
		if ValidReason(CleanReason(r)) {
			t.Errorf("motivo %q deveria ser recusado", r)
		}
	}
	for _, r := range []string{"Aprovado.", "Linha 1\nLinha 2", strings.Repeat("é", 1000)} {
		if !ValidReason(r) {
			t.Errorf("motivo %q deveria ser aceito", r)
		}
	}
}

func TestCheckPeopleSD1(t *testing.T) {
	if err := checkPeople(people{requester: 3, owner: 4, approver: 3}); !errors.Is(err, ErrSoD) {
		t.Error("solicitante = aprovador deveria ser recusado")
	}
	if err := checkPeople(people{requester: 3, owner: 4, approver: 4}); !errors.Is(err, ErrSoD) {
		t.Error("responsável = aprovador deveria ser recusado")
	}
	if err := checkPeople(people{requester: 3, owner: 3, approver: 1}); err != nil {
		t.Errorf("solicitante = responsável é permitido (S4): %v", err)
	}
}

func TestDraftAccess(t *testing.T) {
	if err := draftAccess(Actor{ID: 3}, 3, StatusDraft); err != nil {
		t.Errorf("solicitante no rascunho: %v", err)
	}
	if err := draftAccess(Actor{ID: 4}, 3, StatusDraft); !errors.Is(err, ErrNotRequester) {
		t.Error("outra pessoa não mexe no rascunho")
	}
	if err := draftAccess(Actor{ID: 3}, 3, StatusPending); !errors.Is(err, ErrStatus) {
		t.Error("enviado não se edita: antes precisa ser devolvido ou retirado (S5, F10)")
	}
	if err := draftAccess(Actor{ID: 9, BreakGlass: true}, 3, StatusDraft); err != nil {
		t.Errorf("root mexe em tudo (D1.1): %v", err)
	}
}

func TestCheckDecisionSD2(t *testing.T) {
	p := people{requester: 3, owner: 4, approver: 1}
	cases := []struct {
		name string
		d    decider
		st   string
		want error
	}{
		{"aprovador indicado", decider{actor: Actor{ID: 1}, hasApprove: true}, StatusPending, nil},
		{"substituto", decider{actor: Actor{ID: 2}, hasApprove: true, isSubstitute: true}, StatusPending, nil},
		{"outro aprovador", decider{actor: Actor{ID: 2}, hasApprove: true}, StatusPending, ErrNotApprover},
		{"aprovador sem o papel agora", decider{actor: Actor{ID: 1}}, StatusPending, ErrNotApprover},
		{"substituto sem o papel", decider{actor: Actor{ID: 2}, isSubstitute: true}, StatusPending, ErrNotApprover},
		{"substituto que é solicitante", decider{actor: Actor{ID: 3}, hasApprove: true, isSubstitute: true}, StatusPending, ErrSoD},
		{"substituto que é responsável", decider{actor: Actor{ID: 4}, hasApprove: true, isSubstitute: true}, StatusPending, ErrSoD},
		{"já decidido", decider{actor: Actor{ID: 1}, hasApprove: true}, StatusInProgress, ErrStatus},
		{"rascunho", decider{actor: Actor{ID: 1}, hasApprove: true}, StatusDraft, ErrStatus},
		{"root", decider{actor: Actor{ID: 9, BreakGlass: true}}, StatusPending, nil},
		{"root no pedido que cadastrou", decider{actor: Actor{ID: 3, BreakGlass: true}}, StatusPending, ErrSoD},
		{"root no projeto que conduz", decider{actor: Actor{ID: 4, BreakGlass: true}}, StatusPending, ErrSoD},
		{"root e status errado", decider{actor: Actor{ID: 9, BreakGlass: true}}, StatusRejected, ErrStatus},
	}
	for _, c := range cases {
		if err := checkDecision(c.d, p, c.st); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, esperado %v", c.name, err, c.want)
		}
	}
}

func TestReturned(t *testing.T) {
	h := func(actions ...string) []HistoryEntry {
		var out []HistoryEntry
		for _, a := range actions {
			out = append(out, HistoryEntry{Action: a, Reason: "motivo de " + a})
		}
		return out
	}
	if Returned(nil) != nil || Returned(h(ActCreate, ActSubmit)) != nil || Returned(h(ActSubmit, ActReturn, ActUpdate, ActSubmit)) != nil {
		t.Error("sem devolução em aberto")
	}
	if got := Returned(h(ActSubmit, ActReturn, ActUpdate)); got == nil || got.Reason != "motivo de return" {
		t.Errorf("devolução em aberto: %+v", got)
	}
}

func TestDecisionTargets(t *testing.T) {
	want := map[Decision]string{Approve: StatusInProgress, Reject: StatusRejected, Cancel: StatusCancelled, Return: StatusDraft}
	for d, st := range want {
		if got, ok := d.target(); !ok || got != st {
			t.Errorf("%s → %s, esperado %s", d, got, st)
		}
	}
	if ValidDecision("archive") || ValidDecision("") {
		t.Error("decisão desconhecida aceita")
	}
}

func TestDenyReasons(t *testing.T) {
	for _, err := range []error{ErrSoD, ErrApproverRole, ErrOwnerRole, ErrNotApprover, ErrNotRequester, ErrStatus, ErrSubstitute, ErrSelfAssign} {
		if !IsDenied(err) {
			t.Errorf("%v deveria ser recusa", err)
		}
	}
	for _, err := range []error{ErrInvalid, ErrNotFound, ErrNoChange, errors.New("x")} {
		if IsDenied(err) {
			t.Errorf("%v não é recusa", err)
		}
	}
}

func TestSelfAssignReason(t *testing.T) {
	if got := denyReason(ErrSelfAssign); got != "self_assign" {
		t.Errorf("motivo = %q", got)
	}
}

func TestMapPgErr(t *testing.T) {
	cases := []struct {
		pe   *pgconn.PgError
		want error
	}{
		{&pgconn.PgError{Code: "23514", ConstraintName: "projects_sod"}, ErrSoD},
		{&pgconn.PgError{Code: "23514"}, ErrStatus},
		{&pgconn.PgError{Code: "23514", ConstraintName: "projects_title_check"}, ErrInvalid},
		{&pgconn.PgError{Code: "23503"}, ErrInvalid},
	}
	for _, c := range cases {
		if got := mapPgErr(c.pe); !errors.Is(got, c.want) {
			t.Errorf("%s/%s → %v", c.pe.Code, c.pe.ConstraintName, got)
		}
	}
}

func TestHasPermOnlyFixedFragments(t *testing.T) {
	sql := hasPerm("p.id", "$1")
	// Os apelidos internos têm prefixo próprio: "u" colidiria com a consulta de fora.
	if strings.Contains(sql, "users u") || !strings.Contains(sql, "u.id = p.id") || !strings.Contains(sql, "rp.permission_code = $1") ||
		!strings.Contains(sql, "NOT perm_u.is_break_glass") {
		t.Fatalf("condição inesperada: %s", sql)
	}
}
