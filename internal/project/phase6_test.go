package project

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var now6 = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func TestDraftPlanRules(t *testing.T) {
	st := state{people: people{requester: 1, owner: 2, approver: 3}, status: StatusDraft}
	creator := manager{actor: Actor{ID: 1}, hasCreate: true}
	owner := manager{actor: Actor{ID: 2}, hasCreate: true, hasManage: true}
	root := manager{actor: Actor{ID: 9, BreakGlass: true}}
	check := func(name string, m manager, status string, want error) {
		t.Helper()
		s := st
		s.status = status
		if got := checkPlan(m, s); !errors.Is(got, want) {
			t.Errorf("%s em %s: %v, esperado %v", name, status, got, want)
		}
	}
	check("quem cadastrou", creator, StatusDraft, nil)
	check("quem cadastrou e perdeu o papel", manager{actor: Actor{ID: 1}}, StatusDraft, ErrNotRequester)
	check("responsável", owner, StatusDraft, ErrNotRequester)
	check("root", root, StatusDraft, nil)
	for _, m := range []manager{creator, owner, root} {
		check("ninguém", m, StatusPending, ErrStatus)
		check("ninguém", m, StatusRejected, ErrStatus)
	}
	check("quem cadastrou", creator, StatusInProgress, ErrNotManager)
	check("responsável", owner, StatusInProgress, nil)
	if r := planRights(creator, st); !r.Edit || r.Deps {
		t.Errorf("rascunho: monta o plano, sem dependências: %+v", r)
	}
}

func TestEditRules(t *testing.T) {
	st := state{people: people{1, 2, 3}, status: StatusInProgress, executed: true}
	owner := manager{actor: Actor{ID: 2}, hasManage: true}
	if err := checkOp(OpEdit, owner, st); err != nil {
		t.Error(err)
	}
	if err := checkOp(OpEdit, manager{actor: Actor{ID: 3}, hasApprove: true, hasManage: true}, st); !errors.Is(err, ErrNotManager) {
		t.Errorf("aprovador: %v", err)
	}
	for _, status := range []string{StatusDraft, StatusPending, StatusDone, StatusCancelled} {
		st.status = status
		if err := checkOp(OpEdit, owner, st); !errors.Is(err, ErrStatus) {
			t.Errorf("%s: %v", status, err)
		}
	}
	if ValidStatusOp("edit") {
		t.Error("edit não é ação de status")
	}
}

func TestDetails(t *testing.T) {
	if n := len((Details{}).Missing()); n != len(Sections) {
		t.Errorf("faltando: %d", n)
	}
	if len(NotApplicable().Missing()) != 0 {
		t.Error("tudo respondido")
	}
	errs := FieldErrors{}
	Details{"scope": {Text: "x", NA: true}, "risks": {Text: strings.Repeat("á", 4001)}, "data": {Text: strings.Repeat("á", 4000)}}.validate(errs)
	if len(errs) != 2 || errs["detail_scope"] != "details.err.both" || errs["detail_risks"] != "details.err.long" {
		t.Errorf("%v", errs)
	}
	a := EditInput{Title: "T", Objective: "a\r\nb", Details: Details{}}
	b := EditInput{Title: " T ", Objective: "a\nb"}
	if a.Tag() != b.Tag() {
		t.Error("espaço e quebra de linha do navegador não contam como mudança")
	}
	b.Details = Details{"scope": {NA: true}}
	if a.Tag() == b.Tag() || len(textChanges(a.Clean(), b.Clean())) != 1 {
		t.Error("mudança de detalhe não percebida")
	}
	if len(SectionNames) != len(Sections) {
		t.Error("seção sem nome no arquivo de importação")
	}
}

