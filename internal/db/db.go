// Package db abre o pool de conexões PostgreSQL e aplica migrações.
package db

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Open cria o pool com TLS verify-full e protocolo estendido (condição do G2).
func Open(ctx context.Context, rawURL string) (*pgxpool.Pool, error) {
	cfg, err := poolConfig(rawURL)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("falha ao criar o pool de conexões")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("falha ao conectar no banco: %w", sanitize(err))
	}
	return pool, nil
}

func poolConfig(rawURL string) (*pgxpool.Config, error) {
	if strings.Contains(rawURL, "default_query_exec_mode") {
		return nil, errors.New("default_query_exec_mode não pode ser definido na URL")
	}
	cfg, err := pgxpool.ParseConfig(rawURL)
	if err != nil {
		return nil, errors.New("URL do banco inválida")
	}
	if cfg.ConnConfig.TLSConfig == nil || cfg.ConnConfig.TLSConfig.InsecureSkipVerify {
		return nil, errors.New("conexão sem TLS verificado recusada")
	}
	if len(cfg.ConnConfig.Fallbacks) > 0 {
		cfg.ConnConfig.Fallbacks = nil // sem tentativa alternativa sem TLS
	}
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheStatement
	cfg.MaxConns = 10
	return cfg, nil
}

// sanitize evita repetir a URL (com senha) em mensagens de erro.
func sanitize(err error) error {
	msg := err.Error()
	if strings.Contains(msg, "postgres://") || strings.Contains(msg, "password") {
		return errors.New("erro de conexão (detalhes omitidos)")
	}
	return err
}
