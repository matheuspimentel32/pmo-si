package project

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// Importação de um projeto por CSV (6.5, plano F6). O arquivo é conferido por inteiro antes de gravar,
// grava tudo ou nada e entra sempre como rascunho de quem importou.

// MaxImport é o tamanho máximo do arquivo.
const MaxImport = 1 << 20

// EvImport é a importação de projeto: vira evento de segurança também quando dá certo.
const EvImport = "project.import"

// ActImport é a ação do histórico.
const ActImport = "import"

func init() { securityOnSuccess[EvImport] = true }

const maxImportErrors = 50

// Colunas do arquivo, com o nome em cada idioma. A ordem é a do modelo.
var importColumns = []struct{ Key, PT, EN string }{
	{"type", "tipo", "type"}, {"name", "nome", "name"}, {"text", "descricao", "description"}, {"stage", "etapa", "stage"},
	{"owner", "responsavel", "owner"}, {"approver", "aprovador", "approver"}, {"due", "prazo", "due"},
	{"weight", "peso", "weight"}, {"reference", "referencia", "reference"},
}

// Tipos de linha.
var importTypes = map[string]string{"projeto": "project", "project": "project", "detalhe": "detail", "detail": "detail",
	"risco": "risk", "risk": "risk", "etapa": "stage", "stage": "stage", "atividade": "activity", "activity": "activity"}

// SectionNames é o nome de cada seção no arquivo: português e inglês.
var SectionNames = map[string][2]string{
	"scope": {"escopo", "scope"}, "architecture": {"arquitetura", "architecture"}, "suppliers": {"fornecedores", "suppliers"},
	"data": {"dados", "data"}, "authentication": {"autenticacao", "authentication"}, "audit": {"auditoria", "audit"},
	"backup": {"backup", "backup"}, "continuity": {"continuidade", "continuity"}, "risks": {"riscos", "risks"},
}

// RiskNames é o nome de cada pergunta de risco no arquivo: português e inglês.
var RiskNames = map[string][2]string{"data": {"dados", "data"}, "vendor": {"fornecedor", "vendor"}, "access": {"acesso", "access"}}

// riskAnswers são as respostas aceitas, já sem acento e em minúsculas.
var riskAnswers = map[string]string{"sim": RiskYes, "yes": RiskYes, "nao": RiskNo, "no": RiskNo}

// ImportError é um erro do arquivo. Line 0 = o arquivo todo. Key é a chave do dicionário.
type ImportError struct {
	Line   int
	Column string // chave da coluna, se houver
	Key    string
}

// ImportActivity é uma atividade do arquivo.
type ImportActivity struct {
	ActivityInput
	Email, Person string
	line          int
}

// ImportStage é uma etapa do arquivo, com as atividades na ordem.
type ImportStage struct {
	Name       string
	Activities []ImportActivity
}

// Import é o projeto lido do arquivo.
type Import struct {
	Input
	OwnerEmail, ApproverEmail string
	Owner, Approver           string // nomes, para a conferência
	Reference                 string
	Stages                    []ImportStage
	line                      int
}

// Count é o número de atividades.
func (im Import) Count() int {
	n := 0
	for _, s := range im.Stages {
		n += len(s.Activities)
	}
	return n
}

// fold deixa o texto sem espaços nas pontas, minúsculo e sem os acentos do português.
func fold(s string) string {
	return strings.NewReplacer("á", "a", "à", "a", "ã", "a", "â", "a", "é", "e", "ê", "e", "í", "i",
		"ó", "o", "ô", "o", "õ", "o", "ú", "u", "ç", "c").Replace(strings.ToLower(strings.TrimSpace(s)))
}

// importDate aceita AAAA-MM-DD ou DD/MM/AAAA, que é como o Excel em português regrava a data.
func importDate(s string) string {
	s = strings.TrimSpace(s)
	if t, err := time.Parse("02/01/2006", s); err == nil {
		return t.Format(time.DateOnly)
	}
	return s
}

