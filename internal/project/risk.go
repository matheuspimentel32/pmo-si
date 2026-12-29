package project

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Perguntas de risco (7.4, plano F7.4): com algum "sim", as seções dos detalhes são exigidas no envio.

// RiskQuestions são as perguntas, na ordem da tela e das colunas da 0018.
var RiskQuestions = []string{"data", "vendor", "access"}

// Respostas aceitas no formulário. Qualquer outro texto conta como sem resposta.
const (
	RiskYes = "yes"
	RiskNo  = "no"
)

// ErrRiskMissing: faltam respostas para enviar à aprovação.
var ErrRiskMissing = errors.New("project: faltam as respostas de risco para enviar à aprovação")

// ErrDataDetail: há dado pessoal ou sigiloso, e a seção de dados está como "Não se aplica" (F11, 11.6).
var ErrDataDetail = errors.New("project: a seção de dados precisa de descrição para enviar à aprovação")

// Risk são as respostas, pela pergunta. Ausente = não informado.
type Risk map[string]bool

// NoRisk responde "não" a tudo. Usado pelo seed e pelos testes.
func NoRisk() Risk {
	r := Risk{}
	for _, q := range RiskQuestions {
		r[q] = false
	}
	return r
}

// Answer devolve a resposta como texto do formulário ("" = não informado).
func (r Risk) Answer(q string) string {
	yes, ok := r[q]
	switch {
	case !ok:
		return ""
	case yes:
		return RiskYes
	}
	return RiskNo
}

// Set guarda a resposta vinda do formulário.
func (r Risk) Set(q, answer string) {
	if answer == RiskYes || answer == RiskNo {
		r[q] = answer == RiskYes
	}
}

// Any diz se alguma resposta é "sim".
func (r Risk) Any() bool { return r["data"] || r["vendor"] || r["access"] }

// Low diz se as três respostas são "não": os detalhes são opcionais.
func (r Risk) Low() bool { return len(r.Missing()) == 0 && !r.Any() }

// Missing aponta as perguntas sem resposta.
func (r Risk) Missing() FieldErrors {
	errs := FieldErrors{}
	for _, q := range RiskQuestions {
		if _, ok := r[q]; !ok {
			errs["risk_"+q] = "risk.err.missing"
		}
	}
	return errs
}

// validate aceita as três respostas ou nenhuma (S1), igual ao CHECK da 0018.
func (r Risk) validate(errs FieldErrors) {
	if missing := r.Missing(); len(missing) < len(RiskQuestions) {
		for k := range missing {
			errs[k] = "risk.err.partial"
		}
	}
}

// columns são os valores para o banco, na ordem de RiskQuestions: nil quando não respondida.
func (r Risk) columns() (data, vendor, access *bool) {
	get := func(q string) *bool {
		if v, ok := r[q]; ok {
			return &v
		}
		return nil
	}
	return get("data"), get("vendor"), get("access")
}

func riskFrom(data, vendor, access *bool) Risk {
	r := Risk{}
	for i, v := range []*bool{data, vendor, access} {
		if v != nil {
			r[RiskQuestions[i]] = *v
		}
	}
	return r
}

// lacksData diz se há dado pessoal ou sigiloso sem descrição na seção de dados.
func lacksData(r Risk, d Details) bool { return r["data"] && d["data"].Text == "" }

// checkComplete é a regra do envio: as três respostas; com algum "sim", todos os detalhes; e, com dado
// pessoal ou sigiloso, a seção de dados descrita.
func checkComplete(r Risk, d Details) error {
	switch {
	case len(r.Missing()) > 0:
		return ErrRiskMissing
	case r.Any() && len(d.Missing()) > 0:
		return ErrDetailsMissing
	case lacksData(r, d):
		return ErrDataDetail
	}
	return nil
}

// MissingToSubmit aponta, campo a campo, o que falta para enviar à aprovação.
func (in Input) MissingToSubmit() (FieldErrors, error) {
	err := checkComplete(in.Risk, in.Details)
	switch err {
	case ErrRiskMissing:
		return in.Risk.Missing(), err
	case ErrDetailsMissing, ErrDataDetail:
		missing := in.Details.Missing()
		if lacksData(in.Risk, in.Details) {
			missing["detail_data"] = "details.err.data_required"
		}
		return missing, err
	}
	return nil, nil
}

// saveRisk grava as respostas do rascunho.
func saveRisk(ctx context.Context, tx pgx.Tx, projectID int64, r Risk) error {
	data, vendor, access := r.columns()
	_, err := tx.Exec(ctx, `UPDATE pmo.projects SET risk_data = $2, risk_vendor = $3, risk_access = $4 WHERE id = $1`,
		projectID, data, vendor, access)
	return err
}

func loadRisk(ctx context.Context, tx pgx.Tx, projectID int64) (Risk, error) {
	var data, vendor, access *bool
	err := tx.QueryRow(ctx, `SELECT risk_data, risk_vendor, risk_access FROM pmo.projects WHERE id = $1`, projectID).
		Scan(&data, &vendor, &access)
	return riskFrom(data, vendor, access), err
}
