package db

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestPoolConfigRefusesSimpleProtocolOverride(t *testing.T) {
	u := "postgres://u:p@localhost/db?sslmode=verify-full&sslrootcert=/nao/existe&default_query_exec_mode=simple_protocol"
	if _, err := poolConfig(u); err == nil {
		t.Fatal("esperava recusa de default_query_exec_mode")
	}
}

func TestPoolConfigRefusesNoTLS(t *testing.T) {
	if _, err := poolConfig("postgres://u:p@localhost/db?sslmode=disable"); err == nil {
		t.Fatal("esperava recusa sem TLS")
	}
}

func TestPoolConfigExtendedProtocolAndNoFallback(t *testing.T) {
	cfg, err := poolConfig("postgres://u:p@localhost/db?sslmode=verify-full")
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if cfg.ConnConfig.DefaultQueryExecMode != pgx.QueryExecModeCacheStatement {
		t.Fatal("modo padrão deveria ser o protocolo estendido com cache")
	}
	if len(cfg.ConnConfig.Fallbacks) != 0 {
		t.Fatal("não deveria haver fallback")
	}
}

func TestPoolConfigRefusesRequireWithoutVerify(t *testing.T) {
	if _, err := poolConfig("postgres://u:p@localhost/db?sslmode=require"); err == nil {
		t.Fatal("sslmode=require não verifica o certificado e deveria ser recusado")
	}
}
