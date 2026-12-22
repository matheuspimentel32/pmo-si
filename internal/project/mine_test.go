package project

import (
	"testing"
	"time"
)

func TestGroupByDue(t *testing.T) {
	day := func(s string) time.Time {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	// 2026-12-30 é quarta-feira; o domingo da semana é 2027-01-03 (virada de ano).
	cases := []struct{ name, today, due, want string }{
		{"ontem", "2026-12-30", "2026-12-29", "late"},
		{"hoje", "2026-12-30", "2026-12-30", "week"},
		{"domingo no ano seguinte", "2026-12-30", "2027-01-03", "week"},
		{"segunda seguinte", "2026-12-30", "2027-01-04", "later"},
		{"no domingo, hoje", "2027-01-03", "2027-01-03", "week"},
		{"no domingo, amanhã", "2027-01-03", "2027-01-04", "later"},
		{"na segunda, domingo seguinte", "2027-01-04", "2027-01-10", "week"},
	}
	for _, c := range cases {
		a := GroupByDue([]MyActivity{{Activity: Activity{Due: day(c.due), Status: ActivityBlocked}}}, day(c.today))
		got := map[string]int{"late": len(a.Late), "week": len(a.Week), "later": len(a.Later)}
		if got[c.want] != 1 || len(a.Late)+len(a.Week)+len(a.Later) != 1 {
			t.Errorf("%s: %v, esperado %s", c.name, got, c.want)
		}
	}
}

func TestAgendaPendingOrder(t *testing.T) {
	item := func(id int64) MyActivity { return MyActivity{Activity: Activity{ID: id}} }
	a := Agenda{Late: []MyActivity{item(1)}, Week: []MyActivity{item(2)}, Later: []MyActivity{item(3)}}
	p := a.Pending()
	if len(p) != 2 || p[0].ID != 1 || p[1].ID != 2 {
		t.Errorf("pendências: %+v", p)
	}
}
