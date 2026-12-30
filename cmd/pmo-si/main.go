// Comando pmo-si: install, serve, migrate up|down, seed e break-glass reset.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/config"
	"pmo-si/internal/db"
	"pmo-si/internal/identity"
	"pmo-si/internal/install"
	"pmo-si/internal/mail"
	"pmo-si/internal/mfa"
	"pmo-si/internal/notify"
	"pmo-si/internal/overview"
	"pmo-si/internal/project"
	"pmo-si/internal/rbac"
	"pmo-si/internal/seed"
	"pmo-si/internal/settings"
	"pmo-si/internal/sso"
	"pmo-si/internal/web"
	"pmo-si/migrations"
)

const usage = `uso:
  pmo-si install                                 (banco novo ou backup restaurado; com o servidor parado)
  pmo-si serve
  pmo-si migrate up
  pmo-si migrate down --to N --confirm-destroy   (só com PMO_ENV=test)
  pmo-si seed                                    (só com PMO_ENV=test)
  pmo-si break-glass reset`

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], config.FromEnv(), logger); err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, cfg config.Config, logger *slog.Logger) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "install":
		return runInstall(ctx, cfg, logger)
	case "serve":
		return serve(ctx, cfg, logger)
	case "migrate":
		return migrate(ctx, args[1:], cfg)
	case "seed":
		return runSeed(ctx, cfg, logger)
	case "break-glass":
		if len(args) != 2 || args[1] != "reset" {
			return errors.New(usage)
		}
		return resetBreakGlass(ctx, cfg, logger)
	default:
		return errors.New(usage)
	}
}

func serve(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	if err := cfg.ValidateServer(); err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DBURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := install.Check(ctx, pool, cfg.SecretsDir); err != nil {
		return err
	}
	rec := audit.PgRecorder{Pool: pool, Logger: logger}
	users := auth.PgUsers{Pool: pool}
	sessions := auth.PgSessions{Pool: pool}
	oidcMode := cfg.AuthMode == config.AuthOIDC
	box, created, err := mfa.LoadBox(cfg.SecretsDir)
	if err != nil {
		return err
	}
	if created {
		logger.Warn("mfa_key_created") // com usuários locais já cadastrados, será preciso redefinir o acesso deles
	}
	projects := project.Store{Pool: pool, Logger: logger}
	scanner, err := cfg.Antivirus()
	if err != nil {
		return err
	}
	if scanner != nil {
		projects.Scanner = scanner
	} else {
		logger.Warn("antivirus_not_configured") // sem PMO_CLAMAV_ADDR, nenhum arquivo de evidência é aceito
	}
	params := settings.Store{Pool: pool, Logger: logger}
	a := &auth.Authenticator{Users: users, Audit: rec, Box: box, LocalOnly: oidcMode, LocalLogin: params.LocalLogin}
	alerts := notify.Store{Pool: pool, Projects: projects}
	render, err := web.NewMailRenderer()
	if err != nil {
		return err
	}
	mails := mail.New(params, alerts, render, cfg.SecretsDir, cfg.Env == config.EnvTest, logger)
	deps := web.Deps{Mail: mails, Provider: auth.PasswordProvider{A: a}, Auth: a, Users: users,
		Sessions: sessions, Perms: rbac.Resolver{Pool: pool}, Audit: rec, Logger: logger,
		Identity: identity.Store{Pool: pool, Logger: logger},
		Projects: projects, Notify: alerts, Settings: params, Overview: overview.Store{Pool: pool}, Ping: pool.Ping}
	if scanner != nil {
		deps.Antivirus = scanner
	}
	if oidcMode {
		deps.SSO = sso.New(params, cfg.SecretsDir, cfg.Env == config.EnvTest, logger)
	} else {
		// No modo simulado não há SSO nem tela para desligá-lo: o usuário local sempre entra (S4).
		a.LocalLogin = func(context.Context) (bool, error) { return true, nil }
	}
	if deps.Proxies, err = cfg.TrustedProxies(); err != nil {
		return err
	}
	h, err := web.New(deps)
	if err != nil {
		return err
	}
	go every(ctx, logger, "session_cleanup", 10*time.Minute, func(ctx context.Context) error {
		return sessions.DeleteExpired(ctx, time.Now().UTC())
	})
	go every(ctx, logger, "snapshots", time.Hour, projects.TakeSnapshots)
	go every(ctx, logger, "alerts", 5*time.Minute, alerts.Scan)
	go every(ctx, logger, "evidence_scan", 10*time.Minute, projects.SweepEvidence)
	go every(ctx, logger, "mail", time.Minute, mails.Deliver)
	go every(ctx, logger, "siem", time.Minute, params.QueueSIEM)
	srv := &http.Server{Addr: cfg.ListenAddr, Handler: h, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	// Início e parada ficam na trilha: um intervalo sem registros se explica por eles.
	if err := rec.Record(ctx, audit.Event{Type: audit.SystemStart, Result: audit.Success,
		Detail: map[string]string{"version": version(), "env": cfg.Env, "auth_mode": cfg.AuthMode}}); err != nil {
		return err
	}
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = rec.Record(stop, audit.Event{Type: audit.SystemStop, Result: audit.Success}) // a falha já vai para o log
	}()
	logger.Info("server_start", "addr", cfg.ListenAddr, "env", cfg.Env, "auth_mode", cfg.AuthMode)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// version é a revisão do código com que o binário foi compilado.
func version() string {
	info, _ := debug.ReadBuildInfo()
	if info != nil {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				return s.Value[:min(len(s.Value), 12)]
			}
		}
	}
	return "desconhecida"
}

