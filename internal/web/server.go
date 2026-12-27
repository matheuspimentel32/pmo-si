// Package web serve as telas HTML, com sessão, CSRF e RBAC no servidor.
package web

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/oidc"
	"pmo-si/internal/rbac"
)

//go:embed static
var staticFS embed.FS

const (
	sessionCookie = "__Host-pmo_session"
	preCookie     = "__Host-pmo_pre" // CSRF dos formulários antes do login
	maxBody       = 64 << 10
)

// Users é o que a web precisa de usuários.
type Users interface {
	ByID(ctx context.Context, id int64) (auth.UserRecord, bool, error)
	BySubject(ctx context.Context, subject string) (auth.UserRecord, bool, error)
}

// Sessions é o armazenamento de sessões.
type Sessions interface {
	Create(ctx context.Context, s auth.Session) error
	Get(ctx context.Context, idHash []byte) (auth.Session, bool, error)
	Touch(ctx context.Context, idHash []byte, now time.Time) error
	MarkReauth(ctx context.Context, idHash []byte, now time.Time) error
	EnterTV(ctx context.Context, idHash []byte, now time.Time) error
	Delete(ctx context.Context, idHash []byte) error
}

// Perms resolve permissões e as listas de grupos.
type Perms interface {
	Permissions(ctx context.Context, userID int64, breakGlass bool) (rbac.Set, error)
	UserGroupRoles(ctx context.Context, userID int64) ([]rbac.GroupRoles, error)
	AllGroupRoles(ctx context.Context) ([]rbac.GroupRoles, error)
	RolePermissions(ctx context.Context) ([]rbac.RolePerms, error)
}

// Deps reúne as dependências do servidor.
type Deps struct {
	Provider auth.Provider
	SSO      SSO // Entra ID (5.1); nil = PMO_AUTH_MODE=simulated
	Auth     *auth.Authenticator
	Users    Users
	Sessions Sessions
	Perms    Perms
	Audit    audit.Recorder
	Identity Identity                    // edição de usuários e grupos (1.1b); nil desliga as telas
	Projects Projects                    // cadastro e aprovação (1.2); nil deixa as abas "em construção"
	Notify   Notify                      // alertas simulados (2.3); nil desliga as telas
	Overview Overview                    // indicadores da Administração (8.1); nil = zeros
	Settings Settings                    // parâmetros do sistema (2.1); nil desliga a tela
	Ping     func(context.Context) error // banco, para o /health (7.3); nil = não confere
	Logger   *slog.Logger
	Now      func() time.Time
}

// Server é o handler HTTP da aplicação.
type Server struct {
	d   Deps
	r   *Renderer
	mux *http.ServeMux

	sealer oidc.Sealer // assina o cookie da tentativa de SSO
}

// New monta o servidor e as rotas.
func New(d Deps) (*Server, error) {
	dicts, err := LoadDicts()
	if err != nil {
		return nil, err
	}
	rend, err := NewRenderer(dicts)
	if err != nil {
		return nil, err
	}
	if d.Now == nil {
		d.Now = func() time.Time { return time.Now().UTC() }
	}
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	sealer, err := oidc.NewSealer()
	if err != nil {
		return nil, err
	}
	s := &Server{d: d, r: rend, mux: http.NewServeMux(), sealer: sealer}
	s.routes()
	return s, nil
}

