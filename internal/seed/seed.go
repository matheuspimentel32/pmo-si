// Package seed cria dados sintéticos e a conta break glass.
// Senhas são geradas na hora, mostradas uma vez e só o hash vai ao banco.
package seed

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
)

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

// Groups do seed.
var Groups = []Group{
	{"Gestão SI", "Gestores que aprovam e conduzem projetos", []string{"approver", "project_owner"}},
	{"Equipe SI", "Analistas da equipe", []string{"member", "project_owner"}},
	{"Observadores", "Acesso somente leitura", []string{"reader"}},
	{"Administração", "Administração do sistema, sem poder de aprovar", []string{"admin"}},
}

// Users do seed.
var Users = []User{
	{"ana.prado", "Ana Prado", "ana.prado@example.com", []string{"Gestão SI"}},
	{"bruno.teles", "Bruno Teles", "bruno.teles@example.com", []string{"Gestão SI"}},
	{"carla.nunes", "Carla Nunes", "carla.nunes@example.com", []string{"Equipe SI"}},
	{"diego.ramos", "Diego Ramos", "diego.ramos@example.com", []string{"Equipe SI"}},
	{"elisa.faria", "Elisa Faria", "elisa.faria@example.com", []string{"Observadores"}},
	{"fabio.lins", "Fábio Lins", "fabio.lins@example.com", []string{"Administração"}},
}

// Credential é a senha gerada para mostrar uma vez no terminal.
type Credential struct{ Email, Password string }

// Apply grava grupos, usuários, vínculos e projetos de exemplo numa transação.
// Rodar de novo gera senhas novas; projetos que já existem (pelo título) não são duplicados.
func Apply(ctx context.Context, pool *pgxpool.Pool, rec audit.Recorder) ([]Credential, error) {
	var creds []Credential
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
		Detail: map[string]string{"users": fmt.Sprint(len(creds)), "groups": fmt.Sprint(len(Groups)),
			"projects": fmt.Sprint(projects)}})
}

func upsertGroups(ctx context.Context, tx pgx.Tx) (map[string]int64, error) {
	ids := map[string]int64{}
	for _, g := range Groups {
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

func upsertUsers(ctx context.Context, tx pgx.Tx, groupIDs map[string]int64) ([]Credential, error) {
	var creds []Credential
	for _, u := range Users {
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
		creds = append(creds, Credential{Email: u.Email, Password: pw})
	}
	return creds, nil
}

// ResetBreakGlass cria o root ou troca a senha dele por uma aleatória, que precisa ser trocada no
// próximo acesso, e derruba as sessões abertas do root.
func ResetBreakGlass(ctx context.Context, pool *pgxpool.Pool, rec audit.Recorder) (string, error) {
	pw, err := auth.RandomRootPassword()
	if err != nil {
		return "", err
	}
	var id int64
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		id, err = auth.SetProvisionalRootPassword(ctx, tx, pw)
		return err
	})
	if err != nil {
		return "", err
	}
	return pw, rec.Record(ctx, audit.Event{ActorID: audit.ID(id), BreakGlass: true,
		Type: audit.BreakGlassReset, Result: audit.Success})
}
