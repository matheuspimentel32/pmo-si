package rbac

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Resolver lê permissões do banco.
type Resolver struct{ Pool *pgxpool.Pool }

// Permissions resolve as permissões do usuário. O root não passa pelos grupos.
func (r Resolver) Permissions(ctx context.Context, userID int64, breakGlass bool) (Set, error) {
	if breakGlass {
		return BreakGlassSet(), nil
	}
	rows, err := r.Pool.Query(ctx,
		`SELECT DISTINCT rp.permission_code
		 FROM pmo.user_groups ug
		 JOIN pmo.group_roles gr      ON gr.group_id = ug.group_id
		 JOIN pmo.role_permissions rp ON rp.role_id  = gr.role_id
		 WHERE ug.user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	codes, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	return FromCodes(codes), nil
}

// FromCodes monta o conjunto, ignorando código fora do catálogo.
func FromCodes(codes []string) Set {
	known := map[Permission]bool{}
	for _, p := range All {
		known[p] = true
	}
	s := Set{}
	for _, c := range codes {
		if p := Permission(c); known[p] {
			s[p] = true
		}
	}
	return s
}

// GroupRoles é uma linha da tela "Meu acesso" e da lista do administrador.
type GroupRoles struct {
	Group string
	Roles []string
}

// UserGroupRoles lista grupos do usuário com os papéis de cada um.
func (r Resolver) UserGroupRoles(ctx context.Context, userID int64) ([]GroupRoles, error) {
	return r.groupRoles(ctx,
		`SELECT g.name, coalesce(array_agg(ro.code ORDER BY ro.code) FILTER (WHERE ro.code IS NOT NULL), '{}')
		 FROM pmo.user_groups ug
		 JOIN pmo.groups g            ON g.id = ug.group_id
		 LEFT JOIN pmo.group_roles gr ON gr.group_id = g.id
		 LEFT JOIN pmo.roles ro       ON ro.id = gr.role_id
		 WHERE ug.user_id = $1
		 GROUP BY g.name ORDER BY g.name`, userID)
}

// AllGroupRoles lista todos os grupos com seus papéis (só leitura, D2=A).
func (r Resolver) AllGroupRoles(ctx context.Context) ([]GroupRoles, error) {
	return r.groupRoles(ctx,
		`SELECT g.name, coalesce(array_agg(ro.code ORDER BY ro.code) FILTER (WHERE ro.code IS NOT NULL), '{}')
		 FROM pmo.groups g
		 LEFT JOIN pmo.group_roles gr ON gr.group_id = g.id
		 LEFT JOIN pmo.roles ro       ON ro.id = gr.role_id
		 GROUP BY g.name ORDER BY g.name`)
}

func (r Resolver) groupRoles(ctx context.Context, sql string, args ...any) ([]GroupRoles, error) {
	rows, err := r.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (GroupRoles, error) {
		var g GroupRoles
		err := row.Scan(&g.Group, &g.Roles)
		return g, err
	})
}

// RolePerms são as permissões fixas de um papel.
type RolePerms struct {
	Role  string
	Perms []string
}

// RolePermissions lista os papéis e o que cada um libera.
func (r Resolver) RolePermissions(ctx context.Context) ([]RolePerms, error) {
	rows, err := r.Pool.Query(ctx, `SELECT ro.code, coalesce(array_agg(rp.permission_code ORDER BY rp.permission_code)
		FILTER (WHERE rp.permission_code IS NOT NULL), '{}')
		FROM pmo.roles ro LEFT JOIN pmo.role_permissions rp ON rp.role_id = ro.id GROUP BY ro.id ORDER BY ro.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[RolePerms])
}
