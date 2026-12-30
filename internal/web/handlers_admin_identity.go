package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/identity"
	"pmo-si/internal/oidc"
	"pmo-si/internal/rbac"
)

// Identity é o que a web precisa para editar usuários e grupos (funcionalidade 1.1b).
type Identity interface {
	ListUsers(ctx context.Context) ([]identity.User, error)
	GetUser(ctx context.Context, id int64) (identity.User, bool, error)
	CreateUser(ctx context.Context, a identity.Actor, in identity.UserInput) (int64, identity.Result, error)
	UpdateUser(ctx context.Context, a identity.Actor, id int64, in identity.UserInput) (identity.Result, error)
	SetActive(ctx context.Context, a identity.Actor, id int64, active bool) (identity.Result, error)
	DeleteUser(ctx context.Context, a identity.Actor, id int64) (identity.Result, error)
	Unlock(ctx context.Context, a identity.Actor, id int64) (identity.Result, error)
	CreateLocalUser(ctx context.Context, a identity.Actor, in identity.UserInput) (int64, identity.Provisional, identity.Result, error)
	ResetAccess(ctx context.Context, a identity.Actor, id int64) (identity.Provisional, identity.Result, error)
	LinkMicrosoft(ctx context.Context, a identity.Actor, id int64, objectID string) (identity.Result, error)
	ListGroups(ctx context.Context) ([]identity.Group, error)
	GetGroup(ctx context.Context, id int64) (identity.GroupDetail, bool, error)
	CreateGroup(ctx context.Context, a identity.Actor, in identity.GroupInput) (int64, identity.Result, error)
	UpdateGroup(ctx context.Context, a identity.Actor, id int64, in identity.GroupInput) (identity.Result, error)
	AddMember(ctx context.Context, a identity.Actor, groupID, userID int64) (identity.Result, error)
	RemoveMember(ctx context.Context, a identity.Actor, groupID, userID int64) (identity.Result, error)
	GrantRole(ctx context.Context, a identity.Actor, groupID int64, role string) (identity.Result, error)
	RevokeRole(ctx context.Context, a identity.Actor, groupID int64, role string) (identity.Result, error)
	GetSettings(ctx context.Context) (identity.Settings, error)
	SetSelfAssign(ctx context.Context, a identity.Actor, allow bool) (identity.Result, error)
}

// identityRoutes registra as telas. Toda rota exige admin.identity.manage e reautenticação recente.
func (s *Server) identityRoutes() {
	if s.d.Identity == nil {
		return
	}
	get := func(path string, h http.HandlerFunc) {
		s.mux.Handle("GET "+path, s.authed(s.require(rbac.AdminIdentityManage, s.RequireReauth(h))))
	}
	post := func(path string, h http.HandlerFunc) {
		s.mux.Handle("POST "+path, s.authed(s.require(rbac.AdminIdentityManage, s.reauthPost(h))))
	}
	get("/admin/usuarios", s.usersList)
	get("/admin/usuarios/novo", s.userNewForm)
	post("/admin/usuarios/novo", s.userCreate)
	get("/admin/usuarios/{id}", s.userEditForm)
	post("/admin/usuarios/{id}", s.userUpdate)
	post("/admin/usuarios/{id}/ativo", s.userSetActive)
	post("/admin/usuarios/{id}/desbloquear", s.userUnlock)
	post("/admin/usuarios/{id}/excluir", s.userDelete)
	post("/admin/usuarios/{id}/redefinir", s.userReset)
	post("/admin/usuarios/{id}/vincular", s.userLink)
	get("/admin/grupos", s.groupsList)
	get("/admin/grupos/novo", s.groupNewForm)
	post("/admin/grupos/novo", s.groupCreate)
	get("/admin/grupos/{id}", s.groupEditForm)
	post("/admin/grupos/{id}", s.groupUpdate)
	post("/admin/grupos/{id}/membros", s.groupMembers)
	post("/admin/grupos/{id}/papeis", s.groupRoles)
	get("/admin/identidade/config", s.settingsForm)
	post("/admin/identidade/config", s.settingsUpdate)
}

