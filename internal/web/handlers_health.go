package web

import (
	"context"
	"net/http"
	"time"
)

// Verificação de saúde (7.3) para o balanceador ou o monitoramento. Sem login: responde só se o
// sistema atende e se o banco responde, sem versão, nomes nem detalhes do erro.

const (
	healthPath    = "/health"
	healthTimeout = 2 * time.Second
)

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), healthTimeout)
	defer cancel()
	status, body := http.StatusOK, "ok\n"
	if s.d.Ping != nil {
		if err := s.d.Ping(ctx); err != nil {
			s.d.Logger.Error("health_failed", "error", err.Error())
			status, body = http.StatusServiceUnavailable, "unavailable\n"
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}
