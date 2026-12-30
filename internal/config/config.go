// Package config lê e valida a configuração vinda de variáveis de ambiente.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strings"

	"pmo-si/internal/antivirus"
	"pmo-si/internal/sso"
)

// Ambientes aceitos.
const (
	EnvTest       = "test"
	EnvProduction = "production"
)

// Modos de autenticação aceitos.
const (
	AuthSimulated = "simulated"
	AuthOIDC      = "oidc"
)

// Config reúne o que o servidor e os comandos precisam.
type Config struct {
	Env        string
	AuthMode   string
	ListenAddr string
	DBURL      string // usuário pmo_app (sem DDL)
	MigrateURL string // usuário pmo_migrator (com DDL)
	Proxies    string // redes dos proxies confiáveis, separadas por vírgula; vazio = nenhum
	ClamAV     string // endereço do clamd, neste computador; vazio = nenhum arquivo de evidência é aceito
	SecretsDir string // pasta do client secret do Entra ID; também guarda o identificador da instalação
}

// Getenv permite trocar a fonte das variáveis nos testes.
type Getenv func(string) string

// FromEnv lê a configuração do ambiente do processo.
func FromEnv() Config { return Load(os.Getenv) }

// Load lê a configuração usando a função informada.
func Load(get Getenv) Config {
	c := Config{
		Env:        get("PMO_ENV"),
		AuthMode:   get("PMO_AUTH_MODE"),
		ListenAddr: get("PMO_LISTEN_ADDR"),
		DBURL:      get("PMO_DATABASE_URL"),
		MigrateURL: get("PMO_MIGRATE_DATABASE_URL"),
		SecretsDir: get("PMO_SECRETS_DIR"),
		Proxies:    get("PMO_TRUSTED_PROXIES"),
		ClamAV:     get("PMO_CLAMAV_ADDR"),
	}
	if c.ListenAddr == "" {
		c.ListenAddr = "127.0.0.1:8080"
	}
	return c
}

// ValidateServer confere o que o servidor web precisa para subir.
func (c Config) ValidateServer() error {
	if err := c.validateBase(); err != nil {
		return err
	}
	if err := sso.CheckDir(c.SecretsDir); err != nil {
		return err
	}
	if _, err := c.TrustedProxies(); err != nil {
		return err
	}
	if _, err := c.Antivirus(); err != nil {
		return err
	}
	return CheckDBURL("PMO_DATABASE_URL", c.DBURL)
}

// Antivirus prepara o cliente do clamd; nil sem PMO_CLAMAV_ADDR.
func (c Config) Antivirus() (*antivirus.Client, error) {
	if c.ClamAV == "" {
		return nil, nil
	}
	return antivirus.New(c.ClamAV)
}

// TrustedProxies lê as redes de PMO_TRUSTED_PROXIES. Só delas o X-Forwarded-For é aceito.
func (c Config) TrustedProxies() ([]netip.Prefix, error) {
	if c.Proxies == "" {
		return nil, nil
	}
	var out []netip.Prefix
	for _, v := range strings.Split(c.Proxies, ",") {
		p, err := netip.ParsePrefix(strings.TrimSpace(v))
		if err != nil || p.Bits() == 0 {
			return nil, errors.New("PMO_TRUSTED_PROXIES inválido: use redes como 10.0.0.5/32, separadas por vírgula; 0.0.0.0/0 é recusado")
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// ValidateInstall confere o que o install precisa: migrar, gravar no banco e no servidor.
func (c Config) ValidateInstall() error {
	if err := c.ValidateMigrate(); err != nil {
		return err
	}
	if err := sso.CheckDir(c.SecretsDir); err != nil {
		return err
	}
	return CheckDBURL("PMO_DATABASE_URL", c.DBURL)
}

// ValidateMigrate confere o que os comandos de migração precisam.
func (c Config) ValidateMigrate() error {
	if err := c.validateEnv(); err != nil {
		return err
	}
	return CheckDBURL("PMO_MIGRATE_DATABASE_URL", c.MigrateURL)
}

// ValidateApp confere o que seed e break-glass precisam (usuário pmo_app).
func (c Config) ValidateApp() error {
	if err := c.validateEnv(); err != nil {
		return err
	}
	return CheckDBURL("PMO_DATABASE_URL", c.DBURL)
}

func (c Config) validateEnv() error {
	switch c.Env {
	case EnvTest, EnvProduction:
		return nil
	case "":
		return errors.New("PMO_ENV não definido (use test ou production)")
	default:
		return fmt.Errorf("PMO_ENV inválido: %q", c.Env)
	}
}

// validateBase impede que o login simulado suba fora do ambiente de teste.
func (c Config) validateBase() error {
	if err := c.validateEnv(); err != nil {
		return err
	}
	switch c.AuthMode {
	case AuthSimulated:
		if c.Env != EnvTest {
			return errors.New("login simulado só é permitido com PMO_ENV=test")
		}
		return nil
	case AuthOIDC:
		return nil
	case "":
		return errors.New("PMO_AUTH_MODE não definido")
	default:
		return fmt.Errorf("PMO_AUTH_MODE inválido: %q", c.AuthMode)
	}
}

// CheckDBURL exige URL postgres com TLS verify-full e certificado raiz.
// A mensagem de erro nunca repete a URL, que contém senha.
func CheckDBURL(name, raw string) error {
	if raw == "" {
		return fmt.Errorf("%s não definido", name)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s com formato inválido", name)
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return fmt.Errorf("%s precisa começar com postgres://", name)
	}
	q := u.Query()
	if q.Get("sslmode") != "verify-full" {
		return fmt.Errorf("%s precisa de sslmode=verify-full", name)
	}
	if q.Get("sslrootcert") == "" {
		return fmt.Errorf("%s precisa de sslrootcert", name)
	}
	return nil
}
