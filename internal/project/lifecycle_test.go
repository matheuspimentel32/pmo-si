package project

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Pessoas do projeto de teste: solicitante 2, responsável 3, aprovador 1; 4 é substituto; 7 é estranho.
var lp = people{requester: 2, owner: 3, approver: 1}

func st(status string, archived, executed bool) state {
	return state{people: lp, status: status, archived: archived, executed: executed}
}

var (
	ownerM    = manager{actor: Actor{ID: 3}, hasManage: true, hasCreate: true}
	ownerNoP  = manager{actor: Actor{ID: 3}, hasCreate: true} // perdeu o papel Responsável
	otherMgr  = manager{actor: Actor{ID: 7}, hasManage: true, hasCreate: true}
	approverM = manager{actor: Actor{ID: 1}, hasApprove: true, hasCreate: true}
	subM      = manager{actor: Actor{ID: 4}, hasApprove: true, isSubstitute: true}
	requestM  = manager{actor: Actor{ID: 2}, hasCreate: true}
	rootM     = manager{actor: Actor{ID: 9, BreakGlass: true}}
)

func TestCheckOpOwnerActions(t *testing.T) {
	cases := []struct {
		op     Op
		status string
	}{
		{OpPause, StatusInProgress}, {OpBlock, StatusInProgress}, {OpResume, StatusPaused},
		{OpResume, StatusBlocked}, {OpAcceptance, StatusInProgress}, {OpChangeDue, StatusInProgress},
		{OpChangeDue, StatusPaused}, {OpChangeDue, StatusBlocked},
	}
	for _, c := range cases {
		s := st(c.status, false, true)
		if err := checkOp(c.op, ownerM, s); err != nil {
			t.Errorf("%s em %s pelo responsável: %v", c.op, c.status, err)
		}
		if err := checkOp(c.op, rootM, s); err != nil {
			t.Errorf("%s em %s pelo root: %v", c.op, c.status, err)
		}
		for name, m := range map[string]manager{"sem papel": ownerNoP, "outro responsável": otherMgr,
			"aprovador": approverM, "solicitante": requestM, "substituto": subM} {
			if err := checkOp(c.op, m, s); !errors.Is(err, ErrNotManager) {
				t.Errorf("%s em %s por %s: %v, quer ErrNotManager", c.op, c.status, name, err)
			}
		}
	}
}

func TestCheckOpStatusFirst(t *testing.T) {
	cases := []struct {
		op     Op
		status string
	}{
		{OpPause, StatusPaused}, {OpBlock, StatusBlocked}, {OpResume, StatusInProgress},
		{OpAcceptance, StatusPaused}, {OpAcceptance, StatusBlocked}, {OpAcceptance, StatusAcceptance},
		// Aguardando aceite, nada muda no projeto (F14, S5).
		{OpPause, StatusAcceptance}, {OpBlock, StatusAcceptance}, {OpCancel, StatusAcceptance}, {OpEdit, StatusAcceptance},
		{OpChangeDue, StatusAcceptance}, {OpChangeOwner, StatusAcceptance}, {OpChangeApprover, StatusAcceptance}, {OpArchive, StatusAcceptance},
		{OpCancel, StatusDone}, {OpCancel, StatusPending}, {OpChangeDue, StatusDone},
		{OpChangeDue, StatusPending}, {OpArchive, StatusInProgress}, {OpUnarchive, StatusPaused},
		{OpPause, StatusDraft},
	}
	for _, c := range cases {
		if err := checkOp(c.op, rootM, st(c.status, false, true)); !errors.Is(err, ErrStatus) {
			t.Errorf("%s em %s: %v, quer ErrStatus", c.op, c.status, err)
		}
	}
	if err := checkOp(OpArchive, rootM, st(StatusDone, true, true)); !errors.Is(err, ErrStatus) {
		t.Errorf("arquivar arquivado: %v", err)
	}
	if err := checkOp(OpUnarchive, rootM, st(StatusDone, false, true)); !errors.Is(err, ErrStatus) {
		t.Errorf("desarquivar não arquivado: %v", err)
	}
	if err := checkOp(Op("apagar"), rootM, st(StatusDone, false, true)); !errors.Is(err, ErrInvalid) {
		t.Errorf("ação desconhecida: %v", err)
	}
}

