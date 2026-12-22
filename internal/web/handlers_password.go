package web

import (
	"errors"
	"net/http"

	"pmo-si/internal/auth"
)

// passwordPath é a troca obrigatória da senha provisória do root (5.2).
const passwordPath = "/trocar-senha"

type passwordData struct{ Notice *notice }

// mustChangeAllowed são os únicos caminhos do root enquanto a senha for provisória.
func mustChangeAllowed(path string) bool { return path == passwordPath || path == "/logout" }

func (s *Server) passwordForm(w http.ResponseWriter, r *http.Request) {
	if !principal(r).MustChange {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.renderPassword(w, r, http.StatusOK, nil)
}

// renderPassword mostra a tela sem menu: nenhuma outra aba funciona antes da troca.
func (s *Server) renderPassword(w http.ResponseWriter, r *http.Request, status int, n *notice) {
	pg := s.page(r, "password.title", passwordData{n})
	pg.P, pg.Menu = nil, nil
	s.r.Render(w, status, "password", pg)
}

func (s *Server) passwordSubmit(w http.ResponseWriter, r *http.Request) {
	password := r.PostFormValue("password")
	if principal(r).MustChange && password != r.PostFormValue("confirm") {
		s.renderPassword(w, r, http.StatusBadRequest, &notice{"error", "password.mismatch"})
		return
	}
	id := principal(r).UserID
	err := s.d.Auth.ChangeRootPassword(r.Context(), id, password)
	switch {
	case errors.Is(err, auth.ErrWeakRootPassword):
		s.renderPassword(w, r, http.StatusBadRequest, &notice{"error", "password.weak"})
		return
	case errors.Is(err, auth.ErrSamePassword):
		s.renderPassword(w, r, http.StatusBadRequest, &notice{"error", "password.same"})
		return
	case errors.Is(err, auth.ErrChangeNotRequired):
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if err == nil {
		err = s.startSession(w, r, id) // a troca encerrou todas as sessões do root
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
