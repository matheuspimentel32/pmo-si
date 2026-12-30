package web

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/pdf"
	"pmo-si/internal/project"
)

// Dossiê do projeto para auditoria (14.4): um PDF com tudo o que a exportação já lê, mais os pedidos de prazo e
// de aceite e os itens removidos. Os arquivos de evidência aparecem na lista, sem o conteúdo.

// loadDossier lê a exportação e acrescenta o que só o dossiê mostra.
func (s *Server) loadDossier(r *http.Request, p project.Project) (exportData, error) {
	d, err := s.loadExport(r, p)
	if err != nil {
		return d, err
	}
	ctx, viewer := r.Context(), projectActor(r)
	if d.Requests, err = s.d.Projects.Requests(ctx, viewer, p.ID); err != nil {
		return d, err
	}
	plan, err := s.d.Projects.FullPlan(ctx, p.ID)
	if err != nil {
		return d, err
	}
	deps, err := s.d.Projects.FullDependencies(ctx, viewer, p.ID)
	if err != nil {
		return d, err
	}
	evs, err := s.d.Projects.Evidences(ctx, p.ID)
	if err != nil {
		return d, err
	}
	d.Stages = exportStages(plan, deps, evs, project.IsActive(p.Status), project.Today(s.d.Now()))
	return d, nil
}

// projectDossier gera o arquivo, registra na trilha e só então entrega. Quem não pode abrir o projeto recebe 404.
func (s *Server) projectDossier(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return
	}
	d, err := s.loadDossier(r, p)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	lang := PickLang(r)
	file, err := dossierDoc(func(k string) string { return s.r.dicts.T(lang, k) }, lang, d).Bytes()
	if err == nil {
		err = s.recordExport(r, p.ID, "dossie", "pdf")
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	attachment(w, "application/pdf", "pmo-si-dossie-"+strconv.FormatInt(p.ID, 10)+"-"+project.Today(s.d.Now()).Format(time.DateOnly)+".pdf")
	w.Header().Set("Content-Length", strconv.Itoa(len(file)))
	_, _ = w.Write(file)
}

// recordExport registra quem levou os dados do projeto e em que formato.
func (s *Server) recordExport(r *http.Request, projectID int64, report, format string) error {
	p := principal(r)
	return s.d.Audit.Record(r.Context(), audit.Event{ActorID: audit.ID(p.UserID), BreakGlass: p.BreakGlass, Type: audit.ReportExport,
		Result: audit.Success, Detail: map[string]string{"report": report, "format": format, "project_id": strconv.FormatInt(projectID, 10)}})
}

// dossier escreve os blocos do documento no idioma de quem gera.
type dossier struct {
	t      func(string) string
	lang   string
	d      exportData
	blocks []pdf.Block
}

func dossierDoc(t func(string) string, lang string, data exportData) pdf.Doc {
	d := &dossier{t: t, lang: lang, d: data}
	for _, part := range []struct {
		title string
		write func()
	}{
		{"dossier.identification", d.identification}, {"risk.title", d.risk}, {"details.title", d.details},
		{"dossier.approvals", d.approvals}, {"dossier.dues", d.dues}, {"dossier.changes", d.changes}, {"plan.title", d.phases},
		{"dossier.evidence", d.evidence}, {"comments.title", d.comments}, {"request.accept_title", d.acceptance}, {"dossier.history", d.history},
	} {
		d.add(pdf.Section, "", strconv.Itoa(d.sections()+1)+". "+t(part.title))
		before := len(d.blocks)
		part.write()
		if len(d.blocks) == before {
			d.add(pdf.Text, "", t("dossier.none"))
		}
	}
	return pdf.Doc{Title: t("dossier.title") + ": " + data.Project.Title, Created: data.At, Blocks: d.blocks,
		Footer: fmt.Sprintf(t("dossier.footer"), data.Project.ID, formatDateTime(lang, data.At), data.By),
		Page:   func(page, total int) string { return fmt.Sprintf(t("dossier.page"), page, total) }}
}

func (d *dossier) sections() int {
	n := 0
	for _, b := range d.blocks {
		if b.Kind == pdf.Section {
			n++
		}
	}
	return n
}

func (d *dossier) add(k pdf.Kind, label, text string) {
	d.blocks = append(d.blocks, pdf.Block{Kind: k, Label: label, Text: text})
}

func (d *dossier) item(text string) { d.add(pdf.Item, "", text) }

// field escreve um campo preenchido; vazio não aparece.
func (d *dossier) field(key, value string) {
	if value != "" {
		d.add(pdf.Field, d.t(key), value)
	}
}

func (d *dossier) when(at time.Time) string { return formatDateTime(d.lang, at) }

// person marca a conta de emergência, como na tela.
func (d *dossier) person(name string, root bool) string {
	if root {
		return name + " · " + d.t("history.break_glass")
	}
	return name
}

// removed identifica o item que saiu do plano e continua no histórico.
func (d *dossier) removed(name string, at *time.Time) string {
	if at == nil {
		return name
	}
	return name + " [" + d.t("dossier.removed") + " " + d.when(*at) + "]"
}

