package web

import (
	"net/http"
	"strconv"
	"time"

	"pmo-si/internal/project"
)

// Exportação de um projeto com todas as informações (6.4, plano F6): página para imprimir ou salvar
// em PDF e CSV. O arquivo da evidência não vai junto; vão o nome, o tamanho e o SHA-256.

type exportStage struct {
	Name       string
	Activities []exportActivity
	RemovedAt  *time.Time // só no dossiê
}

type exportActivity struct {
	project.Activity
	Late     bool
	Deps     []project.Dependency
	Evidence []project.Evidence
}

type exportData struct {
	Project     project.Project
	Details     project.Details
	Health      project.Health
	Stages      []exportStage
	Total, Done int
	History     []project.HistoryEntry
	Comments    []project.Comment
	Access      []project.AccessEntry
	Requests    []project.Request // só no dossiê
	At          time.Time
	By          string
}

func (s *Server) loadExport(r *http.Request, p project.Project) (exportData, error) {
	ctx, d := r.Context(), exportData{Project: p, At: s.d.Now(), By: principal(r).DisplayName}
	var err error
	if d.Details, err = s.d.Projects.Details(ctx, p.ID); err != nil {
		return d, err
	}
	healths, err := s.d.Projects.Healths(ctx, []project.Project{p})
	if err != nil {
		return d, err
	}
	d.Health = healths[p.ID]
	plan, err := s.d.Projects.Plan(ctx, p.ID)
	if err != nil {
		return d, err
	}
	deps, err := s.d.Projects.Dependencies(ctx, projectActor(r), p.ID)
	if err != nil {
		return d, err
	}
	evs, err := s.d.Projects.Evidences(ctx, p.ID)
	if err != nil {
		return d, err
	}
	if d.History, err = s.d.Projects.History(ctx, projectActor(r), p.ID); err != nil {
		return d, err
	}
	if d.Comments, err = s.d.Projects.Comments(ctx, p.ID, 0); err != nil {
		return d, err
	}
	if d.Access, err = s.d.Projects.Access(ctx, p.ID); err != nil {
		return d, err
	}
	d.Total, d.Done = plan.Count()
	d.Stages = exportStages(plan, deps, evs, project.IsActive(p.Status), project.Today(s.d.Now()))
	return d, nil
}

// exportStages junta a cada atividade as dependências e as evidências dela.
func exportStages(plan project.Plan, deps map[int64][]project.Dependency, evs map[int64][]project.Evidence, running bool, today time.Time) []exportStage {
	var out []exportStage
	for _, st := range plan {
		es := exportStage{Name: st.Name, RemovedAt: st.RemovedAt}
		for _, a := range st.Activities {
			es.Activities = append(es.Activities, exportActivity{a, running && a.Late(today), deps[a.ID], evs[a.ID]})
		}
		out = append(out, es)
	}
	return out
}

// export carrega o projeto e registra a exportação. Sem registro, nada é entregue.
func (s *Server) export(w http.ResponseWriter, r *http.Request, format string) (exportData, bool) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return exportData{}, false
	}
	d, err := s.loadExport(r, p)
	if err == nil {
		err = s.recordExport(r, p.ID, "projeto", format)
	}
	if err != nil {
		s.internal(w, r, err)
		return d, false
	}
	return d, true
}

func (s *Server) projectExport(w http.ResponseWriter, r *http.Request) {
	if d, ok := s.export(w, r, "html"); ok {
		s.render(w, r, http.StatusOK, "project_export", "export.title", d)
	}
}

func (s *Server) projectExportCSV(w http.ResponseWriter, r *http.Request) {
	d, ok := s.export(w, r, "csv")
	if !ok {
		return
	}
	lang := PickLang(r)
	body, err := encodeCSV(lang, exportRows(func(k string) string { return s.r.dicts.T(lang, k) }, lang, d))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	attachment(w, "text/csv; charset=utf-8", "pmo-si-projeto-"+strconv.FormatInt(d.Project.ID, 10)+"-"+project.Today(s.d.Now()).Format(time.DateOnly)+".csv")
	_, _ = w.Write(body)
}

