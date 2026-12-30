package web

import (
	"errors"
	"net/http"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/rbac"
)

// passwordPath é a troca da senha do root e dos usuários locais: obrigatória quando é provisória (5.2, F9) e livre
// depois (8.6).
const passwordPath = "/trocar-senha"

// passwordData: Current pede a senha atual (troca voluntária); Local muda os textos e pede também o código.
type passwordData struct {
	Notice  *notice
	Current bool
	Local   bool
}

// ownsPassword diz se a senha da pessoa é do PMO SI.
func ownsPassword(p *rbac.Principal) bool { return p.BreakGlass || p.Local }

func (s *Server) passwordForm(w http.ResponseWriter, r *http.Request) {
	if !ownsPassword(principal(r)) {
		http.Redirect(w, r, mePath, http.StatusSeeOther) // explica onde a pessoa troca a senha
		return
	}
	s.renderPassword(w, r, http.StatusOK, nil)
}

// renderPassword mostra a tela. Com senha provisória, sem menu: nenhuma outra aba funciona antes da troca.
func (s *Server) renderPassword(w http.ResponseWriter, r *http.Request, status int, n *notice) {
	p := principal(r)
	must := p.MustChange
	title := "password.title.own"
	switch {
	case p.Local:
		title = "password.title.local"
	case must:
		title = "password.title"
	}
	pg := s.page(r, title, passwordData{Notice: n, Current: !must, Local: p.Local})
	if must {
		pg.P, pg.Menu = nil, nil
	}
	s.r.Render(w, status, "password", pg)
}

// passwordRefusal é a mensagem de cada recusa; nil quando o erro não é recusa.
func passwordRefusal(err error, local bool) *notice {
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		if local {
			return &notice{"error", "password.wrong_current.local"}
		}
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
	if !ownsPassword(p) {
		http.Redirect(w, r, mePath, http.StatusSeeOther)
		return
	}
	password := r.PostFormValue("password")
	if password != r.PostFormValue("confirm") {
		s.renderPassword(w, r, http.StatusBadRequest, &notice{"error", "password.mismatch"})
		return
	}
	err := s.d.Auth.ChangePassword(r.Context(), p.UserID, r.PostFormValue("current"), r.PostFormValue("code"), password)
	if n := passwordRefusal(err, p.Local); n != nil {
		s.renderPassword(w, r, http.StatusBadRequest, n)
		return
	}
	if errors.Is(err, auth.ErrChangeRefused) {
		markRoot(w, audit.Denied, "changed_meanwhile")
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if err == nil {
		// A troca encerrou todas as sessões da conta. Depois da senha provisória, o usuário local ainda cadastra o MFA.
		err = s.startSession(w, r, p.UserID, p.Local && p.MustChange)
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
