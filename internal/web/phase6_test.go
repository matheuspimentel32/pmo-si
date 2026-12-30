package web

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/project"
)

// --- armazenamento falso (Fase 6) ---

func (m *memProjects) Details(context.Context, int64) (project.Details, error) { return m.details, nil }
func (m *memProjects) Edit(_ context.Context, a project.Actor, id int64, seen string, in project.EditInput, reason string) error {
	return m.record(projCall{Op: "edit", Actor: a, ID: id, Arg: seen + "|" + in.Title + "|" + in.Details["scope"].Text + "|" + reason})
}
func (m *memProjects) Evidences(context.Context, int64) (map[int64][]project.Evidence, error) {
	if m.evidence != nil {
		return map[int64][]project.Evidence{22: m.evidence}, nil
	}
	return map[int64][]project.Evidence{22: sampleEvidence()}, nil
}
func (m *memProjects) EvidenceFile(_ context.Context, a project.Actor, pid, id int64) (project.Evidence, []byte, error) {
	if id != 7 {
		return project.Evidence{}, nil, project.ErrNotFound
	}
	if m.evidence != nil && !m.evidence[0].Downloadable() {
		return project.Evidence{}, nil, project.ErrEvidenceBlocked
	}
	return sampleEvidence()[0], []byte("%PDF-1.7"), m.record(projCall{Op: "download", Actor: a, ID: pid})
}
func (m *memProjects) PreviewImport(_ context.Context, a project.Actor, data []byte) (project.Import, []project.ImportError, error) {
	im, errs := project.ParseImport(data, time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC))
	return im, errs, nil
}
func (m *memProjects) ImportProject(_ context.Context, a project.Actor, data []byte) (int64, []project.ImportError, error) {
	return 42, nil, m.record(projCall{Op: "import", Actor: a, Arg: string(data)})
}

func sampleEvidence() []project.Evidence {
	return []project.Evidence{{ID: 7, ActivityID: 22, Comment: "Feito <b>", FileName: "laudo á.pdf", Kind: "pdf", Size: 1500, SHA256: "abc123", By: "Ana Prado", Scan: "clean"}}
}

func sampleEdits() []project.HistoryEntry {
	return append(sampleHistory(), project.HistoryEntry{Action: "edit", ActorName: "Carla Nunes", Reason: "Ajuste",
		Texts: []project.TextChange{{Field: "scope", Old: "Antigo <i>", NewNA: true}, {Field: "title", Old: "=1+1", New: "Novo"}}})
}

// upload envia um formulário multipart, com arquivo opcional.
func upload(t *testing.T, c *http.Client, u string, fields map[string]string, name string, content []byte) (*http.Response, string) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for k, v := range fields {
		_ = w.WriteField(k, v)
	}
	if name != "" {
		f, _ := w.CreateFormFile("file", name)
		_, _ = f.Write(content)
	}
	_ = w.Close()
	resp, err := c.Post(u, w.FormDataContentType(), &b)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out bytes.Buffer
	_, _ = out.ReadFrom(resp.Body)
	return resp, out.String()
}

func TestPencilAndEditScreen(t *testing.T) {
	e, c, tok := planEnv(t, "carla.nunes@example.com")
	base := e.srv.URL + "/projetos/5"
	if _, body := get(t, c, base); !strings.Contains(body, `class="button" href="/projetos/5/editar"`) {
		t.Error("responsável não vê o lápis")
	}
	_, body := get(t, c, base+"/editar")
	wantAll(t, body, `action="/projetos/5/dados"`, `action="/projetos/5/pedidos/prazo"`, `action="/projetos/5/referencia"`, `name="detail_architecture"`, `name="na_risks"`)
	tag := (project.EditInput{Title: "Revisão de acessos <b>", Objective: "Revisar\nacessos"}).Tag()
	if !strings.Contains(body, `value="`+tag+`"`) {
		t.Error("tela sem a marca do conteúdo visto")
	}
	f := url.Values{"csrf": {tok}, "seen": {tag}, "title": {"Novo"}, "objective": {"Obj"}, "detail_scope": {"Tudo"}, "reason": {"Ajuste"}}
	resp, _ := post(t, c, base+"/dados", f)
	if call, _ := e.proj.last(); resp.Header.Get("Location") != "/projetos/5?m=edited" || call.Arg != tag+"|Novo|Tudo|Ajuste" {
		t.Errorf("%d %+v", resp.StatusCode, call)
	}
	for err, want := range map[error]int{project.ErrTextChanged: 409, project.ErrNotManager: 403, project.ErrNoChange: 400, project.ErrStatus: 409} {
		e.proj.nextErr = err
		if resp, body := post(t, c, base+"/dados", f); resp.StatusCode != want || !strings.Contains(body, `role="status"`) {
			t.Errorf("%v: %d", err, resp.StatusCode)
		}
	}
	_, n := e.proj.last()
	f.Set("na_scope", "1")
	resp, body = post(t, c, base+"/dados", f)
	if _, now := e.proj.last(); resp.StatusCode != 400 || now != n || !strings.Contains(body, "não os dois") || !strings.Contains(body, ">Tudo</textarea>") {
		t.Errorf("texto e não se aplica: %d", resp.StatusCode)
	}
	// Leitor: sem lápis, e a rota recusa.
	e, c, tok = planEnv(t, "fabio.lins@example.com")
	if _, body := get(t, c, e.srv.URL+"/projetos/5"); strings.Contains(body, "/projetos/5/editar") {
		t.Error("leitor vê o lápis")
	}
	if resp, _ := post(t, c, e.srv.URL+"/projetos/5/dados", url.Values{"csrf": {tok}, "title": {"X"}}); resp.StatusCode != 403 {
		t.Errorf("leitor edita: %d", resp.StatusCode)
	}
}