func TestCheckOpCancelByApprover(t *testing.T) {
	for _, status := range []string{StatusInProgress, StatusPaused, StatusBlocked} {
		s := st(status, false, true)
		for name, m := range map[string]manager{"aprovador": approverM, "substituto": subM, "root": rootM} {
			if err := checkOp(OpCancel, m, s); err != nil {
				t.Errorf("cancelar %s por %s: %v", status, name, err)
			}
		}
		if err := checkOp(OpCancel, ownerM, s); !errors.Is(err, ErrNotApprover) {
			t.Errorf("responsável cancelando (D2 = A): %v", err)
		}
		noPerm := approverM
		noPerm.hasApprove = false
		if err := checkOp(OpCancel, noPerm, s); !errors.Is(err, ErrNotApprover) {
			t.Errorf("aprovador sem papel: %v", err)
		}
		stranger := manager{actor: Actor{ID: 7}, hasApprove: true}
		if err := checkOp(OpCancel, stranger, s); !errors.Is(err, ErrNotApprover) {
			t.Errorf("outro aprovador: %v", err)
		}
		// Substituto que é o responsável não decide (SD2).
		subOwner := manager{actor: Actor{ID: 3}, hasApprove: true, hasManage: true, isSubstitute: true}
		if err := checkOp(OpCancel, subOwner, s); !errors.Is(err, ErrSoD) {
			t.Errorf("substituto que é responsável: %v", err)
		}
	}
}

