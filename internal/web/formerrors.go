package web

import "pmo-si/internal/project"

// Resumo dos erros no topo do formulário, com link para cada campo (relatório de 2026-12-29, nº 8).

// formError é um campo com erro: o nome na tela e a mensagem (chaves do dicionário) e o id do campo.
type formError struct{ Label, Anchor, Err string }

// formErrors é o aviso do topo: a mensagem geral, se houver, e os campos na ordem da tela.
type formErrors struct {
	Class, Title string
	Items        []formError
}

type formField struct{ name, label string }

// formFields são os campos dos formulários de projeto e de atividade, na ordem em que aparecem.
func formFields() []formField {
	out := []formField{{"title", "project.title_field"}, {"objective", "project.objective"}, {"stage_id", "activity.stage"},
		{"owner_id", "project.owner"}, {"assignee_id", "project.owner"}, {"approver_id", "project.approver"}, {"due", "project.due"},
		{"weight", "activity.weight"}, {"reference", "reference.key"}}
	for _, q := range project.RiskQuestions {
		out = append(out, formField{"risk_" + q, "risk." + q})
	}
	for _, s := range project.Sections {
		out = append(out, formField{"detail_" + s, "details." + s})
	}
	return out
}

// newFormErrors monta o aviso. A mensagem geral igual à de um campo não se repete.
func newFormErrors(n *notice, errs project.FieldErrors) *formErrors {
	out := &formErrors{Class: "error", Title: "form.err.summary"}
	repeated := false
	for _, f := range formFields() {
		if key := errs[f.name]; key != "" {
			out.Items = append(out.Items, formError{f.label, "campo-" + f.name, key})
			repeated = repeated || n != nil && n.Key == key
		}
	}
	if n != nil && !repeated {
		out.Class, out.Title = n.Class, n.Key
	}
	if n == nil && len(out.Items) == 0 {
		return nil
	}
	return out
}