func (d *dossier) identification() {
	p := d.d.Project
	d.field("project.title_field", p.Title)
	d.field("events.d.project_id", strconv.FormatInt(p.ID, 10))
	d.field("project.objective", p.Objective)
	d.field("project.requester", p.RequesterName)
	d.field("project.owner", p.OwnerName)
	d.field("project.approver", p.ApproverName)
	status := d.t("status." + p.Status)
	if p.Archived {
		status += " · " + d.t("project.archived")
	}
	d.field("list.status", status)
	d.field("access.visibility", d.t("access.value."+visibilityKey(p.Restricted)))
	for _, e := range d.d.Access {
		d.field("access.list", e.Name+" · "+d.t("access.value."+e.Level))
	}
	d.field("reference.key", p.Reference)
	d.field("dossier.created", d.when(p.CreatedAt))
}

func (d *dossier) risk() {
	for _, f := range newRiskFields(d.d.Project.Risk, nil) {
		d.field("risk."+f.Question, riskText(d.t, f.Answer))
	}
}

func (d *dossier) details() {
	for _, f := range newDetailFields(d.d.Details, nil) {
		d.field("details."+f.Section, detailText(d.t, f.Detail))
	}
}

// approvalActions são as linhas do histórico que contam a aprovação do projeto. Prazo e aceite têm seção própria.
var approvalActions = []string{project.ActSubmit, "withdraw", project.ActApprove, project.ActReject, project.ActReturn, project.ActCancel, "change_approver"}

func (d *dossier) approvals() {
	for _, h := range d.d.History {
		if slices.Contains(approvalActions, h.Action) {
			d.entry(h)
		}
	}
}

// entry escreve uma linha do histórico: o que, quem, quando e o mesmo texto da tela.
func (d *dossier) entry(h project.HistoryEntry) {
	d.item(d.t("history."+h.Action) + " · " + d.when(h.At))
	d.field("dossier.by", h.ActorName)
	if text := historyText(d.t, d.lang, h); text != "—" {
		d.add(pdf.Text, "", text)
	}
}

func (d *dossier) dues() {
	p := d.d.Project
	if p.Baseline != nil {
		d.field("project.baseline", formatDate(d.lang, *p.Baseline))
	}
	d.field("project.due", formatDate(d.lang, p.Due))
	if p.Baseline != nil {
		d.field("report.slip_days", strconv.Itoa(p.Slip()))
	}
	for _, h := range d.d.History {
		if h.Action == "change_due" { // de antes dos pedidos (14.1): valia na hora
			d.entry(h)
		}
	}
	d.requests(project.KindDue)
}

func (d *dossier) acceptance() {
	for _, h := range d.d.History {
		if h.Action == "complete" { // concluído antes de existir o aceite (14.2)
			d.entry(h)
		}
	}
	d.requests(project.KindAcceptance)
}

// requests escreve todos os pedidos do tipo, com a decisão.
func (d *dossier) requests(kind string) {
	for _, q := range d.d.Requests {
		if q.Kind != kind {
			continue
		}
		d.item(d.t("dossier.request."+kind) + " · " + d.when(q.At))
		d.field("request.by", d.person(q.Requester, q.RequesterRoot))
		if !q.DueTo.IsZero() {
			d.field("request.current_due", formatDate(d.lang, q.DueFrom))
			d.field("request.proposed_due", formatDate(d.lang, q.DueTo))
		}
		d.field("request.reason", q.Reason)
		if q.Open > 0 {
			d.field("plan.open", strconv.Itoa(q.Open))
		}
		d.field("request.named_person", q.Named)
		d.field("dossier.decision", d.t("dossier.decision."+kind+"."+q.Status))
		if q.DecidedAt == nil {
			continue
		}
		decider := d.person(q.Decider, q.DeciderRoot)
		if q.AsSubstitute {
			decider += " · " + d.t("history.as_substitute")
		}
		d.field("dossier.decided_by", decider)
		d.field("dossier.decided_at", d.when(*q.DecidedAt))
		d.field("history.reason", q.Decision)
	}
}

// change é um campo com o valor de antes e o de depois.
type change struct{ Field, Old, New string }

// changesOf separa cada campo de uma linha do histórico.
func (d *dossier) changesOf(h project.HistoryEntry) []change {
	var out []change
	if h.From != "" && h.To != "" && h.From != h.To {
		out = append(out, change{d.t("dossier.project_status"), d.t("status." + h.From), d.t("status." + h.To)})
	}
	if h.ItemFrom != "" && h.ItemTo != "" {
		out = append(out, change{d.t("dossier.activity_status"), d.t("activity.status." + h.ItemFrom), d.t("activity.status." + h.ItemTo)})
	}
	if !h.DueFrom.IsZero() && !h.DueTo.IsZero() {
		out = append(out, change{d.t("activity.due"), formatDate(d.lang, h.DueFrom), formatDate(d.lang, h.DueTo)})
	}
	for _, c := range h.Changes {
		if c.From == "" && !c.Coded { // valor inicial ou informação do pedido, não uma troca
			continue
		}
		from, to := c.From, c.To
		if c.Coded {
			to = d.t("access.value." + to)
			if from != "" {
				from = d.t("access.value." + from)
			}
		}
		out = append(out, change{d.t("history.field." + c.Field), from, to})
	}
	for _, c := range h.Texts {
		out = append(out, change{d.t(textField(c.Field)), detailText(d.t, project.Detail{Text: c.Old, NA: c.OldNA}),
			detailText(d.t, project.Detail{Text: c.New, NA: c.NewNA})})
	}
	return out
}

