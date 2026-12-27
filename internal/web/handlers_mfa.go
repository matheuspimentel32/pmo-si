package web

import (
	"errors"
	"net/http"

	"pmo-si/internal/auth"
	"pmo-si/internal/mfa"
	"pmo-si/internal/qr"
)

// Segundo fator dos usuários locais (F9). As duas telas só abrem enquanto faltam para concluir o acesso.
const (
	codePath   = "/codigo"
	enrollPath = "/autenticador"
)

type codeData struct{ Notice *notice }

type enrollData struct {
	Notice *notice
	QR     qr.Code
	Key    string // a mesma chave do QR code, para digitar
}

// renderStep mostra uma etapa do acesso, sem menu: nenhuma outra tela funciona antes dela.
func (s *Server) renderStep(w http.ResponseWriter, r *http.Request, status int, name, titleKey string, data any) {
	pg := s.page(r, titleKey, data)
	pg.P, pg.Menu = nil, nil
	s.r.Render(w, status, name, pg)
}

// onStep leva ao início quem já passou da etapa.
func onStep(w http.ResponseWriter, r *http.Request, path string) bool {
	if principal(r).Step == path {
		return true
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
	return false
}

func (s *Server) codeForm(w http.ResponseWriter, r *http.Request) {
	if onStep(w, r, codePath) {
		s.renderStep(w, r, http.StatusOK, "mfa_code", "mfa.code.title", codeData{})
	}
}

func (s *Server) codeSubmit(w http.ResponseWriter, r *http.Request) {
	if !onStep(w, r, codePath) {
		return
	}
	id := principal(r).UserID
	err := s.d.Auth.VerifyCode(r.Context(), id, r.PostFormValue("code"))
	if errors.Is(err, auth.ErrInvalidCredentials) {
		s.renderStep(w, r, http.StatusUnauthorized, "mfa_code", "mfa.code.title", codeData{&notice{"error", "mfa.code.error"}})
		return
	}
	s.finishStep(w, r, id, err)
}

// finishStep abre a sessão completa, com ID novo.
func (s *Server) finishStep(w http.ResponseWriter, r *http.Request, id int64, err error) {
	if err == nil {
		err = s.startSession(w, r, id, false)
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) enrollForm(w http.ResponseWriter, r *http.Request) {
	if onStep(w, r, enrollPath) {
		s.renderEnroll(w, r, http.StatusOK, nil)
	}
}

func (s *Server) renderEnroll(w http.ResponseWriter, r *http.Request, status int, n *notice) {
	id := principal(r).UserID
	secret, err := s.d.Auth.StartEnrollment(r.Context(), id)
	if errors.Is(err, auth.ErrChangeRefused) { // concluído em outra tela
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	var code qr.Code
	if err == nil {
		var u auth.UserRecord
		if u, _, err = s.d.Users.ByID(r.Context(), id); err == nil {
			code, err = qr.Encode(mfa.URI(u.Email, secret))
		}
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.renderStep(w, r, status, "mfa_enroll", "mfa.enroll.title", enrollData{n, code, mfa.Key(secret)})
}

func (s *Server) enrollSubmit(w http.ResponseWriter, r *http.Request) {
	if !onStep(w, r, enrollPath) {
		return
	}
	id := principal(r).UserID
	err := s.d.Auth.ConfirmEnrollment(r.Context(), id, r.PostFormValue("code"))
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		s.renderEnroll(w, r, http.StatusUnauthorized, &notice{"error", "mfa.enroll.error"})
	case errors.Is(err, auth.ErrChangeRefused):
		http.Redirect(w, r, enrollPath, http.StatusSeeOther)
	default:
		s.finishStep(w, r, id, err)
	}
}
