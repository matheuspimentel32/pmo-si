package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/rbac"
)

// rootWriter grava o evento da requisição do root com o resultado real (D1.1; F11): espera o código da
// resposta e grava antes de qualquer byte sair. Sem registro, a pessoa recebe erro, e não a página.
type rootWriter struct {
	http.ResponseWriter
	s       *Server
	r       *http.Request
	sent    bool
	dropped bool   // o registro falhou: o resto da resposta é descartado
	result  string // resultado que o código da resposta não mostra (ex.: desvio para confirmar a senha)
	reason  string
}

// markRoot anota o resultado real quando a resposta é um desvio, que sozinho pareceria sucesso (14.3).
// Fora de uma requisição do root, não faz nada.
func markRoot(w http.ResponseWriter, result, reason string) {
	if rw, ok := w.(*rootWriter); ok {
		rw.result, rw.reason = result, reason
	}
}

// rootEventTime limita a gravação, que não depende de a pessoa continuar com a tela aberta.
const rootEventTime = 5 * time.Second

// resultOf lê o resultado no código da resposta. Alteração que o servidor não aceitou, por regra, situação ou
// dado inválido, é recusa (14.3); falha fica para o que não existe, erro interno e leitura com endereço errado.
func resultOf(method string, status int) string {
	switch {
	case status == http.StatusForbidden || status == http.StatusUnauthorized || status == http.StatusConflict:
		return audit.Denied
	case method == http.MethodPost && (status == http.StatusBadRequest || status == http.StatusRequestEntityTooLarge ||
		status == http.StatusServiceUnavailable): // 503: arquivo não aceito porque o antivírus não respondeu
		return audit.Denied
	case status >= http.StatusBadRequest:
		return audit.Failure
	}
	return audit.Success
}

func (w *rootWriter) record(status int) error {
	w.sent = true
	ctx, cancel := context.WithTimeout(context.WithoutCancel(w.r.Context()), rootEventTime)
	defer cancel()
	from := audit.FromContext(ctx) // já limpo e com tamanho limitado: endereço enorme não impede o registro
	detail := map[string]string{"method": from.Method, "path": from.Path}
	for key, id := range affected(w.r) {
		detail[key] = id
	}
	result := resultOf(w.r.Method, status)
	if w.result != "" && status < http.StatusInternalServerError {
		result, detail["reason"] = w.result, w.reason
	}
	return w.s.d.Audit.Record(ctx, audit.Event{ActorID: audit.ID(rbac.FromContext(ctx).UserID), BreakGlass: true,
		Type: audit.BreakGlassUse, Result: result, Detail: detail})
}

// affectedItems diz o que cada número do endereço identifica, pela parte fixa da rota que vem antes dele.
var affectedItems = []struct{ route, param, key string }{
	{"/projetos/{id}", "id", "project_id"},
	{"/aprovacoes/{id}", "id", "project_id"},
	{"/admin/usuarios/{id}", "id", "user_id"},
	{"/admin/grupos/{id}", "id", "group_id"},
	{"/projetos/{id}/etapas/{item}", "item", "stage_id"},
	{"/projetos/{id}/atividades/{item}", "item", "activity_id"},
	{"/projetos/{id}/atividades/{item}/dependencias/{dep}", "dep", "dependency_id"},
	{"/projetos/{id}/evidencias/{item}", "item", "evidence_id"},
	{"/projetos/{id}/comentarios/{item}", "item", "comment_id"},
	{"/projetos/{id}/pedidos/{item}", "item", "request_id"},
}

// affected devolve o projeto e o item da requisição, como campos próprios do registro.
func affected(r *http.Request) map[string]string {
	_, route, _ := strings.Cut(r.Pattern, " ")
	out := map[string]string{}
	for _, a := range affectedItems {
		if route != a.route && !strings.HasPrefix(route, a.route+"/") {
			continue
		}
		if id, ok := parseID(r.PathValue(a.param)); ok {
			out[a.key] = strconv.FormatInt(id, 10)
		}
	}
	return out
}

func (w *rootWriter) WriteHeader(status int) {
	if w.dropped {
		return
	}
	if !w.sent {
		if err := w.record(status); err != nil {
			w.dropped = true
			for _, h := range []string{"Location", "Content-Disposition", "Content-Length"} {
				w.Header().Del(h)
			}
			w.s.internal(w.ResponseWriter, w.r, err)
			return
		}
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *rootWriter) Write(b []byte) (int, error) {
	if !w.sent {
		w.WriteHeader(http.StatusOK)
	}
	if w.dropped {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap deixa o http.ResponseController ajustar os prazos de envio de arquivo.
func (w *rootWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// serveRoot atende a requisição do root e garante um evento, mesmo se a tela não escrever nada ou quebrar.
func (s *Server) serveRoot(w http.ResponseWriter, r *http.Request, next http.Handler) {
	rw := &rootWriter{ResponseWriter: w, s: s, r: r}
	defer func() {
		v := recover()
		if v != nil && !rw.sent {
			_ = rw.record(http.StatusInternalServerError) // a falha de gravação já vai para o log
		}
		if v != nil {
			panic(v)
		}
	}()
	next.ServeHTTP(rw, r)
	if !rw.sent {
		rw.WriteHeader(http.StatusOK)
	}
}

// rootVisit devolve a requisição com a identidade do root quando há sessão dele válida; nil para as demais pessoas.
// Serve às rotas abertas, que não exigem login.
func (s *Server) rootVisit(r *http.Request) (*http.Request, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || !auth.ValidTokenFormat(c.Value) {
		return nil, nil
	}
	sess, found, err := s.d.Sessions.Get(r.Context(), auth.HashToken(c.Value))
	if err != nil || !found || sess.Check(s.d.Now()) != nil {
		return nil, err
	}
	u, found, err := s.d.Users.ByID(r.Context(), sess.UserID)
	if err != nil || !found || !u.Active || !u.BreakGlass {
		return nil, err
	}
	p := &rbac.Principal{UserID: u.ID, DisplayName: u.DisplayName, BreakGlass: true}
	return r.WithContext(rbac.WithPrincipal(r.Context(), p)), nil
}

// open atende uma rota sem login e registra a visita quando quem chama é o root (14.3). A tela não muda.
func (s *Server) open(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		visit, err := s.rootVisit(r)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		if visit == nil {
			next(w, r)
			return
		}
		s.serveRoot(w, visit, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { next(w, r) }))
	}
}
