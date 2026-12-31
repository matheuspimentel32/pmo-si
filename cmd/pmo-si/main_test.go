package main

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"pmo-si/internal/config"
)

const u = "postgres://x:y@localhost/db?sslmode=verify-full&sslrootcert=/a"

func TestRunRefusesUnknownCommand(t *testing.T) {
	if err := run(context.Background(), []string{"hack"}, config.Config{}, slog.Default()); err == nil {
		t.Fatal("comando desconhecido aceito")
	}
	if err := run(context.Background(), nil, config.Config{}, slog.Default()); err == nil {
		t.Fatal("sem comando deveria falhar")
	}
}

func TestMigrateDownGuards(t *testing.T) {
	prod := config.Config{Env: "production", MigrateURL: u}
	err := run(context.Background(), []string{"migrate", "down", "--to", "0", "--confirm-destroy"}, prod, slog.Default())
	if err == nil || !strings.Contains(err.Error(), "PMO_ENV=test") {
		t.Fatalf("down fora de test deveria ser recusado: %v", err)
	}
	test := config.Config{Env: "test", MigrateURL: u}
	err = run(context.Background(), []string{"migrate", "down", "--to", "0"}, test, slog.Default())
	if err == nil || !strings.Contains(err.Error(), "confirm-destroy") {
		t.Fatalf("down sem confirmação deveria ser recusado: %v", err)
	}
}

// O programa não tem comando que crie pessoas de exemplo, nem no ambiente de teste.
func TestNoSeedCommand(t *testing.T) {
	err := run(context.Background(), []string{"seed"}, config.Config{Env: config.EnvTest, DBURL: u}, slog.Default())
	if err == nil || err.Error() != usage || strings.Contains(usage, "seed") {
		t.Fatalf("seed não deveria existir: %v", err)
	}
}

func TestServeRefusesSimulatedInProduction(t *testing.T) {
	cfg := config.Config{Env: "production", AuthMode: "simulated", DBURL: u}
	if err := run(context.Background(), []string{"serve"}, cfg, slog.Default()); err == nil {
		t.Fatal("servidor subiu com login simulado em produção")
	}
}
