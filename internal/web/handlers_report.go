package web

import (
	"bytes"
	"encoding/csv"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"pmo-si/internal/audit"
	"pmo-si/internal/project"
)

// Relatórios em CSV (funcionalidade 3.3, plano F3.1).

// safeCell impede que a planilha execute o texto como fórmula (CSV injection).
func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r\n", rune(s[0])) {
		return "'" + s
	}
	return s
}

// encodeCSV escreve o arquivo no formato que o Excel abre no idioma da pessoa (D3 = A).
func encodeCSV(lang string, rows [][]string) ([]byte, error) {
	buf := bytes.NewBufferString("\ufeff") // BOM: o Excel reconhece os acentos
	w := csv.NewWriter(buf)
	w.UseCRLF = true
	if lang != LangEN {
		w.Comma = ';'
	}
	err := w.WriteAll(rows)
	return buf.Bytes(), err
}

// sendCSV entrega um relatório de projetos e registra o download.
func (s *Server) sendCSV(w http.ResponseWriter, r *http.Request, report string, header []string, rows [][]string, limited bool) {
	s.writeCSV(w, r, report, header, rows, limited, audit.Event{Type: audit.ReportExport,
		Detail: map[string]string{"report": report, "rows": strconv.Itoa(len(rows))}})
}

// writeCSV grava o evento e só então entrega o arquivo. Sem registro, não há arquivo (S7).
func (s *Server) writeCSV(w http.ResponseWriter, r *http.Request, report string, header []string, rows [][]string, limited bool, e audit.Event) {
	lang := PickLang(r)
	out := [][]string{make([]string, len(header))}
	for i, key := range header {
		out[0][i] = s.r.dicts.T(lang, key)
	}
	out = append(out, rows...)
	if limited {
		last := make([]string, len(header))
		last[0] = s.r.dicts.T(lang, "report.limited")
		out = append(out, last)
	}
	body, err := encodeCSV(lang, out)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	p := principal(r)
	e.ActorID, e.BreakGlass, e.Result = audit.ID(p.UserID), p.BreakGlass, audit.Success
	if err := s.d.Audit.Record(r.Context(), e); err != nil {
		s.internal(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="pmo-si-`+report+`-`+project.Today(s.d.Now()).Format("2006-01-02")+`.csv"`)
	_, _ = w.Write(body)
}

func (s *Server) projectsCSV(w http.ResponseWriter, r *http.Request) {
	d, err := s.projectListData(r, r.URL.Query().Get("archived") == "1")
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if d.Invalid {
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	lang := PickLang(r)
	var rows [][]string
	for _, p := range d.Items {
		health, baseline, slip := "", "", ""
		if p.Health.Level != "" {
			health = s.r.dicts.T(lang, "health."+p.Health.Level)
		}
		if p.Baseline != nil {
			baseline, slip = formatDate(lang, *p.Baseline), strconv.Itoa(p.Slip())
		}
		visibility := s.r.dicts.T(lang, "access.value."+visibilityKey(p.Restricted))
		rows = append(rows, []string{safeCell(p.Title), s.r.dicts.T(lang, "status."+p.Status), health,
			safeCell(p.RequesterName), safeCell(p.OwnerName), safeCell(p.ApproverName), formatDate(lang, p.Due), baseline, slip, p.Reference, visibility})
	}
	s.sendCSV(w, r, "projetos", []string{"project.title_field", "list.status", "health.title", "project.requester", "project.owner",
		"project.approver", "project.due", "project.baseline", "report.slip_days", "reference.key", "access.visibility"}, rows, d.Limit)
}

func (s *Server) activitiesCSV(w http.ResponseWriter, r *http.Request) {
	items, err := s.d.Projects.ActivityReport(r.Context(), projectActor(r))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	lang, today := PickLang(r), project.Today(s.d.Now())
	var rows [][]string
	for _, a := range items {
		late := ""
		if a.Late(today) {
			late = s.r.dicts.T(lang, "report.yes")
		}
		rows = append(rows, []string{safeCell(a.ProjectTitle), s.r.dicts.T(lang, "status."+a.ProjectStatus), safeCell(a.Title),
			safeCell(a.AssigneeName), formatDate(lang, a.Due), s.r.dicts.T(lang, "activity.status."+a.Status), late, strconv.Itoa(a.Weight), a.Reference})
	}
	s.sendCSV(w, r, "atividades", []string{"report.project", "report.project_status", "report.activity", "project.owner",
		"activity.due", "list.status", "activity.late", "activity.weight", "reference.key"}, rows, len(items) >= project.MaxReport)
}

// csvLink é o endereço do relatório com os mesmos filtros da lista.
func csvLink(d projectListData) string {
	q := url.Values{}
	if d.Archived {
		q.Set("archived", "1")
	}
	if d.Text != "" {
		q.Set("q", d.Text)
	}
	if d.Status != "" {
		q.Set("status", d.Status)
	}
	if d.Health != "" {
		q.Set("health", d.Health)
	}
	if d.OwnerID != 0 {
		q.Set("owner", strconv.FormatInt(d.OwnerID, 10))
	}
	if len(q) == 0 {
		return "/relatorios/projetos.csv"
	}
	return "/relatorios/projetos.csv?" + q.Encode()
}