func (s *Server) routes() {
	static, _ := fs.Sub(staticFS, "static")
	files := noListing(http.FileServerFS(static))
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", files))
	s.mux.Handle("GET /favicon.svg", files)

	s.mux.HandleFunc("GET "+healthPath, s.health)
	s.mux.HandleFunc("GET /login", s.loginForm)
	s.mux.HandleFunc("POST /login", s.loginSubmit)
	s.ssoRoutes()
	s.mux.HandleFunc("GET /lang", s.switchLang)

	s.mux.Handle("POST /logout", s.authed(http.HandlerFunc(s.logout)))
	s.mux.Handle("GET "+passwordPath, s.authed(http.HandlerFunc(s.passwordForm)))
	s.mux.Handle("POST "+passwordPath, s.authed(http.HandlerFunc(s.passwordSubmit)))
	s.mux.Handle("GET /reauth", s.authed(http.HandlerFunc(s.reauthForm)))
	s.mux.Handle("POST /reauth", s.authed(http.HandlerFunc(s.reauthSubmit)))
	s.mux.Handle("GET /{$}", s.authed(http.HandlerFunc(s.home)))
	s.mux.Handle("GET /meu-acesso", s.authed(http.HandlerFunc(s.myAccess)))
	s.adminRoutes()
	s.identityRoutes()
	s.projectRoutes()
	s.paramsRoutes()
	s.notifyRoutes()

	s.mux.Handle("GET /meus-itens", s.authed(http.HandlerFunc(s.myItems)))

	s.mux.HandleFunc("/", s.notFound)
}

// noListing recusa pasta: sem isso, /static/ mostraria a lista de arquivos.
func noListing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) construction(path, key string, perm rbac.Permission) {
	var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.render(w, r, http.StatusOK, "construction", key, nil)
	})
	if perm != "" {
		h = s.require(perm, h)
	}
	s.mux.Handle("GET "+path, s.authed(h))
}

func (s *Server) require(perm rbac.Permission, next http.Handler) http.Handler {
	forbidden := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.renderError(w, r, http.StatusForbidden, "forbidden")
	})
	return rbac.Require(s.d.Audit, perm, forbidden, next)
}

// ServeHTTP aplica cabeçalhos de segurança e limite de corpo em tudo.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Strict-Transport-Security", "max-age=31536000") // o navegador só considera quando a página veio por HTTPS
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	if !strings.HasPrefix(r.URL.Path, "/static/") && r.URL.Path != "/favicon.svg" {
		h.Set("Cache-Control", "no-store")
	}
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, bodyLimit(r.URL.Path))
	}
	s.mux.ServeHTTP(w, r)
}

// page monta os dados comuns de toda tela.
func (s *Server) page(r *http.Request, titleKey string, data any) Page {
	lang := PickLang(r)
	p := rbac.FromContext(r.Context())
	pg := Page{Lang: lang, Title: s.r.dicts.T(lang, titleKey), Path: r.URL.Path, P: p, Menu: visibleMenu(p, r.URL.Path), Data: data}
	if sess := sessionFrom(r.Context()); sess != nil {
		pg.CSRF = auth.EncodeCSRF(sess.CSRF)
	}
	return pg
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, name, titleKey string, data any) {
	s.r.Render(w, status, name, s.page(r, titleKey, data))
}

type errorData struct{ Kind string }

func (s *Server) renderError(w http.ResponseWriter, r *http.Request, status int, kind string) {
	s.render(w, r, status, "error", "error."+kind+".title", errorData{Kind: kind})
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.renderError(w, r, http.StatusNotFound, "notfound")
}

func (s *Server) internal(w http.ResponseWriter, r *http.Request, err error) {
	s.d.Logger.Error("request_failed", "path", r.URL.Path, "error", err.Error())
	s.renderError(w, r, http.StatusInternalServerError, "internal")
}

// safeNext aceita só caminho local, para não virar redirecionamento aberto. Caracteres de controle
// são recusados: o navegador apaga tabulações, e "/<tab>/site" viraria "//site".
func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") ||
		strings.ContainsFunc(next, func(c rune) bool { return c == '\\' || unicode.IsControl(c) }) || len(next) > 200 {
		return "/"
	}
	return next
}

func (s *Server) switchLang(w http.ResponseWriter, r *http.Request) {
	to := r.URL.Query().Get("to")
	if validLang(to) {
		http.SetCookie(w, &http.Cookie{Name: langCookie, Value: to, Path: "/", MaxAge: 365 * 24 * 3600,
			HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	}
	http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
}
