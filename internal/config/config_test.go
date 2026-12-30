package config

import (
	"os"
	"strings"
	"testing"
)

const goodURL = "postgres://pmo_app:x@localhost:5432/pmo_si?sslmode=verify-full&sslrootcert=/tmp/root.crt"

func env(m map[string]string) Getenv { return func(k string) string { return m[k] } }

func TestSimulatedRefusedOutsideTest(t *testing.T) {
	c := Load(env(map[string]string{
		"PMO_ENV": "production", "PMO_AUTH_MODE": "simulated", "PMO_DATABASE_URL": goodURL,
	}))
	if err := c.ValidateServer(); err == nil {
		t.Fatal("esperava recusa do login simulado fora de test")
	}
}

func TestSimulatedAcceptedInTest(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	m := map[string]string{"PMO_ENV": "test", "PMO_AUTH_MODE": "simulated", "PMO_DATABASE_URL": goodURL}
	if Load(env(m)).ValidateServer() == nil {
		t.Fatal("sem PMO_SECRETS_DIR não há como conferir a instalação (5.2)")
	}
	m["PMO_SECRETS_DIR"] = dir
	c := Load(env(m))
	if err := c.ValidateServer(); err != nil {
		t.Fatalf("esperava aceitar: %v", err)
	}
	if c.ListenAddr != "127.0.0.1:8080" {
		t.Fatalf("endereço padrão errado: %s", c.ListenAddr)
	}
}

func TestAntivirusAddress(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	m := map[string]string{"PMO_ENV": "test", "PMO_AUTH_MODE": "simulated", "PMO_DATABASE_URL": goodURL, "PMO_SECRETS_DIR": dir}
	if c, err := Load(env(m)).Antivirus(); c != nil || err != nil {
		t.Errorf("sem endereço o servidor sobe, sem antivírus: %v %v", c, err)
	}
	for addr, ok := range map[string]bool{"/run/clamav/clamd.ctl": true, "127.0.0.1:3310": true, "[::1]:3310": true,
		"0.0.0.0:3310": false, "10.0.0.5:3310": false, "clamav.example.com:3310": false, "run/clamd.ctl": false} {
		m["PMO_CLAMAV_ADDR"] = addr
		if err := Load(env(m)).ValidateServer(); (err == nil) != ok {
			t.Errorf("%s: %v", addr, err)
		}
	}
}

func TestMissingOrInvalidEnv(t *testing.T) {
	for _, e := range []string{"", "dev"} {
		c := Load(env(map[string]string{"PMO_ENV": e, "PMO_AUTH_MODE": "simulated", "PMO_DATABASE_URL": goodURL}))
		if err := c.ValidateServer(); err == nil {
			t.Fatalf("PMO_ENV=%q deveria ser recusado", e)
		}
	}
}

func TestCheckDBURL(t *testing.T) {
	bad := []string{
		"",
		"mysql://x@localhost/db?sslmode=verify-full&sslrootcert=/a",
		"postgres://u:segredo@localhost/db?sslmode=require&sslrootcert=/a",
		"postgres://u:segredo@localhost/db?sslmode=verify-full",
	}
	for _, raw := range bad {
		err := CheckDBURL("X", raw)
		if err == nil {
			t.Fatalf("deveria recusar %q", raw)
		}
		if strings.Contains(err.Error(), "segredo") {
			t.Fatal("mensagem de erro vazou a senha")
		}
	}
	if err := CheckDBURL("X", goodURL); err != nil {
		t.Fatalf("deveria aceitar: %v", err)
	}
}

func TestValidateInstall(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	full := map[string]string{"PMO_ENV": "production", "PMO_DATABASE_URL": goodURL,
		"PMO_MIGRATE_DATABASE_URL": goodURL, "PMO_SECRETS_DIR": dir}
	if err := Load(env(full)).ValidateInstall(); err != nil {
		t.Fatalf("configuração completa recusada: %v", err)
	}
	for missing := range full {
		m := map[string]string{}
		for k, v := range full {
			if k != missing {
				m[k] = v
			}
		}
		if Load(env(m)).ValidateInstall() == nil {
			t.Errorf("install aceito sem %s", missing)
		}
	}
}

func TestOIDCNeedsPrivateSecretsDir(t *testing.T) {
	dir := t.TempDir()
	m := map[string]string{"PMO_ENV": "production", "PMO_AUTH_MODE": "oidc", "PMO_DATABASE_URL": goodURL}
	if Load(env(m)).ValidateServer() == nil {
		t.Fatal("oidc sem PMO_SECRETS_DIR aceito")
	}
	m["PMO_SECRETS_DIR"] = dir
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Load(env(m)).ValidateServer(); err != nil {
		t.Fatalf("configuração válida recusada: %v", err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if Load(env(m)).ValidateServer() == nil {
		t.Fatal("pasta aberta a outros usuários aceita")
	}
}

func TestTrustedProxies(t *testing.T) {
	got, err := Config{Proxies: "10.0.0.5/32, 192.168.1.9/24"}.TrustedProxies()
	if err != nil || len(got) != 2 || got[1].String() != "192.168.1.0/24" {
		t.Errorf("redes: %v %v", got, err)
	}
	for _, bad := range []string{"10.0.0.5", "0.0.0.0/0", "::/0", "x", "10.0.0.5/32,"} {
		if _, err := (Config{Proxies: bad}).TrustedProxies(); err == nil {
			t.Errorf("aceitou %q", bad)
		}
	}
}
