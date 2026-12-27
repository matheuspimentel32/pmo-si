// Package project cuida do cadastro de projetos e da aprovação (funcionalidade 1.2)
// e da condução depois da aprovação (funcionalidade 1.3).
//
// Toda mudança grava, na mesma transação, a linha do histórico do projeto e, quando é
// decisão de aprovação ou troca de substituto, o evento de segurança. A entrada vem da
// tela e é tratada como não confiável.
package project

import (
	"strings"
	"time"
	_ "time/tzdata" // fuso America/Sao_Paulo mesmo sem a base de fusos do sistema
	"unicode"
	"unicode/utf8"
)

// Limites iguais aos CHECK da migração 0003.
const (
	maxTitle     = 200
	maxObjective = 4000
	minReason    = 3 // S8
	maxReason    = 1000
	maxYears     = 5 // S2
)

// Zone é o fuso usado para "hoje" no prazo final (S2).
var Zone = mustZone("America/Sao_Paulo")

func mustZone(name string) *time.Location {
	z, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return z
}

// Input é o formulário de projeto: os 5 campos obrigatórios (spec §1), as perguntas de risco (7.4) e os detalhes (6.2).
type Input struct {
	Title      string
	Objective  string
	OwnerID    int64
	ApproverID int64
	Due        string // AAAA-MM-DD, vindo do <input type="date">
	Risk       Risk
	Details    Details
	Restricted bool // só os participantes e quem for adicionado abrem (8.3)
}

// FieldErrors liga o campo à chave de mensagem do dicionário.
type FieldErrors map[string]string

// Clean tira espaços das pontas dos textos.
func (in Input) Clean() Input {
	in.Title = strings.TrimSpace(in.Title)
	in.Objective = strings.TrimSpace(in.Objective)
	in.Due = strings.TrimSpace(in.Due)
	in.Details = in.Details.clean()
	return in
}

// Today devolve a data de hoje no fuso do sistema (meia-noite, UTC, só a data importa).
func Today(now time.Time) time.Time {
	y, m, d := now.In(Zone).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// ParseDue lê o prazo no formato AAAA-MM-DD.
func ParseDue(s string) (time.Time, bool) {
	t, err := time.Parse(time.DateOnly, s)
	return t, err == nil
}

// Validate confere formato e tamanho. As regras de pessoas (SD1 e SD3) ficam em rules.go e no store.
func Validate(in Input, now time.Time) FieldErrors {
	errs := FieldErrors{}
	if !validText(in.Title, 1, maxTitle, false) {
		errs["title"] = "project.err.title"
	}
	if !validText(in.Objective, 1, maxObjective, true) {
		errs["objective"] = "project.err.objective"
	}
	if in.OwnerID <= 0 {
		errs["owner_id"] = "project.err.owner"
	}
	if in.ApproverID <= 0 {
		errs["approver_id"] = "project.err.approver"
	}
	if !validDue(in.Due, now) {
		errs["due"] = "project.err.due"
	}
	in.Risk.validate(errs)
	in.Details.validate(errs)
	return errs
}

// validDue aceita de hoje até 5 anos à frente (S2).
func validDue(s string, now time.Time) bool {
	due, ok := ParseDue(s)
	if !ok {
		return false
	}
	today := Today(now)
	return !due.Before(today) && !due.After(today.AddDate(maxYears, 0, 0))
}

// ValidDueChange confere o novo prazo (S6): mesma faixa do cadastro, de hoje até 5 anos à frente.
func ValidDueChange(s string, now time.Time) bool { return validDue(s, now) }

// CleanReason tira espaços das pontas do motivo.
func CleanReason(s string) string { return strings.TrimSpace(s) }

// ValidReason confere o motivo (S8): 3 a 1000 caracteres, quebras de linha permitidas.
func ValidReason(s string) bool { return validText(s, minReason, maxReason, true) }

// validText aceita UTF-8 de min a max caracteres, sem caracteres de controle
// (multiline permite quebra de linha e tabulação).
func validText(s string, min, max int, multiline bool) bool {
	n := utf8.RuneCountInString(s)
	if !utf8.ValidString(s) || n < min || n > max {
		return false
	}
	for _, r := range s {
		if multiline && (r == '\n' || r == '\r' || r == '\t') {
			continue
		}
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
