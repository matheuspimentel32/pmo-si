package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"pmo-si/internal/identity"
)

// --- armazenamento falso de identidade -----------------------------------------

type identCall struct {
	Op    string
	Actor identity.Actor
	ID    int64
	Arg   string
}

type memIdentity struct {
	mu      sync.Mutex
	calls   []identCall
	nextErr error               // erro da próxima gravação
	nextRes identity.Result     // resultado da próxima gravação
	allow   bool                // configuração P5
	locked  map[int64]time.Time // fim do bloqueio por usuário (12.3)
}

func newMemIdentity() *memIdentity { return &memIdentity{} }

func sampleUsers() []identity.User {
	return []identity.User{
		{ID: 3, Subject: "carla", DisplayName: "Carla Nunes", Email: "carla.nunes@example.com", Active: true, Groups: []string{"Equipe SI"}},
		{ID: 6, Subject: "fabio", DisplayName: "Fábio Lins", Email: "fabio.lins@example.com", Active: true, Groups: []string{"Administração"}},
		{ID: 7, Subject: "local-1", DisplayName: "Lia Campos", Email: "lia.campos@example.com", Active: true, Local: true, MFA: true},
		{ID: 9, Subject: "root", DisplayName: "root", Email: "root@local", Active: true, BreakGlass: true},
	}
}

// lockedUser é o usuário i da amostra, bloqueado (12.3).
func lockedUser(i int) identity.User {
	u := sampleUsers()[i]
	until := time.Date(2026, 12, 20, 12, 10, 0, 0, time.UTC)
	u.LockedUntil = &until
	return u
}

var sampleProvisional = identity.Provisional{Password: "Provisoria-Sintetica-1", ExpiresAt: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)}

func sampleGroup() identity.GroupDetail {
	return identity.GroupDetail{
		Group:      identity.Group{ID: 1, Name: "Equipe SI", Roles: []string{"member"}, Members: 1},
		MemberList: []identity.Member{{ID: 3, DisplayName: "Carla Nunes", Active: true}},
		Candidates: []identity.Member{{ID: 6, DisplayName: "Fábio Lins", Active: true}},
	}
}

func (m *memIdentity) record(op string, a identity.Actor, id int64, arg string) (identity.Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, identCall{op, a, id, arg})
	res, err := m.nextRes, m.nextErr
	m.nextRes, m.nextErr = identity.Result{}, nil
	return res, err
}

func (m *memIdentity) last() (identCall, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.calls) == 0 {
		return identCall{}, 0
	}
	return m.calls[len(m.calls)-1], len(m.calls)
}