func TestDecideOnProjectPage(t *testing.T) {
	e, c, tok := planEnv(t, "ana.prado@example.com")
	e.proj.status = project.StatusPending
	_, body := get(t, c, e.srv.URL+"/projetos/5")
	wantAll(t, body, `id="decisao"`, `value="approve"`, `name="from" value="ficha"`)
	f := url.Values{"csrf": {tok}, "from": {"ficha"}, "decision": {"approve"}, "reason": {""}}
	if resp, body := post(t, c, e.srv.URL+"/aprovacoes/5", f); resp.StatusCode != 400 || !strings.Contains(body, `id="decisao"`) {
		t.Errorf("sem motivo volta à ficha: %d", resp.StatusCode)
	}
	f.Set("reason", "De acordo")
	if resp, _ := post(t, c, e.srv.URL+"/aprovacoes/5", f); resp.Header.Get("Location") != "/projetos/5?m=approve" {
		t.Errorf("%d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	e, c, _ = planEnv(t, "carla.nunes@example.com")
	e.proj.status = project.StatusPending
	if _, body := get(t, c, e.srv.URL+"/projetos/5"); strings.Contains(body, `id="decisao"`) {
		t.Error("quem cadastrou não decide")
	}
}

func TestDraftPlanAndDetails(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	_, body := get(t, c, e.srv.URL+"/projetos/5")
	wantAll(t, body, `action="/projetos/5/etapas"`, `href="/projetos/5/atividades/nova?etapa=11"`, "Não informado")
	if strings.Contains(body, "/atividades/22/dependencias") {
		t.Error("dependência só depois da aprovação")
	}
	resp, _ := post(t, c, e.srv.URL+"/projetos/novo", projectForm(tok, "plan"))
	if call, _ := e.proj.last(); resp.Header.Get("Location") != "/projetos/42?m=draft#etapas" || call.Submit || !call.In.Details["risks"].NA {
		t.Errorf("%s %+v", resp.Header.Get("Location"), call)
	}
	f := projectForm(tok, "submit")
	f.Del("na_backup")
	_, n := e.proj.last()
	resp, body = post(t, c, e.srv.URL+"/projetos/novo", f)
	if _, now := e.proj.last(); resp.StatusCode != 400 || now != n || !strings.Contains(body, "Faltam detalhes") {
		t.Errorf("enviar com detalhe faltando: %d", resp.StatusCode)
	}
	f.Set("action", "draft")
	if resp, _ := post(t, c, e.srv.URL+"/projetos/novo", f); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("rascunho incompleto deveria salvar: %d", resp.StatusCode)
	}
}

func TestEvidenceUploadAndDownload(t *testing.T) {
	e, c, tok := planEnv(t, "ana.prado@example.com")
	path := e.srv.URL + "/projetos/5/atividades/21/status"
	f := map[string]string{"csrf": tok, "status": "done", "version": "7", "note": "Feito"}
	pdf := []byte("%PDF-1.7 conteúdo")
	resp, _ := upload(t, c, path, f, "laudo.pdf", pdf)
	if resp.StatusCode != http.StatusSeeOther || e.proj.file == nil || e.proj.file.Name != "laudo.pdf" || !bytes.Equal(e.proj.file.Content, pdf) {
		t.Fatalf("envio: %d %+v", resp.StatusCode, e.proj.file)
	}
	if resp, _ := upload(t, c, path, f, "", nil); resp.StatusCode != http.StatusSeeOther || e.proj.file != nil {
		t.Errorf("sem arquivo: %d", resp.StatusCode)
	}
	for err, msg := range map[error]string{project.ErrEvidence: "escreva um comentário ou anexe", project.ErrEvidenceFile: "Arquivo recusado"} {
		e.proj.nextErr = err
		if resp, body := upload(t, c, path, f, "", nil); resp.StatusCode != 400 || !strings.Contains(body, msg) {
			t.Errorf("%v: %d", err, resp.StatusCode)
		}
	}
	_, n := e.proj.last()
	resp, body := upload(t, c, path, f, "grande.pdf", make([]byte, maxEvidenceBody+1))
	if _, now := e.proj.last(); resp.StatusCode != http.StatusRequestEntityTooLarge || now != n || !strings.Contains(body, "10 MB") {
		t.Errorf("grande demais: %d", resp.StatusCode)
	}
	f["csrf"] = "errado"
	if resp, _ := upload(t, c, path, f, "laudo.pdf", pdf); resp.StatusCode != 403 {
		t.Errorf("CSRF: %d", resp.StatusCode)
	}
	_, body = get(t, c, e.srv.URL+"/projetos/5")
	wantAll(t, body, `href="/projetos/5/evidencias/7"`, "Feito &lt;b&gt;", "(2 KB)")
	resp, err := c.Get(e.srv.URL + "/projetos/5/evidencias/7")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if h := resp.Header; !strings.HasPrefix(h.Get("Content-Disposition"), "attachment;") || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Type") != "application/pdf" {
		t.Errorf("cabeçalhos: %v", h)
	}
	if code, _ := get(t, c, e.srv.URL+"/projetos/5/evidencias/8"); code != 404 {
		t.Errorf("evidência de outro projeto: %d", code)
	}
}

