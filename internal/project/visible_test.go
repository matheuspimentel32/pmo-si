package project

import "testing"

func TestVisibleTo(t *testing.T) {
	p := Project{RequesterID: 1, OwnerID: 2, ApproverID: 3}
	for _, status := range append([]string{StatusDraft}, ListStatuses...) {
		p.Status = status
		for id, involved := range map[int64]bool{1: true, 2: true, 3: true, 4: false, 0: false} {
			if got := p.VisibleTo(Actor{ID: id}); got != (involved || status != StatusDraft) {
				t.Errorf("%s, pessoa %d: %t", status, id, got)
			}
		}
		if !p.VisibleTo(Actor{ID: 9, BreakGlass: true}) {
			t.Errorf("%s: o root vê tudo", status)
		}
	}
}
