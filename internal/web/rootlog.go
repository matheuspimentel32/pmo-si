package web

import (
	"context"
	"net/http"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/rbac"
)

// rootWriter grava o evento da requisição do root com o resultado real (D1.1; F11): espera o código da
// resposta e grava antes de qualquer byte sair. Sem registro, a pessoa recebe erro, e não a página.
type rootWriter struct {
	http.ResponseWriter
	s       *Server
	r       *http.Request
	sent    bool
	dropped bool // o registro falhou: o resto da resposta é descartado
}

// rootEventTime limita a gravação, que não depende de a pessoa continuar com a tela aberta.
const rootEventTime = 5 * time.Second

func resultOf(status int) string {
	switch {
	case status == http.StatusForbidden || status == http.StatusUnauthorized:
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
	return w.s.d.Audit.Record(ctx, audit.Event{ActorID: audit.ID(rbac.FromContext(ctx).UserID), BreakGlass: true,
		Type: audit.BreakGlassUse, Result: resultOf(status),
		Detail: map[string]string{"method": w.r.Method, "path": w.r.URL.Path}})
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
