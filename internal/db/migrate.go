package db

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// lockKey identifica o bloqueio consultivo das migrações (valor fixo do projeto).
const lockKey int64 = 0x504d4f5349 // "PMOSI"

var fileRe = regexp.MustCompile(`^(\d{4})_([a-z0-9_]+)\.(up|down)\.sql$`)

// Migration é um par de arquivos de ida e volta.
type Migration struct {
	Version  int
	Name     string
	Up       []byte
	Down     []byte
	Checksum []byte // SHA-256 do arquivo de ida
}

// Applied é uma linha de schema_migrations.
type Applied struct {
	Version  int
	Checksum []byte
}

// Load lê e valida os arquivos de migração, em ordem de versão.
func Load(files fs.FS) ([]Migration, error) {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return nil, err
	}
	byVersion := map[int]*Migration{}
	for _, e := range entries {
		m := fileRe.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		v, _ := strconv.Atoi(m[1])
		body, err := fs.ReadFile(files, e.Name())
		if err != nil {
			return nil, err
		}
		mig := byVersion[v]
		if mig == nil {
			mig = &Migration{Version: v, Name: m[2]}
			byVersion[v] = mig
		}
		if mig.Name != m[2] {
			return nil, fmt.Errorf("migração %04d com nomes diferentes", v)
		}
		if m[3] == "up" {
			mig.Up = body
			sum := sha256.Sum256(body)
			mig.Checksum = sum[:]
		} else {
			mig.Down = body
		}
	}
	return sortAndCheck(byVersion)
}

func sortAndCheck(byVersion map[int]*Migration) ([]Migration, error) {
	out := make([]Migration, 0, len(byVersion))
	for _, m := range byVersion {
		if m.Up == nil || m.Down == nil {
			return nil, fmt.Errorf("migração %04d sem arquivo de ida ou de volta", m.Version)
		}
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	for i, m := range out {
		if m.Version != i+1 {
			return nil, fmt.Errorf("sequência de migrações quebrada em %04d", m.Version)
		}
	}
	return out, nil
}

// Verify recusa migração aplicada que mudou de conteúdo ou sumiu.
func Verify(migs []Migration, applied []Applied) error {
	known := map[int]Migration{}
	for _, m := range migs {
		known[m.Version] = m
	}
	for _, a := range applied {
		m, ok := known[a.Version]
		if !ok {
			return fmt.Errorf("migração %04d aplicada no banco, mas sem arquivo", a.Version)
		}
		if !bytes.Equal(m.Checksum, a.Checksum) {
			return fmt.Errorf("migração %04d foi alterada depois de aplicada", a.Version)
		}
	}
	return nil
}

// Pending devolve as migrações ainda não aplicadas.
func Pending(migs []Migration, applied []Applied) []Migration {
	done := map[int]bool{}
	for _, a := range applied {
		done[a.Version] = true
	}
	var out []Migration
	for _, m := range migs {
		if !done[m.Version] {
			out = append(out, m)
		}
	}
	return out
}

const createControl = `CREATE TABLE IF NOT EXISTS pmo.schema_migrations (
  version    int PRIMARY KEY,
  name       text NOT NULL,
  checksum   bytea NOT NULL,
  applied_at timestamptz NOT NULL DEFAULT now(),
  applied_by text NOT NULL DEFAULT current_user
)`

// MigrateUp aplica as pendentes, cada uma numa transação, com bloqueio consultivo.
func MigrateUp(ctx context.Context, pool *pgxpool.Pool, migs []Migration) (int, error) {
	count := 0
	for {
		done, err := applyNext(ctx, pool, migs)
		if err != nil || !done {
			return count, err
		}
		count++
	}
}

// applyNext aplica a próxima pendente; devolve false quando não há mais nada.
func applyNext(ctx context.Context, pool *pgxpool.Pool, migs []Migration) (bool, error) {
	applied := false
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		list, err := lockAndRead(ctx, tx)
		if err != nil {
			return err
		}
		if err := Verify(migs, list); err != nil {
			return err
		}
		pending := Pending(migs, list)
		if len(pending) == 0 {
			return nil
		}
		m := pending[0]
		if _, err := tx.Exec(ctx, string(m.Up)); err != nil {
			return fmt.Errorf("migração %04d falhou: %w", m.Version, err)
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO pmo.schema_migrations (version, name, checksum) VALUES ($1, $2, $3)`,
			m.Version, m.Name, m.Checksum)
		applied = err == nil
		return err
	})
	return applied, err
}

// MigrateDown volta até a versão "to" (exclusiva), da mais nova para a mais antiga.
func MigrateDown(ctx context.Context, pool *pgxpool.Pool, migs []Migration, to int) (int, error) {
	if to < 0 {
		return 0, errors.New("versão de destino inválida")
	}
	count := 0
	for {
		done, err := revertLast(ctx, pool, migs, to)
		if err != nil || !done {
			return count, err
		}
		count++
	}
}

func revertLast(ctx context.Context, pool *pgxpool.Pool, migs []Migration, to int) (bool, error) {
	reverted := false
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		list, err := lockAndRead(ctx, tx)
		if err != nil {
			return err
		}
		if err := Verify(migs, list); err != nil {
			return err
		}
		if len(list) == 0 || list[len(list)-1].Version <= to {
			return nil
		}
		m := migs[list[len(list)-1].Version-1]
		if _, err := tx.Exec(ctx, string(m.Down)); err != nil {
			return fmt.Errorf("volta da %04d falhou: %w", m.Version, err)
		}
		_, err = tx.Exec(ctx, `DELETE FROM pmo.schema_migrations WHERE version = $1`, m.Version)
		reverted = err == nil
		return err
	})
	return reverted, err
}

func lockAndRead(ctx context.Context, tx pgx.Tx) ([]Applied, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockKey); err != nil {
		return nil, fmt.Errorf("bloqueio das migrações: %w", err)
	}
	if _, err := tx.Exec(ctx, createControl); err != nil {
		return nil, fmt.Errorf("criar schema_migrations: %w", err)
	}
	rows, err := tx.Query(ctx, `SELECT version, checksum FROM pmo.schema_migrations ORDER BY version`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Applied, error) {
		var a Applied
		err := r.Scan(&a.Version, &a.Checksum)
		return a, err
	})
}