// exportRows escreve uma informação por linha: seção, item, campo e valor.
func exportRows(t func(string) string, lang string, d exportData) [][]string {
	rows := [][]string{{t("export.section"), t("export.item"), t("export.field"), t("export.value")}}
	add := func(section, item, field, value string) {
		if value != "" {
			rows = append(rows, []string{t(section), safeCell(item), t(field), safeCell(value)})
		}
	}
	p := d.Project
	const info = "export.project"
	add(info, "", "project.title_field", p.Title)
	add(info, "", "list.status", t("status."+p.Status))
	if p.Archived {
		add(info, "", "project.archived", t("report.yes"))
	}
	add(info, "", "project.objective", p.Objective)
	add(info, "", "project.requester", p.RequesterName)
	add(info, "", "project.owner", p.OwnerName)
	add(info, "", "project.approver", p.ApproverName)
	add(info, "", "project.due", formatDate(lang, p.Due))
	if p.Baseline != nil {
		add(info, "", "project.baseline", formatDate(lang, *p.Baseline))
		add(info, "", "report.slip_days", strconv.Itoa(p.Slip()))
	}
	add(info, "", "reference.key", p.Reference)
	add(info, "", "access.visibility", t("access.value."+visibilityKey(p.Restricted)))
	for _, e := range d.Access {
		add("access.title", e.Name, "access.level", t("access.value."+e.Level))
	}
	if d.Health.Level != "" {
		add(info, "", "health.title", t("health."+d.Health.Level))
		for _, why := range d.Health.Reasons {
			v := t("health.reason." + why.Key)
			if why.Count > 0 {
				v += ": " + strconv.Itoa(why.Count)
			}
			add(info, "", "export.reason", v)
		}
		if d.Health.HasPlan {
			add(info, "", "health.done", strconv.Itoa(d.Health.Done)+"%")
			add(info, "", "health.planned", strconv.Itoa(d.Health.Planned)+"%")
		}
	}
	add(info, "", "plan.done", strconv.Itoa(d.Done)+"/"+strconv.Itoa(d.Total))
	add(info, "", "export.at", formatDateTime(lang, d.At))
	for _, f := range newRiskFields(p.Risk, nil) {
		add("risk.title", "", "risk."+f.Question, riskText(t, f.Answer))
	}
	for _, f := range newDetailFields(d.Details, nil) {
		add("details.title", "", "details."+f.Section, detailText(t, f.Detail))
	}
	for _, st := range d.Stages {
		add("activity.stage", st.Name, "report.activities_count", strconv.Itoa(len(st.Activities)))
		for _, a := range st.Activities {
			exportActivityRows(t, lang, st.Name, a, add)
		}
	}
	for _, c := range d.Comments {
		text := c.Body
		if c.RemovedAt != nil {
			text = t("comments.removed")
		}
		add("comments.title", formatDateTime(lang, c.At)+" · "+c.Author, "comments.one", text)
	}
	for _, h := range d.History {
		item := formatDateTime(lang, h.At) + " · " + h.ActorName
		add("project.history", item, "history."+h.Action, historyText(t, lang, h))
		for _, c := range h.Texts {
			add("project.history", item, "history.before", t(textField(c.Field))+": "+detailText(t, project.Detail{Text: c.Old, NA: c.OldNA}))
			add("project.history", item, "history.after", t(textField(c.Field))+": "+detailText(t, project.Detail{Text: c.New, NA: c.NewNA}))
		}
	}
	return rows
}

func exportActivityRows(t func(string) string, lang, stage string, a exportActivity, add func(section, item, field, value string)) {
	put := func(field, value string) { add("report.activity", a.Title, field, value) }
	put("activity.stage", stage)
	put("project.owner", a.AssigneeName)
	put("activity.due", formatDate(lang, a.Due))
	put("list.status", t("activity.status."+a.Status))
	if a.Late {
		put("activity.late", t("report.yes"))
	}
	put("activity.weight", strconv.Itoa(a.Weight))
	put("reference.key", a.Reference)
	for _, dep := range a.Deps {
		if dep.Hidden {
			put("deps.waiting_for", t("access.value.hidden")+" · "+t("deps.state."+dep.State))
			continue
		}
		put("deps.waiting_for", dep.Target+" · "+t("deps.ball")+": "+dep.Ball+" · "+t("deps.state."+dep.State))
	}
	for _, e := range a.Evidence {
		by := e.By + " · " + formatDateTime(lang, e.At)
		if e.Comment != "" {
			put("evidence.title", e.Comment+" · "+by)
		}
		if e.FileName != "" {
			put("evidence.file", e.FileName+" · "+strconv.Itoa(e.KB())+" KB · SHA-256 "+e.SHA256+" · "+by)
			put("evidence.scan", scanText(t, e))
		}
	}
}

// visibilityKey é o final da chave do dicionário da visibilidade.
func visibilityKey(restricted bool) string {
	if restricted {
		return "restricted"
	}
	return "open"
}

// detailText escreve a resposta de uma seção: o texto, "Não se aplica" ou "Não informado".
func detailText(t func(string) string, d project.Detail) string {
	switch {
	case d.NA:
		return t("details.na")
	case d.Text == "":
		return t("details.empty")
	}
	return d.Text
}

// riskText escreve a resposta de uma pergunta de risco.
func riskText(t func(string) string, answer string) string {
	if answer == "" {
		return t("details.empty")
	}
	return t("risk.answer." + answer)
}

// textField é a chave do nome de um campo de texto do histórico.
func textField(f string) string {
	switch f {
	case "title":
		return "project.title_field"
	case "objective":
		return "project.objective"
	}
	return "details." + f
}

// historyText junta o que mudou numa linha do histórico.
func historyText(t func(string) string, lang string, h project.HistoryEntry) string {
	out := ""
	put := func(s string) {
		if s != "" {
			if out != "" {
				out += " · "
			}
			out += s
		}
	}
	put(h.Item)
	if h.From != "" && h.To != "" && h.From != h.To {
		put(t("status."+h.From) + " → " + t("status."+h.To))
	}
	if h.ItemTo != "" {
		put(t("activity.status."+h.ItemFrom) + " → " + t("activity.status."+h.ItemTo))
	}
	if !h.DueTo.IsZero() {
		v := formatDate(lang, h.DueTo)
		if !h.DueFrom.IsZero() {
			v = formatDate(lang, h.DueFrom) + " → " + v
		}
		put(v)
	}
	for _, c := range h.Changes {
		from, v := c.From, c.To
		if c.Coded {
			v = t("access.value." + v)
			if from != "" {
				from = t("access.value." + from)
			}
		}
		if from != "" {
			v = from + " → " + v
		}
		put(t("history.field."+c.Field) + ": " + v)
	}
	if h.OpenAtDone != "" {
		put(t("plan.open") + ": " + h.OpenAtDone)
	}
	if h.Substitute {
		put(t("history.as_substitute"))
	}
	if h.BreakGlass {
		put(t("history.break_glass"))
	}
	if h.Reason != "" {
		put(t("history.reason") + ": " + h.Reason)
	}
	if out == "" {
		out = "—"
	}
	return out
}