// Retirar (F10): só quem cadastrou, e só enquanto o pedido aguarda.
func TestCheckOpWithdraw(t *testing.T) {
	s := st(StatusPending, false, false)
	for name, m := range map[string]manager{"solicitante": requestM, "root": rootM} {
		if err := checkOp(OpWithdraw, m, s); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	noCreate := requestM
	noCreate.hasCreate = false
	for name, m := range map[string]manager{"sem papel": noCreate, "responsável": ownerM, "aprovador": approverM, "substituto": subM} {
		if err := checkOp(OpWithdraw, m, s); !errors.Is(err, ErrNotRequester) {
			t.Errorf("%s: %v, quer ErrNotRequester", name, err)
		}
	}
	for _, status := range []string{StatusDraft, StatusInProgress, StatusRejected, StatusDone} {
		if err := checkOp(OpWithdraw, requestM, st(status, false, false)); !errors.Is(err, ErrStatus) {
			t.Errorf("em %s: %v, quer ErrStatus", status, err)
		}
	}
}

func TestCheckOpArchive(t *testing.T) {
	for _, op := range []Op{OpArchive, OpUnarchive} {
		archived := op == OpUnarchive
		done := st(StatusDone, archived, true)
		if err := checkOp(op, ownerM, done); err != nil {
			t.Errorf("%s concluído pelo responsável: %v", op, err)
		}
		if err := checkOp(op, requestM, done); !errors.Is(err, ErrNotManager) {
			t.Errorf("%s concluído pelo solicitante: %v", op, err)
		}
		if err := checkOp(op, otherMgr, done); !errors.Is(err, ErrNotManager) {
			t.Errorf("%s por outro responsável (D3 = A): %v", op, err)
		}
		for _, status := range []string{StatusRejected, StatusCancelled} {
			never := st(status, archived, false)
			if err := checkOp(op, requestM, never); err != nil {
				t.Errorf("%s %s sem execução pelo solicitante: %v", op, status, err)
			}
			noCreate := requestM
			noCreate.hasCreate = false
			if err := checkOp(op, noCreate, never); !errors.Is(err, ErrNotManager) {
				t.Errorf("%s pelo solicitante sem papel: %v", op, err)
			}
		}
		ranThenCancelled := st(StatusCancelled, archived, true)
		if err := checkOp(op, requestM, ranThenCancelled); !errors.Is(err, ErrNotManager) {
			t.Errorf("%s cancelado depois de rodar, pelo solicitante: %v", op, err)
		}
	}
}

func TestStatusOpsAndReason(t *testing.T) {
	for _, op := range StatusOps {
		if !ValidStatusOp(string(op)) {
			t.Errorf("%s deveria ser aceita", op)
		}
	}
	for _, s := range []string{"change_due", "approve", "", "PAUSE", "complete", "acceptance", "edit", "change_owner"} {
		if ValidStatusOp(s) {
			t.Errorf("%q não deveria ser aceita em Act", s)
		}
	}
	for _, op := range []Op{OpPause, OpBlock, OpCancel} {
		if ReasonOK(op, "") {
			t.Errorf("%s sem motivo deveria ser recusado", op)
		}
	}
	for _, op := range []Op{OpWithdraw, OpResume, OpArchive, OpUnarchive} { // S3
		if !ReasonOK(op, "") {
			t.Errorf("%s sem motivo deveria passar", op)
		}
	}
	if ReasonOK(OpResume, "ok") || ReasonOK(OpPause, strings.Repeat("a", 1001)) || ReasonOK(OpPause, "a\x00bc") {
		t.Error("motivo opcional, se vier, segue a regra de tamanho e caracteres")
	}
	if !ReasonOK(OpPause, "Aguardando fornecedor") {
		t.Error("motivo válido recusado")
	}
}

func TestSlip(t *testing.T) {
	base := time.Date(2027, 3, 31, 0, 0, 0, 0, time.UTC)
	p := Project{Due: base.AddDate(0, 0, 12), Baseline: &base}
	if p.Slip() != 12 {
		t.Errorf("escorregamento: %d", p.Slip())
	}
	p.Due = base.AddDate(0, 0, -5)
	if p.Slip() != -5 { // S9
		t.Errorf("antecipação: %d", p.Slip())
	}
	if (Project{Due: base}).Slip() != 0 {
		t.Error("sem linha de base, 0")
	}
}

func TestValidDueChangeAndListStatus(t *testing.T) {
	// now é dia 19/12/2026 em São Paulo.
	for s, want := range map[string]bool{"2026-12-19": true, "2026-12-18": false, "2031-12-19": true,
		"2031-12-20": false, "19/12/2026": false, "": false} {
		if ValidDueChange(s, now) != want {
			t.Errorf("ValidDueChange(%q) = %v", s, !want)
		}
	}
	if !ValidListStatus("") || !ValidListStatus(StatusPaused) || ValidListStatus(StatusDraft) || ValidListStatus("x' OR 1=1") {
		t.Error("filtro de status")
	}
}

func TestDenyReasonNotManager(t *testing.T) {
	if denyReason(ErrNotManager) != "not_manager" || !IsDenied(ErrNotManager) {
		t.Error("ErrNotManager deveria ser recusa")
	}
	if IsDenied(ErrNoChange) {
		t.Error("ErrNoChange não é recusa")
	}
}

func TestBreakGlassMarkedCoversOps(t *testing.T) {
	for _, op := range StatusOps {
		if !breakGlassMarked[opEvent(op)] {
			t.Errorf("%s sem marca de root", op)
		}
	}
	if !securityOnSuccess[EvDueRequest] || breakGlassMarked[EvApprove] {
		t.Error("marca de root")
	}
	d := map[string]string{"project_id": "5"}
	if got := withAction(d, "project.pause"); got["action"] != "project.pause" || got["project_id"] != "5" || len(d) != 1 {
		t.Errorf("withAction: %v / %v", got, d)
	}
}
