package web

import (
	"errors"
	"net/http"
	"strings"

	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
	"pmo-si/internal/settings"
)

// Modelos de projeto (2.4), ticket do Jira (3.4) e troca do responsável.

var errJiraKey = errors.New("chave do Jira inválida")

// extrasView é o que essas funções acrescentam à ficha do projeto.
type extrasView struct {
	JiraBase  string
	Templates []settings.Template // só quando o projeto ainda não tem etapas
	CanOwner  bool
	NewOwners []project.Person
}

// jiraView é a chave com o link, se houver endereço configurado.
type jiraView struct{ Key, URL string }

func newJiraView(base, key string) jiraView { return jiraView{key, settings.JiraLink(base, key)} }

func (s *Server) loadExtras(r *http.Request, d *projectViewData) error {
	var err error
	if s.d.Settings != nil {
		if d.JiraBase, err = s.d.Settings.GetJira(r.Context()); err != nil {
			return err
		}
		if d.Plan.CanEdit && len(d.Plan.Stages) == 0 {
			if d.Templates, err = s.d.Settings.Templates(r.Context(), true); err != nil {
				return err
			}
		}
	}
	if d.CanOwner = d.Ops[string(project.OpChangeOwner)]; !d.CanOwner {
		return nil
	}
	owners, err := s.d.Projects.Owners(r.Context())
	for _, p := range owners {
		if p.ID != d.Project.OwnerID && p.ID != d.Project.ApproverID {
			d.NewOwners = append(d.NewOwners, p)
		}
	}
	return err
}

func (s *Server) extrasRoutes(h func(string, rbac.Permission, http.HandlerFunc)) {
	// Quem pode é conferido no store, na transação.
	h("POST /projetos/{id}/responsavel", rbac.ProjectView, s.ownerChange)
	h("POST /projetos/{id}/jira", rbac.ProjectCreate, s.jiraKeyUpdate)
	h("POST /projetos/{id}/modelo", rbac.ProjectCreate, s.templateApply)
}

func (s *Server) ownerChange(w http.ResponseWriter, r *http.Request) {
	seenOwner, _ := parseID(r.PostFormValue("seen_owner"))
	newOwner, _ := parseID(r.PostFormValue("owner_id"))
	reason := project.CleanReason(r.PostFormValue("reason"))
	s.projectAction(w, r, "owner", func(a project.Actor, id int64) error {
		if !project.ValidReason(reason) {
			return errReasonMissing
		}
		return s.d.Projects.ChangeOwner(r.Context(), a, id, r.PostFormValue("seen"), seenOwner, newOwner, reason)
	})
}

func (s *Server) jiraKeyUpdate(w http.ResponseWriter, r *http.Request) {
	s.planAction(w, r, "jira", planError{}, func(a project.Actor, id int64) error {
		err := s.d.Projects.SetJiraKey(r.Context(), a, id, r.PostFormValue("key"))
		if errors.Is(err, project.ErrInvalid) {
			return errJiraKey
		}
		return err
	})
}

func (s *Server) templateApply(w http.ResponseWriter, r *http.Request) {
	tid, _ := parseID(r.PostFormValue("template_id"))
	s.planAction(w, r, "template", planError{}, func(a project.Actor, id int64) error {
		return s.d.Projects.ApplyTemplate(r.Context(), a, id, tid)
	})
}

func (s *Server) jiraUpdate(w http.ResponseWriter, r *http.Request) {
	s.paramSaved(w, r, s.d.Settings.SetJira(r.Context(), settingsActor(r), r.PostFormValue("base_url")), s.renderParams)
}

// --- modelos na Administração ----------------------------------------------------

const templatesPath = "/admin/modelos"

type templatesData struct {
	Notice *notice
	Items  []settings.Template
	Failed settings.Template // o que foi digitado, devolvido no erro
	New    settings.Template // formulário do modelo novo
}

func (s *Server) templateRoutes() {
	s.mux.Handle("GET "+templatesPath, s.authed(s.require(rbac.AdminParamsManage, s.RequireReauth(http.HandlerFunc(s.templatesList)))))
	s.mux.Handle("POST "+templatesPath, s.authed(s.require(rbac.AdminParamsManage, s.reauthPost(http.HandlerFunc(s.templateSave)))))
}

func (s *Server) templatesList(w http.ResponseWriter, r *http.Request) {
	s.renderTemplates(w, r, http.StatusOK, templatesData{Notice: noticeFromQuery(r)})
}

func (s *Server) renderTemplates(w http.ResponseWriter, r *http.Request, status int, d templatesData) {
	var err error
	if d.Items, err = s.d.Settings.Templates(r.Context(), false); err != nil {
		s.internal(w, r, err)
		return
	}
	if d.Failed.ID == 0 {
		d.New = d.Failed
	}
	for i, t := range d.Items {
		if t.ID == d.Failed.ID {
			d.Items[i].Name, d.Items[i].Stages, d.Items[i].Active = d.Failed.Name, d.Failed.Stages, d.Failed.Active
		}
	}
	s.render(w, r, status, "admin_templates", "template.title", d)
}

func (s *Server) templateSave(w http.ResponseWriter, r *http.Request) {
	t := settings.Template{Name: strings.TrimSpace(r.PostFormValue("name")), Stages: settings.ParseStages(r.PostFormValue("stages")),
		Active: r.PostFormValue("active") == "1", Version: formVersion(r)}
	if v := r.PostFormValue("id"); v != "" {
		id, ok := parseID(v)
		if !ok {
			s.renderError(w, r, http.StatusBadRequest, "badrequest")
			return
		}
		t.ID = id
	}
	err := s.d.Settings.SaveTemplate(r.Context(), settingsActor(r), t)
	if err == nil {
		http.Redirect(w, r, templatesPath+"?m=saved", http.StatusSeeOther)
		return
	}
	for target, n := range map[error]struct {
		key    string
		status int
	}{settings.ErrInvalid: {"template.err.invalid", http.StatusBadRequest}, settings.ErrDuplicate: {"template.err.duplicate", http.StatusConflict},
		settings.ErrChanged: {"template.err.changed", http.StatusConflict}} {
		if errors.Is(err, target) {
			s.renderTemplates(w, r, n.status, templatesData{Notice: &notice{"error", n.key}, Failed: t})
			return
		}
	}
	if errors.Is(err, settings.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	s.internal(w, r, err)
}

// templateForm é o que o formulário de um modelo recebe.
type templateForm struct {
	CSRF string
	T    settings.Template
}

func newTemplateForm(csrf string, t settings.Template) templateForm { return templateForm{csrf, t} }
