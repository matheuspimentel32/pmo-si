package project

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestCopyTitle(t *testing.T) {
	if got := CopyTitle("Cópia de", "Revisão"); got != "Cópia de Revisão" {
		t.Errorf("título: %q", got)
	}
	long := CopyTitle("Cópia de", strings.Repeat("ã", maxTitle))
	if utf8.RuneCountInString(long) != maxTitle || !utf8.ValidString(long) {
		t.Errorf("título longo: %d caracteres", utf8.RuneCountInString(long))
	}
}

func TestCopyDates(t *testing.T) {
	day := func(s string) time.Time { d, _ := ParseDue(s); return d }
	c := planCopy{today: day("2026-12-28"), shift: 31 * 24 * time.Hour}
	for from, want := range map[string]string{
		"2027-01-10": "2027-02-10", // anda junto com o prazo final
		"2026-11-01": "2026-12-28", // nunca antes de hoje
		"2031-12-20": "2031-12-28", // nem depois do limite de 5 anos
	} {
		if got := c.date(day(from)).Format(time.DateOnly); got != want {
			t.Errorf("%s: %s, esperado %s", from, got, want)
		}
	}
}

func TestCopyInputValidate(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	if errs := (CopyInput{Title: " Cópia ", OwnerID: 1, ApproverID: 2, Due: "2027-01-31"}).Validate(now); len(errs) != 0 {
		t.Errorf("válido: %v", errs)
	}
	errs := CopyInput{Title: " ", Due: "2026-01-01"}.Validate(now)
	if len(errs) != 4 || errs["title"] == "" || errs["owner_id"] == "" || errs["approver_id"] == "" || errs["due"] == "" {
		t.Errorf("inválido: %v", errs)
	}
}