// every roda a tarefa ao subir e depois a cada intervalo. Falha vai para o log e não derruba o servidor.
func every(ctx context.Context, logger *slog.Logger, name string, interval time.Duration, task func(context.Context) error) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := task(ctx); err != nil && ctx.Err() == nil {
			logger.Error("task_failed", "task", name, "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func migrate(ctx context.Context, args []string, cfg config.Config) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	if err := cfg.ValidateMigrate(); err != nil {
		return err
	}
	migs, err := db.Load(migrations.Files)
	if err != nil {
		return err
	}
	switch args[0] {
	case "up":
		return migrateUp(ctx, cfg, migs)
	case "down":
		return migrateDown(ctx, args[1:], cfg, migs)
	default:
		return errors.New(usage)
	}
}

func migrateUp(ctx context.Context, cfg config.Config, migs []db.Migration) error {
	pool, err := db.Open(ctx, cfg.MigrateURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	n, err := db.MigrateUp(ctx, pool, migs)
	fmt.Printf("migrações aplicadas: %d\n", n)
	return err
}

// migrateDown só roda em teste e com confirmação explícita (G3-S9).
func migrateDown(ctx context.Context, args []string, cfg config.Config, migs []db.Migration) error {
	fs := flag.NewFlagSet("down", flag.ContinueOnError)
	to := fs.Int("to", -1, "versão de destino")
	confirm := fs.Bool("confirm-destroy", false, "confirma que os dados serão apagados")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if cfg.Env != config.EnvTest {
		return errors.New("migrate down só é permitido com PMO_ENV=test")
	}
	if *to < 0 || !*confirm {
		return errors.New("informe --to N e --confirm-destroy (sugestão: faça um pg_dump antes)")
	}
	pool, err := db.Open(ctx, cfg.MigrateURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	n, err := db.MigrateDown(ctx, pool, migs, *to)
	fmt.Printf("migrações revertidas: %d\n", n)
	return err
}

func runSeed(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	if err := cfg.ValidateApp(); err != nil {
		return err
	}
	if cfg.Env != config.EnvTest {
		return errors.New("seed só é permitido com PMO_ENV=test (dados sintéticos)")
	}
	pool, err := db.Open(ctx, cfg.DBURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	creds, err := seed.Apply(ctx, pool, audit.PgRecorder{Pool: pool, Logger: logger})
	if err != nil {
		return err
	}
	fmt.Println("Senhas sintéticas (mostradas só agora; guarde num lugar seguro):")
	for _, c := range creds {
		fmt.Printf("  %-28s %s\n", c.Email, c.Password)
	}
	return nil
}

// runInstall aplica as migrações e prepara o primeiro acesso, no banco novo ou restaurado (5.2).
func runInstall(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	if err := cfg.ValidateInstall(); err != nil {
		return err
	}
	migs, err := db.Load(migrations.Files)
	if err != nil {
		return err
	}
	if err := migrateUp(ctx, cfg, migs); err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DBURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := install.Run(ctx, pool, cfg.SecretsDir, logger); err != nil {
		return err
	}
	fmt.Println("Instalação pronta. Todas as sessões foram encerradas.")
	fmt.Printf("Primeiro acesso: %s, com a senha inicial da documentação (docs/config.md).\n", auth.BreakGlassEmail)
	fmt.Println("ATENÇÃO: essa senha é conhecida. Troque-a antes de liberar o servidor na rede.")
	return nil
}

func resetBreakGlass(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	if err := cfg.ValidateApp(); err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DBURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	pw, err := seed.ResetBreakGlass(ctx, pool, audit.PgRecorder{Pool: pool, Logger: logger})
	if err != nil {
		return err
	}
	fmt.Printf("Nova senha do root (%s), mostrada só agora:\n  %s\n", auth.BreakGlassEmail, pw)
	fmt.Println("Sessões abertas do root foram encerradas. A troca da senha é obrigatória no próximo acesso.")
	return nil
}