func isNA(s string) bool {
	switch fold(s) {
	case "n/a", "na", "nao se aplica", "not applicable":
		return true
	}
	return false
}

// importReader guarda o que já foi lido e os erros.
type importReader struct {
	im     Import
	errs   []ImportError
	stages map[string]int // nome da etapa → posição
	seen   map[string]bool
	now    time.Time
}

func (r *importReader) fail(line int, column, key string) {
	r.errs = append(r.errs, ImportError{line, column, key})
}

// ParseImport lê e confere o arquivo, sem olhar o banco. Devolve todos os erros de uma vez.
func ParseImport(data []byte, now time.Time) (Import, []ImportError) {
	r := importReader{stages: map[string]int{}, seen: map[string]bool{}, now: now}
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	switch {
	case len(data) > MaxImport:
		return r.im, []ImportError{{Key: "import.err.size"}}
	case len(bytes.TrimSpace(data)) == 0:
		return r.im, []ImportError{{Key: "import.err.empty"}}
	case !utf8.Valid(data):
		return r.im, []ImportError{{Key: "import.err.utf8"}}
	}
	cr := csv.NewReader(bytes.NewReader(data))
	first, _, _ := bytes.Cut(data, []byte("\n"))
	if bytes.Count(first, []byte(";")) > bytes.Count(first, []byte(",")) {
		cr.Comma = ';'
	}
	cr.FieldsPerRecord = -1 // o Excel às vezes corta as colunas vazias do fim
	header, err := cr.Read()
	if err != nil {
		return r.im, []ImportError{{Line: 1, Key: "import.err.csv"}}
	}
	cols, ok := importHeader(header)
	if !ok {
		return r.im, []ImportError{{Line: 1, Key: "import.err.header"}}
	}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			line := 0
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				line = pe.StartLine
			}
			r.fail(line, "", "import.err.csv")
			break
		}
		line, _ := cr.FieldPos(0)
		r.row(line, func(key string) string {
			if i, ok := cols[key]; ok && i < len(rec) {
				return strings.TrimSpace(rec[i])
			}
			return ""
		}, rec)
		if len(r.errs) >= maxImportErrors {
			break
		}
	}
	if r.im.line == 0 && len(r.errs) == 0 {
		r.fail(0, "", "import.err.no_project")
	}
	partial := FieldErrors{}
	if r.im.Risk.validate(partial); len(partial) > 0 && len(r.errs) == 0 {
		r.fail(0, "", "import.err.risk_partial")
	}
	if len(r.im.Stages) > maxStages || r.im.Count() > maxActivities {
		r.fail(0, "", "activity.err.limit")
	}
	r.im.Input = r.im.Input.Clean()
	return r.im, r.errs
}

// importHeader liga cada coluna à posição. Todas precisam existir, em qualquer ordem.
func importHeader(header []string) (map[string]int, bool) {
	cols := map[string]int{}
	for i, h := range header {
		for _, c := range importColumns {
			if n := fold(h); n == c.PT || n == c.EN || c.Key == "reference" && n == "ticket" { // "ticket": modelo de antes da 8.5
				if _, dup := cols[c.Key]; dup {
					return nil, false
				}
				cols[c.Key] = i
			}
		}
	}
	return cols, len(cols) == len(importColumns)
}

func (r *importReader) row(line int, col func(string) string, rec []string) {
	if strings.TrimSpace(strings.Join(rec, "")) == "" {
		return // linha vazia
	}
	switch importTypes[fold(col("type"))] {
	case "project":
		r.project(line, col)
	case "detail":
		r.detail(line, col)
	case "risk":
		r.risk(line, col)
	case "stage":
		name := col("name")
		if _, dup := r.stages[name]; dup {
			r.fail(line, "name", "import.err.stage_dup")
			return
		}
		r.stage(line, "name", name)
	case "activity":
		r.activity(line, col)
	default:
		r.fail(line, "type", "import.err.type")
	}
}

