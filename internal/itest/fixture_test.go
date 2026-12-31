package itest

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
)

// As pessoas e os projetos fictícios só existem em arquivos _test.go: o programa não consegue criá-los.

// Group é um grupo sintético com seus papéis (ficha de risco e plano G1 §4.2).
type Group struct {
	Name, Description string
	Roles             []string
}

// User é uma pessoa sintética (domínio example.com, S4).
type User struct {
	Subject, Name, Email string
	Groups               []string
}

// fixtureGroups do seed.
var fixtureGroups = []Group{
	{"Gestão SI", "Gestores que aprovam e conduzem projetos", []string{"approver", "project_owner"}},
	{"Equipe SI", "Analistas da equipe", []string{"member", "project_owner"}},
	{"Observadores", "Acesso somente leitura", []string{"reader"}},
	{"Administração", "Administração do sistema, sem poder de aprovar", []string{"admin"}},
}

// fixtureUsers do seed.
var fixtureUsers = []User{
	{"ana.prado", "Ana Prado", "ana.prado@example.com", []string{"Gestão SI"}},
	{"bruno.teles", "Bruno Teles", "bruno.teles@example.com", []string{"Gestão SI"}},
	{"carla.nunes", "Carla Nunes", "carla.nunes@example.com", []string{"Equipe SI"}},
	{"diego.ramos", "Diego Ramos", "diego.ramos@example.com", []string{"Equipe SI"}},
	{"elisa.faria", "Elisa Faria", "elisa.faria@example.com", []string{"Observadores"}},
	{"fabio.lins", "Fábio Lins", "fabio.lins@example.com", []string{"Administração"}},
}

// credential é a senha gerada para cada pessoa.
type credential struct{ Email, Password string }

// applyFixture grava, no banco temporário dos testes, grupos, usuários, vínculos e projetos de exemplo numa transação.
// Rodar de novo gera senhas novas; projetos que já existem (pelo título) não são duplicados.
func applyFixture(ctx context.Context, pool *pgxpool.Pool, rec audit.Recorder) ([]credential, error) {
	var creds []credential
	var projects int
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		groupIDs, err := upsertGroups(ctx, tx)
		if err != nil {
			return err
		}
		if creds, err = upsertUsers(ctx, tx, groupIDs); err != nil {
			return err
		}
		projects, err = applyProjects(ctx, tx, time.Now())
		return err
	})
	if err != nil {
		return nil, err
	}
	return creds, rec.Record(ctx, audit.Event{Type: audit.SeedApplied, Result: audit.Success,
		Detail: map[string]string{"users": fmt.Sprint(len(creds)), "groups": fmt.Sprint(len(fixtureGroups)),
			"projects": fmt.Sprint(projects)}})
}

func upsertGroups(ctx context.Context, tx pgx.Tx) (map[string]int64, error) {
	ids := map[string]int64{}
	for _, g := range fixtureGroups {
		var id int64
		err := tx.QueryRow(ctx,
			`INSERT INTO pmo.groups (name, description) VALUES ($1, $2)
			 ON CONFLICT ((lower(name))) DO UPDATE SET description = EXCLUDED.description
			 RETURNING id`, g.Name, g.Description).Scan(&id)
		if err != nil {
			return nil, fmt.Errorf("grupo %s: %w", g.Name, err)
		}
		ids[g.Name] = id
		for _, role := range g.Roles {
			if _, err := tx.Exec(ctx,
				`INSERT INTO pmo.group_roles (group_id, role_id)
				 SELECT $1, id FROM pmo.roles WHERE code = $2
				 ON CONFLICT DO NOTHING`, id, role); err != nil {
				return nil, fmt.Errorf("papel %s: %w", role, err)
			}
		}
	}
	return ids, nil
}

func upsertUsers(ctx context.Context, tx pgx.Tx, groupIDs map[string]int64) ([]credential, error) {
	var creds []credential
	for _, u := range fixtureUsers {
		pw, err := auth.RandomPassword(24)
		if err != nil {
			return nil, err
		}
		hash, err := auth.HashPassword(pw)
		if err != nil {
			return nil, err
		}
		var id int64
		err = tx.QueryRow(ctx,
			`INSERT INTO pmo.users (subject, display_name, email, password_hash) VALUES ($1, $2, $3, $4)
			 ON CONFLICT (subject) DO UPDATE SET password_hash = EXCLUDED.password_hash,
			   failed_logins = 0, locked_until = NULL, updated_at = now()
			 RETURNING id`, u.Subject, u.Name, u.Email, hash).Scan(&id)
		if err != nil {
			return nil, fmt.Errorf("usuário %s: %w", u.Subject, err)
		}
		for _, g := range u.Groups {
			if _, err := tx.Exec(ctx,
				`INSERT INTO pmo.user_groups (user_id, group_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
				id, groupIDs[g]); err != nil {
				return nil, err
			}
		}
		creds = append(creds, credential{Email: u.Email, Password: pw})
	}
	return creds, nil
}
