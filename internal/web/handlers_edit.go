package web

import (
	"errors"
	"net/http"

	"pmo-si/internal/project"
)

// Edição do projeto aprovado e detalhes (6.1 e 6.2, plano F6).

var errSameText = errors.New("nada mudou no texto")

// editActions são as ações feitas na tela Editar projeto: no erro, a pessoa volta a ela.
var editActions = map[string]bool{"edited": true, "due_request": true, "owner": true, "reference": true}

// detailField é uma seção dos detalhes num formulário ou na leitura.
type detailField struct {
	Section string
	project.Detail
	Err string
}

// newDetailFields monta as seções na ordem de preenchimento.
func newDetailFields(d project.Details, errs project.FieldErrors) []detailField {
	out := make([]detailField, 0, len(project.Sections))
	for _, s := range project.Sections {
		out = append(out, detailField{s, d[s], errs["detail_"+s]})
	}
	return out
}

// riskField é uma pergunta de risco num formulário ou na leitura. Answer vazia = não informado.
type riskField struct{ Question, Answer, Err string }

func newRiskFields(r project.Risk, errs project.FieldErrors) []riskField {
	out := make([]riskField, 0, len(project.RiskQuestions))
	for _, q := range project.RiskQuestions {
		out = append(out, riskField{q, r.Answer(q), errs["risk_"+q]})
	}
	return out
}

func riskInput(r *http.Request) project.Risk {
	out := project.Risk{}
	for _, q := range project.RiskQuestions {
		out.Set(q, r.PostFormValue("risk_"+q))
	}
	return out
}

// detailsOpen diz se as seções começam abertas: ficam recolhidas quando tudo é "não" (S4), menos se há erro nelas.
func detailsOpen(in project.Input, errs project.FieldErrors) bool {
	for _, s := range project.Sections {
		if errs["detail_"+s] != "" {
			return true
		}
	}
	return !in.Risk.Low()
}

func detailsInput(r *http.Request) project.Details {
	d := project.Details{}
	for _, s := range project.Sections {
		d[s] = project.Detail{Text: r.PostFormValue("detail_" + s), NA: r.PostFormValue("na_"+s) == "1"}
	}
	return d
}

// projectSaveText grava título, objetivo e detalhes do projeto aprovado.
func (s *Server) projectSaveText(w http.ResponseWriter, r *http.Request) {
	in := project.EditInput{Title: r.PostFormValue("title"), Objective: r.PostFormValue("objective"), Details: detailsInput(r)}.Clean()
	reason := project.CleanReason(r.PostFormValue("reason"))
	if errs := in.Validate(); len(errs) > 0 {
		if p, ok := s.loadProject(w, r); ok {
			s.renderProjectView(w, r, http.StatusBadRequest, p, projectViewData{Editing: true, In: &in, Errors: errs,
				Reason: reason, Notice: &notice{"error", "identity.err.invalid"}})
		}
		return
	}
	s.projectAction(w, r, "edited", func(a project.Actor, id int64) error {
		if !project.ValidReason(reason) {
			return errReasonMissing
		}
		err := s.d.Projects.Edit(r.Context(), a, id, r.PostFormValue("seen"), in, reason)
		if errors.Is(err, project.ErrNoChange) {
			return errSameText
		}
		return err
	})
}