// reauthPost: num POST sem reautenticação recente, volta para a tela (GET) depois da senha.
// O formulário não é reenviado sozinho; a pessoa confirma de novo (S6: janela de 5 min).
func (s *Server) reauthPost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := sessionFrom(r.Context())
		if sess == nil || !sess.ReauthValid(s.d.Now()) {
			markRoot(w, audit.Denied, "reauth")
			http.Redirect(w, r, "/reauth?next="+backPath(r.URL.Path), http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// backPath tira o sufixo de ação para chegar à tela de origem.
func backPath(p string) string {
	for _, suf := range []string{"/ligar", "/ativo", "/desbloquear", "/excluir", "/redefinir", "/vincular", "/membros", "/papeis"} {
		if strings.HasSuffix(p, suf) {
			return strings.TrimSuffix(p, suf)
		}
	}
	return p
}

func actor(r *http.Request) identity.Actor {
	p := principal(r)
	return identity.Actor{ID: p.UserID, BreakGlass: p.BreakGlass}
}

// pathID lê o {id} da rota. Só aceita inteiro positivo.
func pathID(r *http.Request) (int64, bool) {
	return parseID(r.PathValue("id"))
}

func parseID(v string) (int64, bool) {
	id, err := strconv.ParseInt(v, 10, 64)
	return id, err == nil && id > 0
}

// --- avisos ------------------------------------------------------------------

// okNotices são as mensagens depois de um redirecionamento; a chave vem de lista fixa.
var okNotices = map[string]notice{
	"saved":    {"ok", "identity.ok.saved"},
	"sod":      {"warn", "identity.warn.admin_approver"},
	"nochange": {"ok", "identity.ok.nochange"},
	"deleted":  {"ok", "identity.ok.deleted"},
	"linked":   {"ok", "identity.ok.linked"},
	"unlocked": {"ok", "identity.ok.unlocked"},
}

func noticeFromQuery(r *http.Request) *notice {
	if n, ok := okNotices[r.URL.Query().Get("m")]; ok {
		return &n
	}
	return nil
}

func savedTarget(path string, res identity.Result) string {
	if len(res.AdminApprover) > 0 {
		return path + "?m=sod"
	}
	return path + "?m=saved"
}

// errNotice traduz o erro de gravação para aviso e status. ok = false para erro inesperado.
func errNotice(err error) (notice, int, bool) {
	switch {
	case errors.Is(err, identity.ErrBreakGlass):
		return notice{"error", "identity.err.break_glass"}, http.StatusForbidden, true
	case errors.Is(err, identity.ErrSelfLockout):
		return notice{"error", "identity.err.self_lockout"}, http.StatusConflict, true
	case errors.Is(err, identity.ErrLastAdmin):
		return notice{"error", "identity.err.last_admin"}, http.StatusConflict, true
	case errors.Is(err, identity.ErrSelfAssign):
		return notice{"error", "identity.err.self_assign"}, http.StatusForbidden, true
	case errors.Is(err, identity.ErrSelfUnlock):
		return notice{"error", "identity.err.self_unlock"}, http.StatusForbidden, true
	case errors.Is(err, identity.ErrOpenDuties):
		return notice{"error", "identity.err.open_duties"}, http.StatusConflict, true
	case errors.Is(err, identity.ErrDuplicate):
		return notice{"error", "identity.err.duplicate"}, http.StatusConflict, true
	case errors.Is(err, identity.ErrNotLocal):
		return notice{"error", "identity.err.not_local"}, http.StatusConflict, true
	case errors.Is(err, identity.ErrInvalid):
		return notice{"error", "identity.err.invalid"}, http.StatusBadRequest, true
	}
	return notice{}, 0, false
}

// --- usuários ------------------------------------------------------------------

type usersData struct {
	Notice *notice
	Users  []identity.User
	Query  string
	Status string
	Total  int

	Statuses []string
	Now      time.Time // para mostrar quem está bloqueado agora
}

// userStatuses são os filtros da lista de usuários.
var userStatuses = []string{"active", "inactive", "locked", "unused", "no_group"}

func matchStatus(u identity.User, status string, now time.Time) bool {
	switch status {
	case "active":
		return u.Active
	case "inactive":
		return !u.Active
	case "locked":
		return u.Locked(now)
	case "unused":
		return u.Unused(now)
	case "no_group":
		return u.Active && !u.BreakGlass && len(u.Groups) == 0
	}
	return true // sem filtro ou filtro desconhecido
}

func (s *Server) usersList(w http.ResponseWriter, r *http.Request) {
	users, err := s.d.Identity.ListUsers(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	d := usersData{Notice: noticeFromQuery(r), Query: strings.TrimSpace(r.URL.Query().Get("q")), Status: r.URL.Query().Get("status"), Total: len(users), Statuses: userStatuses, Now: s.d.Now()}
	q := strings.ToLower(d.Query)
	for _, u := range users {
		if matchStatus(u, d.Status, s.d.Now()) && strings.Contains(strings.ToLower(u.DisplayName+" "+u.Email), q) {
			d.Users = append(d.Users, u)
		}
	}
	s.render(w, r, http.StatusOK, "admin_users", "identity.users.title", d)
}

type userFormData struct {
	Notice *notice
	New    bool
	SSO    bool          // modo Entra ID: o identificador é o Object ID
	SSOOn  bool          // login da Microsoft ligado: os usuários locais não entram agora
	User   identity.User // User.Local é o tipo de acesso escolhido
	Link   string        // Object ID digitado em "Vincular à Microsoft"
	Errors identity.FieldErrors
	Locked bool // bloqueada agora por tentativas erradas (12.3)
	Self   bool // a própria conta: não se desbloqueia
}

// renderUserForm completa a tela com a situação do SSO.
func (s *Server) renderUserForm(w http.ResponseWriter, r *http.Request, status int, form userFormData) {
	form.SSO = s.d.SSO != nil
	form.Locked, form.Self = form.User.Locked(s.d.Now()), form.User.ID == principal(r).UserID
	if form.SSO {
		st, err := s.d.SSO.Status(r.Context())
		if err != nil {
			s.internal(w, r, err)
			return
		}
		form.SSOOn = st.Enabled
	}
	title := "identity.user.edit"
	if form.New {
		title = "identity.user.new"
	}
	if form.New && r.Method == http.MethodGet {
		form.User.Local = form.SSO && !form.SSOOn // o tipo sugerido é o que entra agora
	}
	s.render(w, r, status, "admin_user_form", title, form)
}

func (s *Server) userNewForm(w http.ResponseWriter, r *http.Request) {
	s.renderUserForm(w, r, http.StatusOK, userFormData{New: true})
}

func userInput(r *http.Request) identity.UserInput {
	return identity.UserInput{Subject: r.PostFormValue("subject"), DisplayName: r.PostFormValue("display_name"),
		Email: r.PostFormValue("email")}.Clean()
}

func (s *Server) userCreate(w http.ResponseWriter, r *http.Request) {
	in := userInput(r)
	switch r.PostFormValue("access") {
	case "local":
		s.userCreateLocal(w, r, in)
		return
	case "", "microsoft":
	default:
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	if s.d.SSO != nil {
		in.Subject = strings.ToLower(in.Subject) // o oid é comparado em minúsculas (S2)
	}
	form := userFormData{New: true, User: identity.User{Subject: in.Subject, DisplayName: in.DisplayName, Email: in.Email}}
	form.Errors = identity.ValidateUser(in, true)
	if s.d.SSO != nil && !oidc.ValidGUID(in.Subject) {
		form.Errors["subject"] = "identity.err.subject_guid"
	}
	if len(form.Errors) > 0 {
		s.renderUserForm(w, r, http.StatusBadRequest, form)
		return
	}
	id, res, err := s.d.Identity.CreateUser(r.Context(), actor(r), in)
	if err != nil {
		s.userFormError(w, r, form, err)
		return
	}
	http.Redirect(w, r, savedTarget("/admin/usuarios/"+strconv.FormatInt(id, 10), res), http.StatusSeeOther)
}

func (s *Server) userFormError(w http.ResponseWriter, r *http.Request, form userFormData, err error) {
	n, status, ok := errNotice(err)
	if !ok {
		s.internal(w, r, err)
		return
	}
	form.Notice = &n
	s.renderUserForm(w, r, status, form)
}

// loadUser busca o usuário do {id}; responde 404 quando não existe.
func (s *Server) loadUser(w http.ResponseWriter, r *http.Request) (identity.User, bool) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return identity.User{}, false
	}
	u, found, err := s.d.Identity.GetUser(r.Context(), id)
	if err != nil {
		s.internal(w, r, err)
		return identity.User{}, false
	}
	if !found {
		s.notFound(w, r)
		return identity.User{}, false
	}
	return u, true
}

func (s *Server) userEditForm(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	s.renderUserForm(w, r, http.StatusOK, userFormData{Notice: noticeFromQuery(r), User: u})
}

func (s *Server) userUpdate(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	in := userInput(r)
	form := userFormData{User: u}
	if !u.BreakGlass { // a página da root não tem formulário: mostra a conta, nunca o que foi digitado (12.2)
		form.User.DisplayName, form.User.Email = in.DisplayName, in.Email
	}
	if form.Errors = identity.ValidateUser(in, false); len(form.Errors) > 0 {
		s.renderUserForm(w, r, http.StatusBadRequest, form)
		return
	}
	res, err := s.d.Identity.UpdateUser(r.Context(), actor(r), u.ID, in)
	if err != nil {
		s.userFormError(w, r, form, err)
		return
	}
	http.Redirect(w, r, savedTarget(backPath(r.URL.Path), res), http.StatusSeeOther)
}

func (s *Server) userSetActive(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	v := r.PostFormValue("active")
	if v != "1" && v != "0" {
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	res, err := s.d.Identity.SetActive(r.Context(), actor(r), u.ID, v == "1")
	if err != nil {
		s.userFormError(w, r, userFormData{User: u}, err)
		return
	}
	http.Redirect(w, r, savedTarget(backPath(r.URL.Path), res), http.StatusSeeOther)
}

// userUnlock encerra o bloqueio por tentativas erradas antes do prazo (12.3).
func (s *Server) userUnlock(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	_, err := s.d.Identity.Unlock(r.Context(), actor(r), u.ID)
	switch {
	case err == nil:
		http.Redirect(w, r, backPath(r.URL.Path)+"?m=unlocked", http.StatusSeeOther)
	case errors.Is(err, identity.ErrNoChange): // o prazo acabou ou outra pessoa desbloqueou
		http.Redirect(w, r, backPath(r.URL.Path)+"?m=nochange", http.StatusSeeOther)
	case errors.Is(err, identity.ErrNotFound): // excluída enquanto a tela estava aberta
		s.notFound(w, r)
	default:
		s.userFormError(w, r, userFormData{User: u}, err)
	}
}

// userDelete exige a confirmação marcada na tela: a exclusão não tem volta.
func (s *Server) userDelete(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUser(w, r)
	if !ok {
		return
	}
	if r.PostFormValue("confirm") != "1" {
		s.renderUserForm(w, r, http.StatusBadRequest, userFormData{Notice: &notice{"error", "identity.err.delete_confirm"}, User: u})
		return
	}
	if _, err := s.d.Identity.DeleteUser(r.Context(), actor(r), u.ID); err != nil {
		s.userFormError(w, r, userFormData{User: u}, err)
		return
	}
	http.Redirect(w, r, "/admin/usuarios?m=deleted", http.StatusSeeOther)
}

// --- grupos --------------------------------------------------------------------

type groupsData struct {
	Notice *notice
	Groups []identity.Group
}

func (s *Server) groupsList(w http.ResponseWriter, r *http.Request) {
	groups, err := s.d.Identity.ListGroups(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "admin_groups", "identity.groups.title", groupsData{Notice: noticeFromQuery(r), Groups: groups})
}

type groupFormData struct {
	Notice *notice
	New    bool
	Group  identity.GroupDetail
	Roles  []roleRow
	Errors identity.FieldErrors
}

// roleRow é uma linha da lista de papéis do grupo, com o estado atual.
type roleRow struct {
	Code    string
	Granted bool
}

func roleRows(granted []string) []roleRow {
	has := map[string]bool{}
	for _, g := range granted {
		has[g] = true
	}
	rows := make([]roleRow, 0, len(identity.Roles))
	for _, code := range identity.Roles {
		rows = append(rows, roleRow{Code: code, Granted: has[code]})
	}
	return rows
}

func (s *Server) groupNewForm(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "admin_group_form", "identity.group.new", groupFormData{New: true})
}

func groupInput(r *http.Request) identity.GroupInput {
	return identity.GroupInput{Name: r.PostFormValue("name"), Description: r.PostFormValue("description")}.Clean()
}

func (s *Server) groupCreate(w http.ResponseWriter, r *http.Request) {
	in := groupInput(r)
	form := groupFormData{New: true}
	form.Group.Name, form.Group.Description = in.Name, in.Description
	if form.Errors = identity.ValidateGroup(in); len(form.Errors) > 0 {
		s.render(w, r, http.StatusBadRequest, "admin_group_form", "identity.group.new", form)
		return
	}
	id, res, err := s.d.Identity.CreateGroup(r.Context(), actor(r), in)
	if err != nil {
		s.groupFormError(w, r, "identity.group.new", form, err)
		return
	}
	http.Redirect(w, r, savedTarget("/admin/grupos/"+strconv.FormatInt(id, 10), res), http.StatusSeeOther)
}

func (s *Server) groupFormError(w http.ResponseWriter, r *http.Request, title string, form groupFormData, err error) {
	n, status, ok := errNotice(err)
	if !ok {
		s.internal(w, r, err)
		return
	}
	form.Notice = &n
	if !form.New {
		form.Roles = roleRows(form.Group.Roles)
	}
	s.render(w, r, status, "admin_group_form", title, form)
}

func (s *Server) loadGroup(w http.ResponseWriter, r *http.Request) (identity.GroupDetail, bool) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return identity.GroupDetail{}, false
	}
	g, found, err := s.d.Identity.GetGroup(r.Context(), id)
	if err != nil {
		s.internal(w, r, err)
		return identity.GroupDetail{}, false
	}
	if !found {
		s.notFound(w, r)
		return identity.GroupDetail{}, false
	}
	return g, true
}