func TestEvidenceFile(t *testing.T) {
	pdf, zip := []byte("%PDF-1.7 x"), []byte("PK\x03\x04 x")
	good := map[string][]byte{"laudo.pdf": pdf, "Laudo Final.PDF": pdf, "prova.zip": zip, `C:\temp\a.pdf`: pdf, "../../a.zip": zip}
	for name, b := range good {
		if n, _, err := (File{name, b}).check(); err != nil || strings.ContainsAny(n, `/\`) {
			t.Errorf("%q: %q %v", name, n, err)
		}
	}
	bad := []File{{"a.pdf", zip}, {"a.zip", pdf}, {"a.exe", pdf}, {"a", pdf}, {"", pdf}, {"a.pdf", nil}, {"a.pdf.html", pdf},
		{"a\n.pdf", pdf}, {"fdp\u202e.pdf", pdf}, {strings.Repeat("a", 150) + ".pdf", pdf}, {"a.pdf", append(pdf, make([]byte, MaxEvidence)...)}}
	for _, f := range bad {
		if _, _, err := f.check(); !errors.Is(err, ErrEvidenceFile) {
			t.Errorf("%q deveria ser recusado", f.Name)
		}
	}
	for _, c := range []struct {
		status, comment string
		f               *File
		want            error
	}{{ActivityDone, "", nil, ErrEvidence}, {ActivityDone, "Feito", nil, nil}, {ActivityDone, "", &File{"a.pdf", pdf}, nil},
		{ActivityDone, "Feito", &File{"a.txt", pdf}, ErrEvidenceFile}, {ActivityInProgress, "", nil, nil}, {ActivityTodo, "", &File{"a.pdf", pdf}, ErrEvidenceFile}} {
		if got := checkEvidence(c.status, c.comment, c.f); !errors.Is(got, c.want) {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

const header = "tipo;nome;descricao;etapa;responsavel;aprovador;prazo;peso;referencia\n"
const projectRow = "projeto;P;Objetivo;;A@example.com;b@example.com;2027-03-31;;SEC-1\n"

func TestParseImportSample(t *testing.T) {
	for _, english := range []bool{false, true} {
		var b strings.Builder
		for _, row := range ImportSample(english, now6) {
			b.WriteString(strings.Join(row, ";") + "\r\n")
		}
		im, errs := ParseImport([]byte("\ufeff"+b.String()), now6)
		if len(errs) != 0 || im.Count() != 2 || len(im.Stages) != 2 || len(im.Details.Missing()) != 0 {
			t.Errorf("modelo (inglês %t): %v %+v", english, errs, im)
		}
	}
}

func TestParseImport(t *testing.T) {
	im, errs := ParseImport([]byte(header+projectRow+
		"Detalhe;Autenticação;\"linha 1\nlinha 2; com separador\"\n"+ // colunas vazias do fim cortadas
		"detalhe;backup;n/a\n;;;;;;;;\n"+
		"atividade;Fazer;;Nova;c@example.com;;15/01/2027;;\n"), now6)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if im.OwnerEmail != "a@example.com" || im.Reference != "SEC-1" || im.Details["authentication"].Text != "linha 1\nlinha 2; com separador" || !im.Details["backup"].NA {
		t.Errorf("%+v", im)
	}
	if a := im.Stages[0].Activities[0]; im.Stages[0].Name != "Nova" || a.Due != "2027-01-15" || a.Weight != "1" || a.line != 7 {
		t.Errorf("%+v", a)
	}
	if _, errs := ParseImport([]byte(strings.Replace(header, "referencia", "ticket", 1)+projectRow), now6); len(errs) != 0 {
		t.Errorf("modelo antigo, com a coluna ticket: %v", errs)
	}
	if _, errs := ParseImport([]byte("type,name,description,stage,owner,approver,due,weight,reference\nproject,P,O,,a@x,b@x,2027-01-01,,\n"), now6); len(errs) != 0 {
		t.Errorf("vírgula e inglês: %v", errs)
	}
}

func TestParseImportErrors(t *testing.T) {
	big := header + projectRow + strings.Repeat("etapa;x\n", 60)
	cases := map[string]struct {
		body, key string
		line      int
	}{
		"vazio": {" \n", "import.err.empty", 0}, "latin1": {header + "projeto;Avalia\xe7\xe3o", "import.err.utf8", 0},
		"cabeçalho": {"tipo;nome\n", "import.err.header", 1}, "coluna repetida": {"tipo;" + header, "import.err.header", 1},
		"sem projeto": {header + "etapa;A\n", "import.err.no_project", 0}, "dois projetos": {header + projectRow + projectRow, "import.err.two_projects", 3},
		"tipo": {header + projectRow + "tarefa;A\n", "import.err.type", 3}, "seção": {header + projectRow + "detalhe;cor;x\n", "import.err.section", 3},
		"seção repetida":   {header + projectRow + "detalhe;dados;x\ndetalhe;dados;y\n", "import.err.section_dup", 4},
		"etapa repetida":   {header + projectRow + "etapa;A\netapa;A\n", "import.err.stage_dup", 4},
		"prazo vencido":    {header + projectRow + "atividade;A;;E;c@x;;2020-01-01\n", "project.err.due", 3},
		"sem etapa":        {header + projectRow + "atividade;A;;;c@x;;2027-01-01\n", "stage.err.name", 3},
		"sem e-mail":       {header + projectRow + "atividade;A;;E;;;2027-01-01\n", "import.err.email_missing", 3},
		"peso":             {header + projectRow + "atividade;A;;E;c@x;;2027-01-01;0\n", "activity.err.weight", 3},
		"referência":       {header + projectRow + "atividade;A;;E;c@x;;2027-01-01;1;" + strings.Repeat("x", 201) + "\n", "reference.err.text", 3},
		"aspas":            {header + projectRow + "etapa;\"A\n", "import.err.csv", 3},
		"etapas repetidas": {big, "import.err.stage_dup", 4},
	}
	for name, c := range cases {
		_, errs := ParseImport([]byte(c.body), now6)
		if len(errs) == 0 || errs[0].Key != c.key || errs[0].Line != c.line {
			t.Errorf("%s: %v", name, errs)
		}
	}
	if _, errs := ParseImport([]byte(big), now6); len(errs) != maxImportErrors {
		t.Errorf("limite de erros: %d", len(errs))
	}
	if _, errs := ParseImport(make([]byte, MaxImport+1), now6); errs[0].Key != "import.err.size" {
		t.Errorf("tamanho: %v", errs)
	}
}
