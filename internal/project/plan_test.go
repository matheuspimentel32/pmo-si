package project

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCheckPlanOnlyOwnerAfterApproval(t *testing.T) {
	for _, status := range []string{StatusInProgress, StatusPaused, StatusBlocked} {
		s := st(status, false, true)
		for name, m := range map[string]manager{"responsável": ownerM, "root": rootM} {
			if err := checkPlan(m, s); err != nil {
				t.Errorf("%s em %s: %v", name, status, err)
			}
		}
		for name, m := range map[string]manager{"sem papel": ownerNoP, "outro responsável": otherMgr,
			"aprovador": approverM, "solicitante": requestM} {
			if err := checkPlan(m, s); !errors.Is(err, ErrNotManager) {
				t.Errorf("%s em %s: %v", name, status, err)
			}
		}
	}
	for _, status := range []string{StatusDraft, StatusPending, StatusDone, StatusRejected, StatusCancelled} {
		if err := checkPlan(rootM, st(status, false, true)); !errors.Is(err, ErrStatus) {
			t.Errorf("D1 = A, %s: %v", status, err)
		}
	}
}

func TestCheckActivityStatus(t *testing.T) {
	const assignee = 7
	member := manager{actor: Actor{ID: assignee}, hasUpdateOwn: true}
	noRole := manager{actor: Actor{ID: assignee}}
	otherMember := manager{actor: Actor{ID: 8}, hasUpdateOwn: true}
	s := st(StatusInProgress, false, true)
	for name, m := range map[string]manager{"dono da atividade": member, "responsável pelo projeto": ownerM, "root": rootM} {
		if err := checkActivityStatus(m, s, assignee); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, m := range map[string]manager{"perdeu o papel": noRole, "outro membro": otherMember, "aprovador": approverM} {
		if err := checkActivityStatus(m, s, assignee); !errors.Is(err, ErrNotAssignee) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, status := range []string{StatusPaused, StatusBlocked, StatusDone, StatusCancelled} { // S4
		if err := checkActivityStatus(ownerM, st(status, false, true), assignee); !errors.Is(err, ErrStatus) {
			t.Errorf("projeto %s: %v", status, err)
		}
	}
}

func TestValidateActivity(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	ok := ActivityInput{StageID: 1, Title: " Revisar ", AssigneeID: 3, Due: "2027-01-10"}.Clean()
	if errs := ValidateActivity(ok, "", now); len(errs) > 0 || ok.Weight != "1" || ok.Title != "Revisar" {
		t.Fatalf("válida: %v %+v", errs, ok)
	}
	cases := map[string]func(*ActivityInput){
		"stage_id":    func(in *ActivityInput) { in.StageID = 0 },
		"title":       func(in *ActivityInput) { in.Title = strings.Repeat("a", 201) },
		"assignee_id": func(in *ActivityInput) { in.AssigneeID = 0 },
		"due":         func(in *ActivityInput) { in.Due = "2026-12-20" },
		"weight":      func(in *ActivityInput) { in.Weight = "101" },
	}
	for field, change := range cases {
		in := ok
		change(&in)
		if errs := ValidateActivity(in, "", now); len(errs) != 1 || errs[field] == "" {
			t.Errorf("%s: %v", field, errs)
		}
	}
	for _, w := range []string{"0", "-1", "1.5", "x"} {
		if _, valid := parseWeight(w); valid {
			t.Errorf("peso %q aceito", w)
		}
	}
	late := ok
	late.Due = "2026-12-01"
	if errs := ValidateActivity(late, "2026-12-01", now); len(errs) > 0 {
		t.Errorf("prazo vencido que não mudou continua aceito: %v", errs)
	}
}

func TestActivityReasonAndStageName(t *testing.T) {
	if ActivityReasonOK(ActivityBlocked, "") || !ActivityReasonOK(ActivityDone, "") || ActivityReasonOK(ActivityDone, "x") {
		t.Error("motivo: obrigatório só para bloquear; curto demais é recusado")
	}
	if ValidStageName("") || ValidStageName(strings.Repeat("a", 101)) || ValidStageName("a\nb") || !ValidStageName("Etapa 1") {
		t.Error("nome da etapa")
	}
}

func TestPlanCountAndLate(t *testing.T) {
	today := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	p := Plan{{ID: 1, Activities: []Activity{{ID: 10, Status: ActivityDone}, {ID: 11, Status: ActivityTodo}}}, {ID: 2}}
	if total, done := p.Count(); total != 2 || done != 1 {
		t.Errorf("contagem %d/%d", done, total)
	}
	if _, ok := p.Activity(11); !ok {
		t.Error("deveria achar a atividade 11")
	}
	if _, ok := p.Stage(9); ok {
		t.Error("etapa 9 não existe")
	}
	yesterday := today.AddDate(0, 0, -1)
	if !(Activity{Status: ActivityTodo, Due: yesterday}).Late(today) || (Activity{Status: ActivityDone, Due: yesterday}).Late(today) ||
		(Activity{Status: ActivityTodo, Due: today}).Late(today) {
		t.Error("atrasada = venceu antes de hoje e não foi concluída")
	}
}

func TestActivityDiff(t *testing.T) {
	cur := Activity{StageID: 1, Title: "A", AssigneeID: 3, Due: time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC), Weight: 1}
	same := ActivityInput{StageID: 1, Title: "A", AssigneeID: 3, Due: "2027-01-10", Weight: "1"}
	if d := activityDiff(cur, same, "E1", "E1"); len(d) != 0 {
		t.Errorf("nada mudou: %v", d)
	}
	in := ActivityInput{StageID: 2, Title: "A", AssigneeID: 4, Due: "2027-01-10", Weight: "3"}
	d := activityDiff(cur, in, "E1", "E2")
	if len(d) != 6 || d["to_assignee_id"] != "4" || d["from_weight"] != "1" || d["to_stage"] != "E2" {
		t.Errorf("diferença: %v", d)
	}
}

func TestPlanErrorsAndMarks(t *testing.T) {
	if denyReason(ErrNotAssignee) != "not_assignee" || denyReason(ErrAssigneeRole) != "assignee_role" {
		t.Error("códigos de recusa")
	}
	for _, err := range []error{ErrItemChanged, ErrStageNotEmpty, ErrLimit, ErrOpenActivities} {
		if IsDenied(err) {
			t.Errorf("%v não é recusa de permissão", err)
		}
	}
	for _, ev := range planEvents {
		if !breakGlassMarked[ev] {
			t.Errorf("%s sem marca de root", ev)
		}
	}
}