func (s *Server) groupEditForm(w http.ResponseWriter, r *http.Request) {
	g, ok := s.loadGroup(w, r)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, "admin_group_form", "identity.group.edit",
		groupFormData{Notice: noticeFromQuery(r), Group: g, Roles: roleRows(g.Roles)})
}

func (s *Server) groupUpdate(w http.ResponseWriter, r *http.Request) {
	g, ok := s.loadGroup(w, r)
	if !ok {
		return
	}
	in := groupInput(r)
	form := groupFormData{Group: g}
	form.Group.Name, form.Group.Description = in.Name, in.Description
	if form.Errors = identity.ValidateGroup(in); len(form.Errors) > 0 {
		form.Roles = roleRows(g.Roles)
		s.render(w, r, http.StatusBadRequest, "admin_group_form", "identity.group.edit", form)
		return
	}
	res, err := s.d.Identity.UpdateGroup(r.Context(), actor(r), g.ID, in)
	if err != nil {
		s.groupFormError(w, r, "identity.group.edit", form, err)
		return
	}
	http.Redirect(w, r, savedTarget(backPath(r.URL.Path), res), http.StatusSeeOther)
}

func (s *Server) groupMembers(w http.ResponseWriter, r *http.Request) {
	g, ok := s.loadGroup(w, r)
	if !ok {
		return
	}
	userID, okID := parseID(r.PostFormValue("user_id"))
	action := r.PostFormValue("action")
	if !okID || (action != "add" && action != "remove") {
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	var res identity.Result
	var err error
	if action == "add" {
		res, err = s.d.Identity.AddMember(r.Context(), actor(r), g.ID, userID)
	} else {
		res, err = s.d.Identity.RemoveMember(r.Context(), actor(r), g.ID, userID)
	}
	s.afterGroupChange(w, r, g, res, err)
}

func (s *Server) groupRoles(w http.ResponseWriter, r *http.Request) {
	g, ok := s.loadGroup(w, r)
	if !ok {
		return
	}
	role, action := r.PostFormValue("role"), r.PostFormValue("action")
	if !identity.ValidRole(role) || (action != "grant" && action != "revoke") {
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	var res identity.Result
	var err error
	if action == "grant" {
		res, err = s.d.Identity.GrantRole(r.Context(), actor(r), g.ID, role)
	} else {
		res, err = s.d.Identity.RevokeRole(r.Context(), actor(r), g.ID, role)
	}
	s.afterGroupChange(w, r, g, res, err)
}

// afterGroupChange volta para a tela do grupo, com aviso ou com o erro.
func (s *Server) afterGroupChange(w http.ResponseWriter, r *http.Request, g identity.GroupDetail, res identity.Result, err error) {
	back := backPath(r.URL.Path)
	switch {
	case err == nil:
		http.Redirect(w, r, savedTarget(back, res), http.StatusSeeOther)
	case errors.Is(err, identity.ErrNoChange), errors.Is(err, identity.ErrNotFound):
		http.Redirect(w, r, back+"?m=nochange", http.StatusSeeOther)
	default:
		s.groupFormError(w, r, "identity.group.edit", groupFormData{Group: g}, err)
	}
}

// --- configuração (P5) ---------------------------------------------------------

type settingsData struct {
	Notice   *notice
	Settings identity.Settings
}

func (s *Server) settingsForm(w http.ResponseWriter, r *http.Request) {
	st, err := s.d.Identity.GetSettings(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "admin_identity_config", "identity.config.title", settingsData{Notice: noticeFromQuery(r), Settings: st})
}

func (s *Server) settingsUpdate(w http.ResponseWriter, r *http.Request) {
	v := r.PostFormValue("allow_self_assign")
	if v != "1" && v != "0" {
		s.renderError(w, r, http.StatusBadRequest, "badrequest")
		return
	}
	res, err := s.d.Identity.SetSelfAssign(r.Context(), actor(r), v == "1")
	switch {
	case err == nil:
		http.Redirect(w, r, savedTarget(r.URL.Path, res), http.StatusSeeOther)
	case errors.Is(err, identity.ErrNoChange):
		http.Redirect(w, r, r.URL.Path+"?m=nochange", http.StatusSeeOther)
	default:
		s.internal(w, r, err)
	}
}
