package itest

import (
	"testing"

	"pmo-si/internal/project"
)

func TestSeedProjectsAreConsistent(t *testing.T) {
	subjects := map[string]bool{}
	for _, u := range fixtureUsers {
		subjects[u.Subject] = true
	}
	statuses := map[string]bool{}
	titles := map[string]bool{}
	for _, p := range fixtureProjects {
		for _, s := range []string{p.Requester, p.Owner, p.Approver} {
			if !subjects[s] {
				t.Errorf("%q: pessoa %s não existe no seed", p.Title, s)
			}
		}
		if p.Approver == p.Requester || p.Approver == p.Owner {
			t.Errorf("%q: quebra a separação de funções", p.Title)
		}
		if p.Approver != "ana.prado" && p.Approver != "bruno.teles" {
			t.Errorf("%q: aprovador sem o papel Aprovador", p.Title)
		}
		if titles[p.Title] {
			t.Errorf("título repetido: %q", p.Title)
		}
		titles[p.Title] = true
		statuses[p.Status] = true
	}
	if len(fixtureProjects) < 8 || len(statuses) < 6 {
		t.Fatalf("seed deveria ter cerca de 8 projetos em estados variados: %d projetos, %d estados", len(fixtureProjects), len(statuses))
	}
	if !statuses[project.StatusPending] || !statuses[project.StatusDraft] {
		t.Fatal("seed deveria ter rascunho e pedido aguardando aprovação")
	}
	if !subjects[Substitute.Approver] || !subjects[Substitute.Substitute] || Substitute.Approver == Substitute.Substitute {
		t.Fatal("substituto do seed inválido")
	}
}

func TestSeedPlansAreConsistent(t *testing.T) {
	canAct := map[string]bool{}
	for _, u := range fixtureUsers {
		for _, g := range fixtureGroups {
			for _, r := range g.Roles {
				if len(u.Groups) == 1 && u.Groups[0] == g.Name && (r == "member" || r == "project_owner") {
					canAct[u.Subject] = true
				}
			}
		}
	}
	active := map[string]bool{}
	for _, p := range fixtureProjects {
		active[p.Title] = p.Status == project.StatusInProgress || p.Status == project.StatusPaused || p.Status == project.StatusBlocked
	}
	statuses := map[string]bool{}
	for title, stages := range fixturePlans {
		if !active[title] {
			t.Errorf("%q não é projeto ativo do seed", title)
		}
		for _, st := range stages {
			for _, a := range st.Activities {
				if !canAct[a.Assignee] || a.Weight < 1 {
					t.Errorf("%q: responsável ou peso inválido", a.Title)
				}
				statuses[a.Status] = true
			}
		}
	}
	if len(statuses) != len(project.ActivityStatuses) {
		t.Errorf("seed deveria mostrar os quatro status: %v", statuses)
	}
}
