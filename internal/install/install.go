// Package install prepara o primeiro acesso num banco novo ou restaurado de backup e reconhece um
// banco que veio de outro servidor (plano F5.2).
package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
)

const (
	idFile         = "installation-id"
	maxID          = 64
	undefinedTable = "42P01"
)

// ErrNotInstalled indica banco sem instalação concluída neste servidor.
var ErrNotInstalled = errors.New("este banco não foi instalado neste servidor (instalação nova, backup restaurado ou versão anterior à 5.2); " +
	"rode \"pmo-si install\" com o servidor parado")

// Run dá ao root a senha inicial, encerra as sessões de todos e grava um identificador novo no banco
// e na pasta do servidor. O arquivo é gravado antes do commit: se algo falhar no meio, os dois ficam
// diferentes e o servidor não sobe até um novo install.
func Run(ctx context.Context, pool *pgxpool.Pool, dir string, logger *slog.Logger) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var instance string
		// Primeiro comando da transação: a linha travada põe dois installs em fila.
		err := tx.QueryRow(ctx, `UPDATE pmo.installation SET instance_id = gen_random_uuid(), installed_at = now()
			RETURNING instance_id::text`).Scan(&instance)
		if err != nil {
			return fmt.Errorf("identificador da instalação: %w", err)
		}
		root, err := auth.SetProvisionalRootPassword(ctx, tx, auth.InitialRootPassword)
		if err != nil {
			return fmt.Errorf("senha inicial do root: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM pmo.sessions`); err != nil {
			return fmt.Errorf("encerrar sessões: %w", err)
		}
		if err := record(ctx, tx, root, logger); err != nil {
			return err
		}
		return writeID(dir, instance)
	})
}

// record grava o evento na mesma transação da mudança.
func record(ctx context.Context, tx pgx.Tx, root int64, logger *slog.Logger) error {
	detail, err := audit.Validate(audit.Event{Type: audit.Installed, Result: audit.Success})
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO pmo.security_events (actor_user_id, break_glass, event_type, result, detail)
		VALUES ($1, true, $2, $3, $4)`, root, audit.Installed, audit.Success, detail)
	if err != nil {
		return fmt.Errorf("evento da instalação: %w", err)
	}
	if logger != nil {
		logger.Info("security_event", "type", audit.Installed, "result", audit.Success, "actor_id", root, "break_glass", true)
	}
	return nil
}

// Check devolve ErrNotInstalled quando o identificador do banco não é o deste servidor.
func Check(ctx context.Context, pool *pgxpool.Pool, dir string) error {
	var want string
	err := pool.QueryRow(ctx, `SELECT instance_id::text FROM pmo.installation`).Scan(&want)
	var pe *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pe) && pe.Code == undefinedTable) {
		return ErrNotInstalled
	}
	if err != nil {
		return fmt.Errorf("identificador da instalação: %w", err)
	}
	got, err := readID(dir)
	if err != nil {
		return err
	}
	if got != want {
		return ErrNotInstalled
	}
	return nil
}

// writeID troca o arquivo de uma vez: nunca fica pela metade.
func writeID(dir, id string) error {
	f, err := os.CreateTemp(dir, idFile+"-*") // criado com 0600
	if err != nil {
		return fmt.Errorf("arquivo do identificador: %w", err)
	}
	defer os.Remove(f.Name()) // sem efeito depois do Rename
	_, err = f.WriteString(id + "\n")
	err = errors.Join(err, f.Sync(), f.Close())
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(dir, idFile))
	}
	if err != nil {
		return fmt.Errorf("arquivo do identificador: %w", err)
	}
	return nil
}

// readID devolve vazio, sem erro, quando o arquivo não existe.
func readID(dir string) (string, error) {
	f, err := os.Open(filepath.Join(dir, idFile))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("arquivo do identificador: %w", err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxID))
	if err != nil {
		return "", fmt.Errorf("arquivo do identificador: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}