func (m *memIdentity) users() []identity.User {
	us := sampleUsers()
	for i := range us {
		if until, ok := m.locked[us[i].ID]; ok {
			us[i].LockedUntil = &until
		}
	}
	return us
}
func (m *memIdentity) ListUsers(context.Context) ([]identity.User, error) { return m.users(), nil }
func (m *memIdentity) GetUser(_ context.Context, id int64) (identity.User, bool, error) {
	for _, u := range m.users() {
		if u.ID == id {
			return u, true, nil
		}
	}
	return identity.User{}, false, nil
}
func (m *memIdentity) CreateUser(_ context.Context, a identity.Actor, in identity.UserInput) (int64, identity.Result, error) {
	res, err := m.record("create_user", a, 0, in.Subject)
	return 42, res, err
}
func (m *memIdentity) UpdateUser(_ context.Context, a identity.Actor, id int64, in identity.UserInput) (identity.Result, error) {
	return m.record("update_user", a, id, in.Email)
}
func (m *memIdentity) Unlock(_ context.Context, a identity.Actor, id int64) (identity.Result, error) {
	return m.record("unlock", a, id, "")
}
func (m *memIdentity) DeleteUser(_ context.Context, a identity.Actor, id int64) (identity.Result, error) {
	return m.record("delete_user", a, id, "")
}
func (m *memIdentity) CreateLocalUser(_ context.Context, a identity.Actor, in identity.UserInput) (int64, identity.Provisional, identity.Result, error) {
	res, err := m.record("create_local", a, 0, in.Email)
	return 43, sampleProvisional, res, err
}
func (m *memIdentity) ResetAccess(_ context.Context, a identity.Actor, id int64) (identity.Provisional, identity.Result, error) {
	res, err := m.record("reset_access", a, id, "")
	return sampleProvisional, res, err
}
func (m *memIdentity) LinkMicrosoft(_ context.Context, a identity.Actor, id int64, oid string) (identity.Result, error) {
	return m.record("link", a, id, oid)
}
func (m *memIdentity) SetActive(_ context.Context, a identity.Actor, id int64, active bool) (identity.Result, error) {
	arg := "0"
	if active {
		arg = "1"
	}
	return m.record("set_active", a, id, arg)
}
func (m *memIdentity) ListGroups(context.Context) ([]identity.Group, error) {
	return []identity.Group{sampleGroup().Group}, nil
}
func (m *memIdentity) GetGroup(_ context.Context, id int64) (identity.GroupDetail, bool, error) {
	if id != 1 {
		return identity.GroupDetail{}, false, nil
	}
	return sampleGroup(), true, nil
}
func (m *memIdentity) CreateGroup(_ context.Context, a identity.Actor, in identity.GroupInput) (int64, identity.Result, error) {
	res, err := m.record("create_group", a, 0, in.Name)
	return 7, res, err
}
func (m *memIdentity) UpdateGroup(_ context.Context, a identity.Actor, id int64, in identity.GroupInput) (identity.Result, error) {
	return m.record("update_group", a, id, in.Name)
}
func (m *memIdentity) AddMember(_ context.Context, a identity.Actor, g, u int64) (identity.Result, error) {
	return m.record("add_member", a, g, itoa(u))
}
func (m *memIdentity) RemoveMember(_ context.Context, a identity.Actor, g, u int64) (identity.Result, error) {
	return m.record("remove_member", a, g, itoa(u))
}
func (m *memIdentity) GrantRole(_ context.Context, a identity.Actor, g int64, role string) (identity.Result, error) {
	return m.record("grant_role", a, g, role)
}
func (m *memIdentity) RevokeRole(_ context.Context, a identity.Actor, g int64, role string) (identity.Result, error) {
	return m.record("revoke_role", a, g, role)
}

func (m *memIdentity) GetSettings(context.Context) (identity.Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return identity.Settings{AllowSelfAssign: m.allow}, nil
}
func (m *memIdentity) SetSelfAssign(_ context.Context, a identity.Actor, allow bool) (identity.Result, error) {
	res, err := m.record("set_self_assign", a, 0, strconv.FormatBool(allow))
	if err == nil {
		m.mu.Lock()
		m.allow = allow
		m.mu.Unlock()
	}
	return res, err
}

func itoa(i int64) string { return strconv.FormatInt(i, 10) }

// --- ajudantes -----------------------------------------------------------------

// adminWithReauth entra como Fábio (administrador) e confirma a senha.
func (e *env) adminWithReauth(t *testing.T) (*http.Client, string) {
	t.Helper()
	c := e.client(t)
	tok := e.login(t, c, "fabio.lins@example.com")
	resp, _ := post(t, c, e.srv.URL+"/reauth", url.Values{"csrf": {tok}, "password": {testPW}, "next": {"/admin"}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("reauth falhou: %d", resp.StatusCode)
	}
	return c, tok
}

// --- testes --------------------------------------------------------------------

func TestIdentityRequiresPermission(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	for _, p := range []string{"/admin/usuarios", "/admin/usuarios/3", "/admin/grupos", "/admin/grupos/1"} {
		if code, _ := get(t, c, e.srv.URL+p); code != http.StatusForbidden {
			t.Errorf("GET %s sem permissão: %d", p, code)
		}
	}
	resp, _ := post(t, c, e.srv.URL+"/admin/usuarios/novo", url.Values{"csrf": {tok}, "subject": {"x"},
		"display_name": {"X"}, "email": {"x@example.com"}})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST sem permissão: %d", resp.StatusCode)
	}
	if _, n := e.ident.last(); n != 0 {
		t.Fatal("gravação não deveria chegar ao armazenamento")
	}
	if !e.audit.has("access.denied") {
		t.Fatal("negação deveria virar evento")
	}
}

