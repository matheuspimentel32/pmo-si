package web

import (
	"errors"
	"net/http"

	"pmo-si/internal/project"
)

// Edição do projeto aprovado e detalhes (6.1 e 6.2, plano F6).

var errSameText = errors.New("nada mudou no texto")

// editActions são as ações feitas na tela Editar projeto: no erro, a pessoa volta a ela.
var editActions = map[string]bool{"edited": true, "due": true, "owner": true, "jira": true}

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