// columnOf traduz o campo do formulário na coluna do arquivo.
var columnOf = map[string]string{"title": "name", "objective": "text", "due": "due", "weight": "weight", "reference": "reference"}

func (r *importReader) fieldErrors(line int, errs FieldErrors, skip ...string) {
	for _, f := range skip {
		delete(errs, f)
	}
	fields := make([]string, 0, len(errs))
	for f := range errs {
		fields = append(fields, f)
	}
	sort.Strings(fields)
	for _, f := range fields {
		r.fail(line, columnOf[f], errs[f])
	}
}

func (r *importReader) project(line int, col func(string) string) {
	if r.im.line != 0 {
		r.fail(line, "type", "import.err.two_projects")
		return
	}
	r.im.line = line
	in := Input{Title: col("name"), Objective: col("text"), Due: importDate(col("due"))}.Clean()
	r.fieldErrors(line, Validate(in, r.now), "owner_id", "approver_id")
	r.im.Title, r.im.Objective, r.im.Due = in.Title, in.Objective, in.Due
	r.im.OwnerEmail, r.im.ApproverEmail = r.email(line, "owner", col), r.email(line, "approver", col)
	key, ok := CleanReference(col("reference"))
	if !ok {
		r.fail(line, "reference", "reference.err.text")
	}
	r.im.Reference = key
}

func (r *importReader) email(line int, column string, col func(string) string) string {
	v := strings.ToLower(col(column))
	if v == "" || len(v) > 254 {
		r.fail(line, column, "import.err.email_missing")
	}
	return v
}

func (r *importReader) detail(line int, col func(string) string) {
	name, section := fold(col("name")), ""
	for key, names := range SectionNames {
		if name == names[0] || name == names[1] {
			section = key
		}
	}
	if section == "" {
		r.fail(line, "name", "import.err.section")
		return
	}
	if r.seen[section] {
		r.fail(line, "name", "import.err.section_dup")
		return
	}
	r.seen[section] = true
	d := Detail{Text: col("text")}
	if isNA(d.Text) {
		d = Detail{NA: true}
	}
	errs := FieldErrors{}
	Details{section: d}.validate(errs)
	if len(errs) > 0 {
		r.fail(line, "text", "details.err.long")
	}
	if r.im.Details == nil {
		r.im.Details = Details{}
	}
	r.im.Details[section] = d
}

// risk lê a resposta de uma pergunta: o nome dela e, na descrição, sim ou não.
func (r *importReader) risk(line int, col func(string) string) {
	name, question := fold(col("name")), ""
	for key, names := range RiskNames {
		if name == names[0] || name == names[1] {
			question = key
		}
	}
	answer := riskAnswers[fold(col("text"))]
	_, dup := r.im.Risk[question]
	switch {
	case question == "":
		r.fail(line, "name", "import.err.risk")
	case dup:
		r.fail(line, "name", "import.err.risk_dup")
	case answer == "":
		r.fail(line, "text", "import.err.risk_answer")
	default:
		if r.im.Risk == nil {
			r.im.Risk = Risk{}
		}
		r.im.Risk.Set(question, answer)
	}
}

// stage devolve a posição da etapa, criando na primeira vez em que o nome aparece.
func (r *importReader) stage(line int, column, name string) (int, bool) {
	if !ValidStageName(name) {
		r.fail(line, column, "stage.err.name")
		return 0, false
	}
	i, ok := r.stages[name]
	if !ok {
		i = len(r.im.Stages)
		r.stages[name] = i
		r.im.Stages = append(r.im.Stages, ImportStage{Name: name})
	}
	return i, true
}