func TestBodyLimit(t *testing.T) {
	for path, want := range map[string]int64{"/login": maxBody, "/admin/x/status": maxBody, "/projetos/5/acao": maxBody, "/projetos/novo": maxTextBody,
		"/projetos/5/dados": maxTextBody, "/projetos/5/atividades/1/status": maxEvidenceBody, importPath: maxImportBody} {
		if got := bodyLimit(path); got != want {
			t.Errorf("%s: %d", path, got)
		}
	}
}

func TestExport(t *testing.T) {
	e, c, _ := planEnv(t, "fabio.lins@example.com") // quem vê o projeto pode exportar
	code, body := get(t, c, e.srv.URL+"/projetos/5/exportar")
	if code != 200 {
		t.Fatal(code)
	}
	wantAll(t, body, "Listar &lt;b&gt;contas", "Arquitetura", "SHA-256 abc123", "Exportado em", `href="/projetos/5/exportar.csv"`)
	d, _ := LoadDicts()
	rend, err := NewRenderer(d)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	rend.Render(rec, 200, "project_export", Page{Lang: LangPT, Data: exportData{Project: sampleProject(project.StatusInProgress), History: sampleEdits()}})
	wantAll(t, rec.Body.String(), `<details class="changes" open>`, "Antigo &lt;i&gt;")
	if !e.audit.has("report.export") {
		t.Error("exportação sem evento")
	}
	code, body = get(t, c, e.srv.URL+"/projetos/5/exportar.csv")
	if code != 200 {
		t.Fatal(code)
	}
	wantAll(t, body, "Seção;Item;Campo;Valor", "Continuidade de negócios;Não informado", "laudo á.pdf", "Fornecedor atrasou", "Peso;3")
	rows := exportRows(func(k string) string { return d.T(LangPT, k) }, LangPT, exportData{Project: sampleProject(project.StatusInProgress), History: sampleEdits()})
	all := ""
	for _, r := range rows {
		all += strings.Join(r, "|") + "\n"
	}
	wantAll(t, all, "Antes|Escopo e entregas: Antigo <i>", "Depois|Escopo e entregas: Não se aplica", "Antes|Título: =1+1")
}

func TestImportScreens(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	u := e.srv.URL + importPath
	if code, body := get(t, c, u); code != 200 || !strings.Contains(body, "Baixar o modelo") {
		t.Fatal(code)
	}
	code, sample := get(t, c, u+"/modelo.csv")
	if code != 200 || !strings.Contains(sample, "tipo;nome;descricao") {
		t.Fatalf("modelo: %d", code)
	}
	resp, body := upload(t, c, u, map[string]string{"csrf": tok, "action": "check"}, "p.csv", []byte(sample))
	if resp.StatusCode != 200 || !strings.Contains(body, "Arquivo sem erros") || !strings.Contains(body, `value="save"`) {
		t.Fatalf("conferência: %d", resp.StatusCode)
	}
	if _, n := e.proj.last(); n != 0 {
		t.Error("conferir não grava")
	}
	resp, body = upload(t, c, u, map[string]string{"csrf": tok, "action": "check"}, "p.csv", []byte("tipo;nome\n"))
	if resp.StatusCode != 400 || !strings.Contains(body, "O cabeçalho não confere") {
		t.Errorf("com erro: %d", resp.StatusCode)
	}
	if resp, _ := upload(t, c, u, map[string]string{"csrf": tok, "action": "check"}, "", nil); resp.StatusCode != 400 {
		t.Errorf("sem arquivo: %d", resp.StatusCode)
	}
	resp, _ = upload(t, c, u, map[string]string{"csrf": tok, "action": "save", "csv": "abc"}, "", nil)
	if call, _ := e.proj.last(); resp.Header.Get("Location") != "/projetos/42?m=imported" || call.Op != "import" || call.Arg != "abc" {
		t.Errorf("gravar: %d %+v", resp.StatusCode, call)
	}
	c2 := e.client(t)
	tok2 := e.login(t, c2, "fabio.lins@example.com")
	if resp, _ := upload(t, c2, u, map[string]string{"csrf": tok2, "action": "save", "csv": "abc"}, "", nil); resp.StatusCode != 403 {
		t.Errorf("sem permissão: %d", resp.StatusCode)
	}
}
