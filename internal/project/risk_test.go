package project

import (
	"errors"
	"strings"
	"testing"
)

// riskCases são todas as combinações de sim e não.
func riskCases() []Risk {
	var out []Risk
	for i := range 8 {
		out = append(out, Risk{"data": i&1 > 0, "vendor": i&2 > 0, "access": i&4 > 0})
	}
	return out
}

func TestCheckComplete(t *testing.T) {
	partial := NotApplicable()
	delete(partial, "risks")
	for i, r := range riskCases() {
		if r.Any() != (i > 0) || r.Low() != (i == 0) {
			t.Errorf("%v: any %t, low %t", r, r.Any(), r.Low())
		}
		var want error
		if i > 0 {
			want = ErrDetailsMissing
		}
		for name, d := range map[string]Details{"vazio": nil, "falta uma": partial} {
			if got := checkComplete(r, d); !errors.Is(got, want) {
				t.Errorf("%v com detalhes %s: %v, esperado %v", r, name, got, want)
			}
		}
		var na error // com dado pessoal ou sigiloso, "Não se aplica" não serve para a seção de dados
		if r["data"] {
			na = ErrDataDetail
		}
		if got := checkComplete(r, NotApplicable()); !errors.Is(got, na) {
			t.Errorf("%v com tudo \"não se aplica\": %v, esperado %v", r, got, na)
		}
		described := NotApplicable()
		described["data"] = Detail{Text: "Nome e e-mail"}
		if got := checkComplete(r, described); got != nil {
			t.Errorf("%v com tudo respondido: %v", r, got)
		}
	}
	for _, r := range []Risk{nil, {}, {"data": false}, {"data": true, "vendor": true}} {
		if got := checkComplete(r, NotApplicable()); !errors.Is(got, ErrRiskMissing) {
			t.Errorf("%v: %v", r, got)
		}
		if r.Low() {
			t.Errorf("%v: sem resposta não é risco baixo", r)
		}
	}
}

func TestMissingToSubmitPointsToTheField(t *testing.T) {
	yes := Risk{"data": true, "vendor": false, "access": false}
	for name, c := range map[string]struct {
		d    Details
		n    int
		key  string
		want error
	}{"tudo não se aplica": {NotApplicable(), 1, "details.err.data_required", ErrDataDetail},
		"nada respondido": {nil, len(Sections), "details.err.data_required", ErrDetailsMissing}} {
		errs, err := Input{Risk: yes, Details: c.d}.MissingToSubmit()
		if !errors.Is(err, c.want) || len(errs) != c.n || errs["detail_data"] != c.key {
			t.Errorf("%s: %v %v", name, errs, err)
		}
	}
}

func TestRiskAnswers(t *testing.T) {
	r := Risk{}
	r.Set("data", "yes")
	r.Set("vendor", "no")
	r.Set("access", "talvez")
	if r.Answer("data") != "yes" || r.Answer("vendor") != "no" || r.Answer("access") != "" {
		t.Errorf("%v", r)
	}
	for n, c := range map[int]Risk{0: {}, 1: r, 2: {"data": true}} { // n = perguntas apontadas
		errs := FieldErrors{}
		if c.validate(errs); len(errs) != n {
			t.Errorf("%v: %v", c, errs)
		}
	}
	for _, c := range append(riskCases(), Risk{}) {
		if back := riskFrom(c.columns()); len(back) != len(c) || back.Answer("data") != c.Answer("data") ||
			back.Answer("vendor") != c.Answer("vendor") || back.Answer("access") != c.Answer("access") {
			t.Errorf("ida e volta ao banco: %v virou %v", c, back)
		}
	}
}

func TestParseImportRisk(t *testing.T) {
	const three = "risco;dados;Sim\nrisk;vendor;no\nRisco;ACESSO;NÃO\n"
	im, errs := ParseImport([]byte(header+projectRow+three), now6)
	if len(errs) != 0 || im.Risk.Answer("data") != "yes" || im.Risk.Answer("vendor") != "no" || im.Risk.Answer("access") != "no" {
		t.Errorf("%v %v", im.Risk, errs)
	}
	if im, errs := ParseImport([]byte(header+projectRow), now6); len(errs) != 0 || len(im.Risk) != 0 {
		t.Errorf("arquivo antigo, sem as perguntas: %v %v", im.Risk, errs)
	}
	for body, key := range map[string]string{"risco;cor;sim\n": "import.err.risk", three + "risco;dados;não\n": "import.err.risk_dup",
		"risco;dados;talvez\n": "import.err.risk_answer", "risco;dados;\n": "import.err.risk_answer", "risco;dados;sim\n": "import.err.risk_partial"} {
		if _, errs := ParseImport([]byte(header+projectRow+body), now6); len(errs) != 1 || errs[0].Key != key {
			t.Errorf("%q: %v", strings.TrimSpace(body), errs)
		}
	}
	for _, english := range []bool{false, true} {
		var b strings.Builder
		for _, row := range ImportSample(english, now6) {
			b.WriteString(strings.Join(row, ";") + "\n")
		}
		if im, _ := ParseImport([]byte(b.String()), now6); !im.Risk.Low() {
			t.Errorf("modelo sem as três respostas (inglês %t): %v", english, im.Risk)
		}
	}
}