func (r *importReader) activity(line int, col func(string) string) {
	in := ActivityInput{Title: col("name"), Due: importDate(col("due")), Weight: col("weight"), Reference: col("reference")}.Clean()
	r.fieldErrors(line, ValidateActivity(in, "", r.now), "stage_id", "assignee_id")
	a := ImportActivity{ActivityInput: in, Email: r.email(line, "owner", col), line: line}
	if i, ok := r.stage(line, "stage", col("stage")); ok {
		r.im.Stages[i].Activities = append(r.im.Stages[i].Activities, a)
	}
}

// resolve troca os e-mails pelas pessoas e confere os papéis (SD1, SD3 e S2 da 1.4).
func (im *Import) resolve(ctx context.Context, q rowsQuerier, a Actor) ([]ImportError, error) {
	emails := []string{im.OwnerEmail, im.ApproverEmail}
	for _, st := range im.Stages {
		for _, act := range st.Activities {
			emails = append(emails, act.Email)
		}
	}
	type person struct {
		id                       int64
		name                     string
		manage, approve, receive bool
	}
	rows, err := q.Query(ctx, `SELECT p.id, lower(p.email), p.display_name, `+hasPerm("p.id", "'project.manage'")+`,
		`+hasPerm("p.id", "'project.approve'")+`, `+hasPerm("p.id", "'activity.update_own'")+`
		FROM pmo.users p WHERE lower(p.email) = ANY($1)`, emails)
	if err != nil {
		return nil, err
	}
	people := map[string]person{}
	var p person
	var email string
	if _, err = pgx.ForEachRow(rows, []any{&p.id, &email, &p.name, &p.manage, &p.approve, &p.receive}, func() error {
		people[email] = p
		return nil
	}); err != nil {
		return nil, err
	}
	var errs []ImportError
	owner, approver := people[im.OwnerEmail], people[im.ApproverEmail]
	if !owner.manage {
		errs = append(errs, ImportError{im.line, "owner", "import.err.owner"})
	}
	switch {
	case !approver.approve:
		errs = append(errs, ImportError{im.line, "approver", "import.err.approver"})
	case approver.id == a.ID || approver.id == owner.id:
		errs = append(errs, ImportError{im.line, "approver", "project.err.sod"})
	}
	im.OwnerID, im.Owner, im.ApproverID, im.Approver = owner.id, owner.name, approver.id, approver.name
	for i := range im.Stages {
		for j := range im.Stages[i].Activities {
			act := &im.Stages[i].Activities[j]
			who := people[act.Email]
			if !who.receive && len(errs) < maxImportErrors {
				errs = append(errs, ImportError{act.line, "owner", "import.err.assignee"})
			}
			act.AssigneeID, act.Person = who.id, who.name
		}
	}
	return errs, nil
}

// PreviewImport confere o arquivo, inclusive as pessoas, sem gravar nada.
func (s Store) PreviewImport(ctx context.Context, a Actor, data []byte) (Import, []ImportError, error) {
	im, errs := ParseImport(data, s.now())
	if len(errs) > 0 {
		return im, errs, nil
	}
	errs, err := im.resolve(ctx, s.Pool, a)
	return im, errs, err
}

// errImport desfaz a transação quando a conferência das pessoas falha.
var errImport = errors.New("project: arquivo com erros")

