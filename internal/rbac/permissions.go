// Package rbac resolve permissões pela cadeia usuário → grupo → papel → permissão.
package rbac

// Permission é um código fixo do catálogo (igual ao da migração 0001).
type Permission string

// Catálogo aprovado no G1, seção 4.2.
const (
	ProjectView         Permission = "project.view"
	ProjectCreate       Permission = "project.create"
	ProjectManage       Permission = "project.manage"
	ActivityUpdateOwn   Permission = "activity.update_own"
	ProjectApprove      Permission = "project.approve"
	TeamDashboardView   Permission = "team.dashboard.view"
	AdminAccess         Permission = "admin.access"
	AdminIdentityManage Permission = "admin.identity.manage"
	AdminParamsManage   Permission = "admin.params.manage"
	AdminSIEM           Permission = "admin.siem.manage"
	AdminAuditView      Permission = "admin.audit.view"
)

// All lista o catálogo completo. O root recebe tudo (exceção D1/D1.1).
var All = []Permission{
	ProjectView, ProjectCreate, ProjectManage, ActivityUpdateOwn, ProjectApprove,
	TeamDashboardView, AdminAccess, AdminIdentityManage, AdminParamsManage,
	AdminSIEM, AdminAuditView,
}

// Set é um conjunto de permissões.
type Set map[Permission]bool

// Has diz se a permissão está no conjunto.
func (s Set) Has(p Permission) bool { return s[p] }

// BreakGlassSet devolve todas as permissões, fixas no código, para o root.
func BreakGlassSet() Set {
	s := Set{}
	for _, p := range All {
		s[p] = true
	}
	return s
}
