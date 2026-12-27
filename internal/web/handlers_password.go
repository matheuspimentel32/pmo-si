package web

import (
	"errors"
	"net/http"

	"pmo-si/internal/auth"
)

// passwordPath é a troca da senha do root: obrigatória quando é provisória (5.2) e livre depois (8.6).
const passwordPath = "/trocar-senha"

// passwordData: Current pede a senha atual (troca voluntária).
type passwordData struct {
	Notice  *notice
	Current bool
}

// mustChangeAllowed são os únicos caminhos do root enquanto a senha for provisória.
func mustChangeAllowed(path string) bool { return path == passwordPath || path == "/logout" }

func (s *Server) passwordForm(w http.ResponseWriter, r *http.Request) {
	if !principal(r).BreakGlass {
		http.Redirect(w, r, mePath, http.StatusSeeOther) // explica onde a pessoa troca a senha
		return
	}
	s.renderPassword(w, r, http.StatusOK, nil)
}

// renderPassword mostra a tela. Com senha provisória, sem menu: nenhuma outra aba funciona antes da troca.
func (s *Server) renderPassword(w http.ResponseWriter, r *http.Request, status int, n *notice) {
	must := principal(r).MustChange
	title := "password.title.own"
	if must {
		title = "password.title"
	}
	pg := s.page(r, title, passwordData{Notice: n, Current: !must})
	if must {
		pg.P, pg.Menu = nil, nil
	}
	s.r.Render(w, status, "password", pg)
}

// passwordRefusal é a mensagem de cada recusa; nil quando o erro não é recusa.
func passwordRefusal(err error) *notice {
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		return &notice{"error", "password.wrong_current"}
	case errors.Is(err, auth.ErrWeakRootPassword):
		return &notice{"error", "password.weak"}
	case errors.Is(err, auth.ErrSamePassword):
		return &notice{"error", "password.same"}
	}
	return nil
}

func (s *Server) passwordSubmit(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if !p.BreakGlass {
		http.Redirect(w, r, mePath, http.StatusSeeOther)
		return
	}
	password := r.PostFormValue("password")
	if password != r.PostFormValue("confirm") {
		s.renderPassword(w, r, http.StatusBadRequest, &notice{"error", "password.mismatch"})
		return
	}
	err := s.d.Auth.ChangeRootPassword(r.Context(), p.UserID, r.PostFormValue("current"), password)
	if n := passwordRefusal(err); n != nil {
		s.renderPassword(w, r, http.StatusBadRequest, n)
		return
	}
	if errors.Is(err, auth.ErrChangeRefused) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if err == nil {
		err = s.startSession(w, r, p.UserID) // a troca encerrou todas as sessões do root
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	next := mePath + "?m=password"
	if p.MustChange {
		next = "/"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}