// ImportProject confere tudo de novo e grava o projeto como rascunho, com etapas e atividades.
func (s Store) ImportProject(ctx context.Context, a Actor, data []byte) (int64, []ImportError, error) {
	im, errs := ParseImport(data, s.now())
	if len(errs) > 0 {
		return 0, errs, nil
	}
	var id int64
	d := map[string]string{"stages": strconv.Itoa(len(im.Stages)), "activities": strconv.Itoa(im.Count())}
	err := s.run(ctx, a, EvImport, d, func(tx pgx.Tx) error {
		var err error
		if errs, err = im.resolve(ctx, tx, a); err != nil {
			return err
		}
		if len(errs) > 0 {
			return errImport
		}
		if err := checkChosen(ctx, tx, people{a.ID, im.OwnerID, im.ApproverID}); err != nil {
			return err
		}
		due, _ := ParseDue(im.Due)
		if err := tx.QueryRow(ctx, `INSERT INTO pmo.projects
			(title, objective, requester_user_id, owner_user_id, approver_user_id, due_date, status, reference)
			VALUES ($1, $2, $3, $4, $5, $6, 'draft', nullif($7, '')) RETURNING id`,
			im.Title, im.Objective, a.ID, im.OwnerID, im.ApproverID, due, im.Reference).Scan(&id); err != nil {
			return err
		}
		d["project_id"] = idText(id)
		if err := saveRisk(ctx, tx, id, im.Risk); err != nil {
			return err
		}
		if err := saveDetails(ctx, tx, id, im.Details); err != nil {
			return err
		}
		checked := map[int64]bool{}
		for i, st := range im.Stages {
			var stageID int64
			if err := tx.QueryRow(ctx, `INSERT INTO pmo.stages (project_id, name, position) VALUES ($1, $2, $3) RETURNING id`,
				id, st.Name, i+1).Scan(&stageID); err != nil {
				return err
			}
			for _, act := range st.Activities {
				if !checked[act.AssigneeID] {
					if err := checkAssignee(ctx, tx, act.AssigneeID); err != nil {
						return err
					}
					checked[act.AssigneeID] = true
				}
				due, _ := ParseDue(act.Due)
				weight, _ := parseWeight(act.Weight)
				if _, err := tx.Exec(ctx, `INSERT INTO pmo.activities
					(project_id, stage_id, title, assignee_user_id, due_date, weight, reference)
					VALUES ($1, $2, $3, $4, $5, $6, nullif($7, ''))`,
					id, stageID, act.Title, act.AssigneeID, due, weight, act.Reference); err != nil {
					return err
				}
			}
		}
		return addHistory(ctx, tx, a, id, ActImport, "", StatusDraft, "",
			map[string]string{"stages": d["stages"], "activities": d["activities"]})
	})
	if errors.Is(err, errImport) {
		return 0, errs, nil
	}
	return id, nil, err
}

// ImportSample é o modelo para baixar, com pessoas e datas fictícias.
func ImportSample(english bool, now time.Time) [][]string {
	today := Today(now)
	day := func(n int) string { return today.AddDate(0, 0, n).Format(time.DateOnly) }
	header := make([]string, len(importColumns))
	for i, c := range importColumns {
		header[i] = c.PT
		if english {
			header[i] = c.EN
		}
	}
	out := [][]string{header}
	pick := func(pt, en string) string {
		if english {
			return en
		}
		return pt
	}
	out = append(out, []string{pick("projeto", "project"), pick("Título do projeto", "Project title"),
		pick("Objetivo do projeto", "Project objective"), "", "responsavel@example.com", "aprovador@example.com", day(90), "", ""})
	for _, q := range RiskQuestions {
		out = append(out, []string{pick("risco", "risk"), pick(RiskNames[q][0], RiskNames[q][1]), pick("não", "no"), "", "", "", "", "", ""})
	}
	for _, s := range Sections {
		out = append(out, []string{pick("detalhe", "detail"), pick(SectionNames[s][0], SectionNames[s][1]), pick("Não se aplica", "Not applicable"), "", "", "", "", "", ""})
	}
	plan, run := pick("Planejamento", "Planning"), pick("Execução", "Execution")
	stage, act := pick("etapa", "stage"), pick("atividade", "activity")
	return append(out,
		[]string{stage, plan, "", "", "", "", "", "", ""},
		[]string{stage, run, "", "", "", "", "", "", ""},
		[]string{act, pick("Definir o escopo", "Define the scope"), "", plan, "pessoa@example.com", "", day(15), "1", ""},
		[]string{act, pick("Implantar", "Deploy"), "", run, "pessoa@example.com", "", day(60), "3", ""})
}
