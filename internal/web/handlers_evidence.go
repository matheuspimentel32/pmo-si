package web

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"pmo-si/internal/project"
)

// Limites de corpo por tela e evidência de atividade (6.3, plano F6).

const (
	maxTextBody     = 600 << 10 // detalhes: 11 textos de 4000 caracteres
	maxEvidenceBody = project.MaxEvidence + 256<<10
	maxImportBody   = 2*project.MaxImport + 64<<10
	uploadTime      = 3 * time.Minute
)

// bodyLimit é o tamanho máximo do corpo pelo caminho. Fora das telas com texto longo ou arquivo, 64 KB.
func bodyLimit(path string) int64 {
	if !strings.HasPrefix(path, "/projetos/") {
		return maxBody
	}
	switch {
	case path == importPath:
		return maxImportBody
	case strings.HasSuffix(path, "/status"):
		return maxEvidenceBody
	case path == "/projetos/novo", strings.HasSuffix(path, "/editar"), strings.HasSuffix(path, "/dados"):
		return maxTextBody
	}
	return maxBody
}

// readForm lê o corpo do POST de quem já tem sessão. Corpo grande demais devolve false.
func readForm(w http.ResponseWriter, r *http.Request) bool {
	if bodyLimit(r.URL.Path) > maxTextBody { // arquivo numa rede lenta passa dos 30 s do servidor
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Now().Add(uploadTime))
		_ = rc.SetWriteDeadline(time.Now().Add(uploadTime + 30*time.Second))
	}
	var tooBig *http.MaxBytesError
	if errors.As(r.ParseForm(), &tooBig) {
		return false
	}
	return !errors.As(r.ParseMultipartForm(maxEvidenceBody), &tooBig)
}

// formFile lê um arquivo do formulário; nil quando nenhum foi escolhido.
func formFile(r *http.Request, field string) (*project.File, error) {
	f, h, err := r.FormFile(field)
	if errors.Is(err, http.ErrMissingFile) || errors.Is(err, http.ErrNotMultipart) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	return &project.File{Name: h.Filename, Content: b}, err
}

// attachment prepara a resposta de um arquivo: sempre download, nunca aberto na página.
func attachment(w http.ResponseWriter, contentType, name string) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
}

// evidenceView é uma evidência na ficha (com link, se o arquivo estiver limpo) ou na exportação (com o SHA-256).
type evidenceView struct {
	ProjectID int64
	E         project.Evidence
	Link      bool
	Print     bool
}

func newEvidenceView(projectID int64, e project.Evidence) evidenceView {
	return evidenceView{ProjectID: projectID, E: e, Link: e.Downloadable()}
}
func newEvidencePrint(e project.Evidence) evidenceView { return evidenceView{E: e, Print: true} }

func (s *Server) evidenceDownload(w http.ResponseWriter, r *http.Request) {
	p, ok := s.loadProject(w, r)
	if !ok {
		return
	}
	item, ok := itemID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	e, content, err := s.d.Projects.EvidenceFile(r.Context(), projectActor(r), p.ID, item)
	if errors.Is(err, project.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if errors.Is(err, project.ErrEvidenceBlocked) { // 14.5: só arquivo limpo sai daqui
		s.renderProjectView(w, r, http.StatusConflict, p, projectViewData{Notice: &notice{"error", "evidence.err.blocked"}})
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(uploadTime))
	attachment(w, "application/"+e.Kind, e.FileName)
	w.Header().Set("Content-Length", strconv.Itoa(len(content)))
	_, _ = w.Write(content)
}