func TestIdentityAdminSeesLinks(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "fabio.lins@example.com")
	_, body := get(t, c, e.srv.URL+"/admin")
	if !strings.Contains(body, `href="/admin/usuarios"`) || !strings.Contains(body, `href="/admin/grupos"`) {
		t.Fatal("administrador deveria ver os links de usuários e grupos")
	}
	if !strings.Contains(body, `<details class="nav-admin" open><summary>Administração`) {
		t.Fatal("aba Administração deveria estar marcada")
	}
}

func TestIdentityGetRequiresReauth(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	e.login(t, c, "fabio.lins@example.com")
	resp, err := c.Get(e.srv.URL + "/admin/usuarios")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/reauth?next=/admin/usuarios" {
		t.Fatalf("sem reautenticação deveria pedir a senha: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestIdentityPostRequiresReauthAndBacksToPage(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "fabio.lins@example.com")
	resp, _ := post(t, c, e.srv.URL+"/admin/usuarios/3/ativo", url.Values{"csrf": {tok}, "active": {"0"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/reauth?next=/admin/usuarios/3" {
		t.Fatalf("POST sem reautenticação: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, n := e.ident.last(); n != 0 {
		t.Fatal("nada deveria ser gravado")
	}
}

func TestIdentityReauthExpires(t *testing.T) {
	e := newEnv(t)
	c, tok := e.adminWithReauth(t)
	*e.now = e.now.Add(6 * time.Minute) // janela de 5 min (S6)
	resp, _ := post(t, c, e.srv.URL+"/admin/grupos/1/papeis", url.Values{"csrf": {tok}, "role": {"reader"}, "action": {"grant"}})
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/reauth?next=/admin/grupos/1") {
		t.Fatalf("reautenticação vencida deveria pedir a senha: %s", resp.Header.Get("Location"))
	}
}

func TestIdentityPostRequiresCSRF(t *testing.T) {
	e := newEnv(t)
	c, _ := e.adminWithReauth(t)
	resp, _ := post(t, c, e.srv.URL+"/admin/usuarios/novo", url.Values{"csrf": {"errado"}, "subject": {"x"},
		"display_name": {"X"}, "email": {"x@example.com"}})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("CSRF inválido: %d", resp.StatusCode)
	}
	if _, n := e.ident.last(); n != 0 {
		t.Fatal("nada deveria ser gravado")
	}
}

func TestIdentityCreateUser(t *testing.T) {
	e := newEnv(t)
	c, tok := e.adminWithReauth(t)
	code, body := get(t, c, e.srv.URL+"/admin/usuarios")
	if code != 200 || !strings.Contains(body, "Carla Nunes") || strings.Contains(body, `href="/admin/usuarios/9"`) {
		t.Fatalf("lista de usuários: %d (root não pode ter link de edição)", code)
	}
	resp, _ := post(t, c, e.srv.URL+"/admin/usuarios/novo", url.Values{"csrf": {tok}, "subject": {" gabriel.souza "},
		"display_name": {"Gabriel Souza"}, "email": {"gabriel.souza@example.com"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/admin/usuarios/42?m=saved" {
		t.Fatalf("criar usuário: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	call, _ := e.ident.last()
	if call.Op != "create_user" || call.Actor.ID != 6 || call.Actor.BreakGlass || call.Arg != "gabriel.souza" {
		t.Fatalf("chamada inesperada: %+v", call)
	}
}

func TestIdentityInvalidInputNotSaved(t *testing.T) {
	e := newEnv(t)
	c, tok := e.adminWithReauth(t)
	resp, body := post(t, c, e.srv.URL+"/admin/usuarios/novo", url.Values{"csrf": {tok}, "subject": {"com espaço"},
		"display_name": {"<script>alert(1)</script>"}, "email": {"sem-arroba"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("entrada inválida: %d", resp.StatusCode)
	}
	if !strings.Contains(body, "E-mail inválido") || strings.Contains(body, "<script>alert") {
		t.Fatal("deveria mostrar o erro e escapar o texto digitado")
	}
	if _, n := e.ident.last(); n != 0 {
		t.Fatal("nada deveria ser gravado")
	}
}

func TestIdentityDeniedRulesShowMessage(t *testing.T) {
	cases := map[error]struct {
		status int
		text   string
	}{
		identity.ErrLastAdmin:   {http.StatusConflict, "nenhum usuário ativo com o papel Administrador"},
		identity.ErrSelfLockout: {http.StatusConflict, "próprio acesso de administrador"},
		identity.ErrBreakGlass:  {http.StatusForbidden, "conta root não pode ser alterada"},
		identity.ErrDuplicate:   {http.StatusConflict, "Já existe"},
		identity.ErrSelfAssign:  {http.StatusForbidden, "alterar o próprio acesso está desligado"},
	}
	for err, want := range cases {
		e := newEnv(t)
		c, tok := e.adminWithReauth(t)
		e.ident.nextErr = err
		resp, body := post(t, c, e.srv.URL+"/admin/grupos/1/papeis", url.Values{"csrf": {tok}, "role": {"admin"}, "action": {"revoke"}})
		if resp.StatusCode != want.status || !strings.Contains(body, want.text) {
			t.Errorf("%v: status %d, esperado %d", err, resp.StatusCode, want.status)
		}
	}
}

func TestIdentityAdminApproverWarning(t *testing.T) {
	e := newEnv(t)
	c, tok := e.adminWithReauth(t)
	e.ident.nextRes = identity.Result{AdminApprover: []int64{6}}
	resp, _ := post(t, c, e.srv.URL+"/admin/grupos/1/membros", url.Values{"csrf": {tok}, "user_id": {"6"}, "action": {"add"}})
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusSeeOther || loc != "/admin/grupos/1?m=sod" {
		t.Fatalf("D4 = B: deveria salvar com aviso: %d %s", resp.StatusCode, loc)
	}
	_, body := get(t, c, e.srv.URL+loc)
	if !strings.Contains(body, "Administrador e Aprovador ao mesmo tempo") {
		t.Fatal("aviso da combinação não apareceu")
	}
	call, _ := e.ident.last()
	if call.Op != "add_member" || call.ID != 1 {
		t.Fatalf("chamada inesperada: %+v", call)
	}
}

func TestIdentityNoChange(t *testing.T) {
	e := newEnv(t)
	c, tok := e.adminWithReauth(t)
	e.ident.nextErr = identity.ErrNoChange
	resp, _ := post(t, c, e.srv.URL+"/admin/grupos/1/papeis", url.Values{"csrf": {tok}, "role": {"member"}, "action": {"grant"}})
	if resp.Header.Get("Location") != "/admin/grupos/1?m=nochange" {
		t.Fatalf("sem mudança: %s", resp.Header.Get("Location"))
	}
}

func TestIdentityBadRequests(t *testing.T) {
	e := newEnv(t)
	c, tok := e.adminWithReauth(t)
	bad := []struct {
		path string
		form url.Values
	}{
		{"/admin/grupos/1/papeis", url.Values{"role": {"root"}, "action": {"grant"}}},
		{"/admin/grupos/1/papeis", url.Values{"role": {"admin"}, "action": {"apagar"}}},
		{"/admin/grupos/1/membros", url.Values{"user_id": {"-1"}, "action": {"add"}}},
		{"/admin/grupos/1/membros", url.Values{"user_id": {"x"}, "action": {"add"}}},
		{"/admin/usuarios/3/ativo", url.Values{"active": {"talvez"}}},
	}
	for _, b := range bad {
		b.form.Set("csrf", tok)
		if resp, _ := post(t, c, e.srv.URL+b.path, b.form); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s %v: %d", b.path, b.form, resp.StatusCode)
		}
	}
	for _, p := range []string{"/admin/usuarios/abc", "/admin/usuarios/0", "/admin/usuarios/999", "/admin/grupos/5"} {
		if code, _ := get(t, c, e.srv.URL+p); code != http.StatusNotFound {
			t.Errorf("GET %s: %d", p, code)
		}
	}
	if _, n := e.ident.last(); n != 0 {
		t.Fatal("nada deveria ser gravado")
	}
}

func TestBackPath(t *testing.T) {
	cases := map[string]string{
		"/admin/usuarios/3/ativo": "/admin/usuarios/3", "/admin/usuarios/3/desbloquear": "/admin/usuarios/3", "/admin/grupos/1/membros": "/admin/grupos/1",
		"/admin/grupos/1/papeis": "/admin/grupos/1", "/admin/usuarios/novo": "/admin/usuarios/novo",
	}
	for in, want := range cases {
		if got := backPath(in); got != want {
			t.Errorf("backPath(%q)=%q", in, got)
		}
	}
}

func TestIdentitySettings(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "carla.nunes@example.com")
	if code, _ := get(t, c, e.srv.URL+"/admin/identidade/config"); code != http.StatusForbidden {
		t.Fatalf("configuração sem permissão: %d", code)
	}
	if resp, _ := post(t, c, e.srv.URL+"/admin/identidade/config", url.Values{"csrf": {tok}, "allow_self_assign": {"1"}}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST sem permissão: %d", resp.StatusCode)
	}

	c, tok = e.adminWithReauth(t)
	_, body := get(t, c, e.srv.URL+"/admin/identidade/config")
	if !strings.Contains(body, "Desligada") {
		t.Fatal("valor inicial deveria aparecer como desligada")
	}
	if resp, _ := post(t, c, e.srv.URL+"/admin/identidade/config", url.Values{"csrf": {tok}, "allow_self_assign": {"sim"}}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("valor inválido: %d", resp.StatusCode)
	}
	resp, _ := post(t, c, e.srv.URL+"/admin/identidade/config", url.Values{"csrf": {tok}, "allow_self_assign": {"1"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/admin/identidade/config?m=saved" {
		t.Fatalf("ligar: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	call, _ := e.ident.last()
	if call.Op != "set_self_assign" || call.Arg != "true" || call.Actor.ID != 6 {
		t.Fatalf("chamada inesperada: %+v", call)
	}
	_, body = get(t, c, e.srv.URL+"/admin/identidade/config")
	if !strings.Contains(body, "Ligada") {
		t.Fatal("deveria mostrar ligada")
	}
	e.ident.nextErr = identity.ErrNoChange
	resp, _ = post(t, c, e.srv.URL+"/admin/identidade/config", url.Values{"csrf": {tok}, "allow_self_assign": {"1"}})
	if resp.Header.Get("Location") != "/admin/identidade/config?m=nochange" {
		t.Fatalf("sem mudança: %s", resp.Header.Get("Location"))
	}
}

func TestIdentitySettingsRequiresReauth(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	tok := e.login(t, c, "fabio.lins@example.com")
	resp, _ := post(t, c, e.srv.URL+"/admin/identidade/config", url.Values{"csrf": {tok}, "allow_self_assign": {"1"}})
	if resp.Header.Get("Location") != "/reauth?next=/admin/identidade/config" {
		t.Fatalf("sem reautenticação: %s", resp.Header.Get("Location"))
	}
	if _, n := e.ident.last(); n != 0 {
		t.Fatal("nada deveria ser gravado")
	}
}

func TestIdentityDeleteUser(t *testing.T) {
	e, c, tok := adminEnv(t)
	u := e.srv.URL + "/admin/usuarios/3/excluir"
	_, body := get(t, c, e.srv.URL+"/admin/usuarios/3")
	wantAll(t, body, `action="/admin/usuarios/3/excluir"`, "Os registros são mantidos")
	if _, body := get(t, c, e.srv.URL+"/admin/usuarios/9"); strings.Contains(body, "/excluir") {
		t.Error("o root não pode ser excluído pela tela")
	}
	_, before := e.ident.last()
	if resp, body := post(t, c, u, url.Values{"csrf": {tok}}); resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "não pode ser desfeita") {
		t.Errorf("sem confirmação: %d", resp.StatusCode)
	}
	if _, n := e.ident.last(); n != before {
		t.Error("sem confirmação não chama a exclusão")
	}
	form := url.Values{"csrf": {tok}, "confirm": {"1"}}
	e.ident.nextErr = identity.ErrOpenDuties
	if resp, body := post(t, c, u, form); resp.StatusCode != http.StatusConflict || !strings.Contains(body, "Transfira as responsabilidades") {
		t.Errorf("com trabalho aberto: %d", resp.StatusCode)
	}
	post(t, c, u, form)
	if call, n := e.ident.last(); n != before+2 || call.Op != "delete_user" || call.ID != 3 || call.Actor.ID != 6 {
		t.Errorf("exclusão: %+v (%d)", call, n)
	}
	if _, body := get(t, c, e.srv.URL+"/admin/usuarios?m=deleted"); !strings.Contains(body, "Os registros foram mantidos") {
		t.Error("faltou o aviso")
	}
	tok = e.login(t, c, "carla.nunes@example.com")
	if resp, _ := post(t, c, u, url.Values{"csrf": {tok}, "confirm": {"1"}}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("sem permissão: %d", resp.StatusCode)
	}
}

// A página da root é só de leitura (12.2): nada do que o servidor sempre recusa aparece na tela.
func TestIdentityRootPageIsReadOnly(t *testing.T) {
	e, c, tok := adminEnv(t)
	code, body := get(t, c, e.srv.URL+"/admin/usuarios/9")
	wantAll(t, body, "só pode ser consultada", "root@local", "Todas as permissões, fora dos grupos")
	if _, main, ok := strings.Cut(body, "<main"); code != 200 || !ok || strings.Contains(main, `action="/admin/usuarios/9`) || strings.Contains(main, `name="display_name"`) {
		t.Errorf("a página da root oferece ação: %d", code)
	}
	if _, body = get(t, c, e.srv.URL+"/admin/usuarios/3"); !strings.Contains(body, `action="/admin/usuarios/3/ativo"`) || !strings.Contains(body, `action="/admin/usuarios/3"`) {
		t.Error("as outras contas continuam com as ações")
	}
	// O pedido direto continua recusado, e a tela mostra os dados da conta, não os digitados.
	e.ident.nextErr = identity.ErrBreakGlass
	resp, body := post(t, c, e.srv.URL+"/admin/usuarios/9", url.Values{"csrf": {tok}, "display_name": {"Outro nome"}, "email": {"outro@example.com"}})
	if call, _ := e.ident.last(); resp.StatusCode != http.StatusForbidden || call.Op != "update_user" || strings.Contains(body, "Outro nome") || !strings.Contains(body, "conta root não pode ser alterada") {
		t.Errorf("edição direta da root: %d %+v", resp.StatusCode, call)
	}
}

// A conta bloqueada por senha errada aparece como bloqueada, com o prazo, e outro administrador a libera (12.3).
func TestIdentityLockedAccount(t *testing.T) {
	e, c, tok := adminEnv(t)
	now := *e.now
	const action = "/admin/usuarios/3/desbloquear"
	if _, body := get(t, c, e.srv.URL+"/admin/usuarios/3"); strings.Contains(body, action) || strings.Contains(body, "Bloqueado até") {
		t.Error("conta livre não mostra bloqueio")
	}
	e.ident.locked = map[int64]time.Time{3: now.Add(10 * time.Minute), 6: now.Add(10 * time.Minute), 7: now.Add(-time.Minute), 9: now.Add(10 * time.Minute)}
	until := formatDateTime(LangPT, e.ident.locked[3])
	_, body := get(t, c, e.srv.URL+"/admin/usuarios/3")
	wantAll(t, body, "Bloqueado até "+until, `action="`+action+`"`, "sem alterar a senha")
	if _, body = get(t, c, e.srv.URL+"/admin/usuarios/6"); !strings.Contains(body, "peça a outro administrador") || strings.Contains(body, "/desbloquear") {
		t.Error("a própria conta não se desbloqueia")
	}
	if _, body = get(t, c, e.srv.URL+"/admin/usuarios/9"); !strings.Contains(body, "Bloqueado até") || strings.Contains(body, "/desbloquear") {
		t.Error("a root mostra o bloqueio, sem o botão")
	}
	if _, body = get(t, c, e.srv.URL+"/admin/usuarios/7"); strings.Contains(body, "Bloqueado até") {
		t.Error("bloqueio vencido não aparece")
	}
	_, body = get(t, c, e.srv.URL+"/admin/usuarios?status=locked")
	if strings.Count(body, "Bloqueado até") != 3 || !strings.Contains(body, "Carla Nunes") || strings.Contains(body, "Lia Campos") {
		t.Error("o filtro Bloqueados lista só quem está bloqueado agora")
	}
	if _, body = get(t, c, e.srv.URL+"/admin"); !strings.Contains(body, `href="/admin/usuarios?status=locked"`) {
		t.Error("a visão geral deveria levar aos bloqueados")
	}

	form := url.Values{"csrf": {tok}}
	resp, _ := post(t, c, e.srv.URL+action, form)
	if call, _ := e.ident.last(); resp.Header.Get("Location") != "/admin/usuarios/3?m=unlocked" || call.Op != "unlock" || call.ID != 3 || call.Actor.ID != 6 {
		t.Errorf("desbloquear: %d %+v", resp.StatusCode, call)
	}
	if _, body = get(t, c, e.srv.URL+"/admin/usuarios/3?m=unlocked"); !strings.Contains(body, "Conta desbloqueada.") {
		t.Error("faltou o aviso")
	}
	for err, want := range map[error]int{identity.ErrSelfUnlock: 403, identity.ErrBreakGlass: 403, identity.ErrNoChange: 303, identity.ErrNotFound: 404} {
		e.ident.nextErr = err
		if resp, _ := post(t, c, e.srv.URL+action, form); resp.StatusCode != want {
			t.Errorf("%v: %d, esperado %d", err, resp.StatusCode, want)
		}
	}
	_, before := e.ident.last()
	if resp, _ := post(t, c, e.srv.URL+action, url.Values{}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("sem o token da tela: %d", resp.StatusCode)
	}
	c = e.client(t)
	tok = e.login(t, c, "fabio.lins@example.com")
	if resp, _ := post(t, c, e.srv.URL+action, url.Values{"csrf": {tok}}); resp.Header.Get("Location") != "/reauth?next=/admin/usuarios/3" {
		t.Errorf("sem a senha de novo: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	tok = e.login(t, c, "carla.nunes@example.com")
	if resp, _ := post(t, c, e.srv.URL+action, url.Values{"csrf": {tok}}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("sem permissão: %d", resp.StatusCode)
	}
	if _, n := e.ident.last(); n != before {
		t.Error("pedido recusado chegou ao armazenamento")
	}
}