func (d *dossier) changes() {
	for _, h := range d.d.History {
		list := d.changesOf(h)
		if len(list) == 0 {
			continue
		}
		title := d.t("history."+h.Action) + " · " + d.when(h.At)
		if h.Item != "" {
			title = d.t("history."+h.Action) + ": " + h.Item + " · " + d.when(h.At)
		}
		d.item(title)
		d.field("dossier.by", d.person(h.ActorName, h.BreakGlass))
		for _, c := range list {
			d.add(pdf.Field, c.Field+" · "+d.t("history.before"), orDash(c.Old))
			d.add(pdf.Field, c.Field+" · "+d.t("history.after"), orDash(c.New))
		}
		d.field("history.reason", h.Reason)
	}
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func (d *dossier) phases() {
	reasons := map[int64][]project.HistoryEntry{}
	for _, h := range d.d.History {
		if h.ActivityID != 0 {
			reasons[h.ActivityID] = append(reasons[h.ActivityID], h)
		}
	}
	for _, st := range d.d.Stages {
		d.item(d.t("activity.stage") + ": " + d.removed(st.Name, st.RemovedAt))
		if len(st.Activities) == 0 {
			d.add(pdf.Text, "", d.t("stage.empty"))
		}
		for _, a := range st.Activities {
			d.activity(a, reasons[a.ID])
		}
	}
}

func (d *dossier) activity(a exportActivity, hist []project.HistoryEntry) {
	d.item(d.t("report.activity") + ": " + d.removed(a.Title, a.RemovedAt))
	d.field("project.owner", a.AssigneeName)
	d.field("activity.due", formatDate(d.lang, a.Due))
	status := d.t("activity.status." + a.Status)
	if a.Late && a.RemovedAt == nil {
		status += " · " + d.t("activity.late")
	}
	d.field("list.status", status)
	d.field("activity.weight", strconv.Itoa(a.Weight))
	d.field("reference.key", a.Reference)
	for _, dep := range a.Deps {
		text := d.t("access.value.hidden")
		if !dep.Hidden {
			text = dep.Target + " · " + d.t("deps.ball") + ": " + dep.Ball
		}
		text = d.removed(text+" · "+d.t("deps.state."+dep.State), dep.RemovedAt)
		if dep.Note != "" {
			text += " · " + d.t("dossier.note") + ": " + dep.Note
		}
		d.field("deps.waiting_for", text)
	}
	for _, h := range hist {
		why := h.Reason
		for _, c := range h.Changes {
			if c.Field == "dep_reason" {
				why += " · " + d.t("history.field.dep_reason") + ": " + c.To
			}
		}
		if why != "" {
			d.field("request.reason", d.t("history."+h.Action)+" · "+h.ActorName+" · "+d.when(h.At)+" · "+why)
		}
	}
}

func (d *dossier) evidence() {
	for _, st := range d.d.Stages {
		for _, a := range st.Activities {
			for _, e := range a.Evidence {
				if e.FileName == "" {
					d.item(d.t("dossier.comment_only"))
				} else {
					d.item(e.FileName)
				}
				d.field("report.activity", d.removed(a.Title, a.RemovedAt))
				d.field("dossier.attached_by", e.By)
				d.field("dossier.attached_at", d.when(e.At))
				d.field("comments.one", e.Comment)
				if e.FileName != "" {
					d.field("dossier.size", fmt.Sprintf("%d KB (%d bytes)", e.KB(), e.Size))
					d.field("dossier.sha256", e.SHA256)
					scan := scanText(d.t, e)
					if e.ScannedAt != nil {
						scan += " · " + d.when(*e.ScannedAt)
					}
					d.field("evidence.scan", scan)
				}
			}
		}
	}
}

func (d *dossier) comments() {
	for _, c := range d.d.Comments {
		d.item(d.person(c.Author, c.BreakGlass) + " · " + d.when(c.At))
		if c.RemovedAt != nil {
			d.add(pdf.Text, "", d.removed(d.t("comments.one"), c.RemovedAt))
			continue
		}
		d.add(pdf.Text, "", c.Body)
	}
}

func (d *dossier) history() {
	for _, h := range d.d.History {
		d.entry(h)
		for _, c := range h.Texts {
			d.add(pdf.Field, d.t(textField(c.Field))+" · "+d.t("history.before"), detailText(d.t, project.Detail{Text: c.Old, NA: c.OldNA}))
			d.add(pdf.Field, d.t(textField(c.Field))+" · "+d.t("history.after"), detailText(d.t, project.Detail{Text: c.New, NA: c.NewNA}))
		}
	}
}
