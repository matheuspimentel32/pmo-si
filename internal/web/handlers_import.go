package web

import (
	"net/http"
	"strings"

	"pmo-si/internal/project"
)

// Importação de projeto por CSV (6.5, plano F6).

const importPath = "/projetos/importar"

type importData struct {
	Notice *notice
	Errors []project.ImportError
	Limit  bool            // há mais erros do que os mostrados
	Im     *project.Import // conferido e sem erros: pronto para confirmar
	CSV    string          // devolvido na confirmação e conferido de novo
	Tasks  int
}

func (s *Server) importForm(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "project_import", "import.title", importData{})
}

func (s *Server) importSample(w http.ResponseWriter, r *http.Request) {
	lang := PickLang(r)
	body, err := encodeCSV(lang, project.ImportSample(lang == LangEN, s.d.Now()))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	attachment(w, "text/csv; charset=utf-8", s.r.dicts.T(lang, "import.sample_file"))
	_, _ = w.Write(body)
}

// projectImport confere o arquivo (action=check) ou grava o que já foi conferido (action=save).
func (s *Server) projectImport(w http.ResponseWriter, r *http.Request) {
	switch r.PostFormValue("action") {
	case "check":
		s.importCheck(w, r)
	case "save":
		s.importSave(w, r)
	default:
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
	}
}

func (s *Server) importErrors(w http.ResponseWriter, r *http.Request, errs []project.ImportError) {
	s.render(w, r, http.StatusBadRequest, "project_import", "import.title",
		importData{Errors: errs, Limit: len(errs) >= 50, Notice: &notice{"error", "import.err.found"}})
}

func (s *Server) importCheck(w http.ResponseWriter, r *http.Request) {
	f, err := formFile(r, "file")
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if f == nil {
		s.render(w, r, http.StatusBadRequest, "project_import", "import.title", importData{Notice: &notice{"error", "import.err.file"}})
		return
	}
	im, errs, err := s.d.Projects.PreviewImport(r.Context(), projectActor(r), f.Content)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if len(errs) > 0 {
		s.importErrors(w, r, errs)
		return
	}
	s.render(w, r, http.StatusOK, "project_import", "import.check_title",
		importData{Im: &im, CSV: strings.TrimPrefix(string(f.Content), "\ufeff"), Tasks: im.Count()})
}

func (s *Server) importSave(w http.ResponseWriter, r *http.Request) {
	id, errs, err := s.d.Projects.ImportProject(r.Context(), projectActor(r), []byte(r.PostFormValue("csv")))
	if err != nil {
		_, n, status, known := ruleError(err)
		if !known {
			s.internal(w, r, err)
			return
		}
		s.render(w, r, status, "project_import", "import.title", importData{Notice: &n})
		return
	}
	if len(errs) > 0 { // alguém mudou de papel entre a conferência e a confirmação
		s.importErrors(w, r, errs)
		return
	}
	http.Redirect(w, r, projectPath(id)+"?m=imported", http.StatusSeeOther)
}
