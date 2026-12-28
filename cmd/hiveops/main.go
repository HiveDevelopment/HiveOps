package main

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/gamescript"
	"github.com/HiveSoftware/HiveOps/internal/httpapi"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/mapshape"
	"github.com/HiveSoftware/HiveOps/internal/moderation"
	"github.com/HiveSoftware/HiveOps/internal/monitor"
	"github.com/HiveSoftware/HiveOps/internal/notify"
	"github.com/HiveSoftware/HiveOps/internal/pipeline"
	"github.com/HiveSoftware/HiveOps/internal/plugin"
	"github.com/HiveSoftware/HiveOps/internal/protection"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
	"github.com/HiveSoftware/HiveOps/internal/roster"
	"github.com/HiveSoftware/HiveOps/internal/security"
	"github.com/HiveSoftware/HiveOps/internal/site"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("HiveOps stopped", "error", err)
		os.Exit(1)
	}
}
func run(log *slog.Logger) error {
	configFile := flag.String("config", "", "optional application JSON configuration file")
	backupSQLite := flag.String("backup-sqlite", "", "create a verified SQLite snapshot bundle in a new directory")
	verifyBackup := flag.String("verify-backup", "", "verify a SQLite backup bundle without changing it")
	restoreSQLite := flag.String("restore-sqlite", "", "restore a verified SQLite bundle; requires --restore-dir")
	restoreDir := flag.String("restore-dir", "", "new, nonexistent data directory for SQLite restoration")
	checkConfig := flag.Bool("check-config", false, "validate configuration and secret-file references without opening the database")
	setup := flag.Bool("setup-admin", false, "create initial owner; read password from standard input")
	reset := flag.Bool("reset-password", false, "reset an existing local account password and revoke its sessions")
	resetTwoFactor := flag.Bool("reset-two-factor", false, "turn off two-factor login for an existing account and revoke its sessions")
	username := flag.String("username", "admin", "account username for setup, password reset or two-factor reset")
	importLog := flag.String("import-log", "", "incrementally import a read-only local log snapshot")
	serverID := flag.String("server-id", "", "registered server ID for log import")
	oldAdmin := importOptions{pairs: serverPairs{}}
	flag.StringVar(&oldAdmin.path, "import-iw4madmin", "", "preview importing a copied IW4MAdmin Database folder or Database.db; add --apply to import")
	flag.StringVar(&oldAdmin.dsnFile, "iw4madmin-dsn-file", "", "file with the DSN of a restored IW4MAdmin copy, instead of --import-iw4madmin")
	flag.StringVar(&oldAdmin.provider, "iw4madmin-provider", "", "postgresql, mysql or mariadb, with --iw4madmin-dsn-file")
	flag.Var(oldAdmin.pairs, "iw4madmin-server", "pair servers as <IW4MAdmin number>=<HiveOps server ID>; repeat for more")
	flag.BoolVar(&oldAdmin.apply, "apply", false, "carry out the IW4MAdmin import instead of previewing it")
	pluginCommand := flag.String("plugin-command", "", "run a command of an approved plugin while HiveOps is stopped; what follows the options goes to the plugin")
	healthcheck := flag.Bool("healthcheck", false, "probe the local HTTP health endpoint and exit")
	credentialKeyFile := flag.String("generate-credential-key", "", "create a new protected credential key file and exit")
	rconKeyDirectory := flag.String("generate-rcon-key", "", "create a new 4096-bit RCON private/public key pair in this directory and exit")
	relay := flag.Bool("log-relay", false, "serve explicitly configured game logs read-only; no database or game commands")
	relaySources := flag.String("relay-sources", "", "local log source JSON for relay mode")
	relayToken := flag.String("relay-token-file", "", "protected bearer token file for relay mode")
	relayListen := flag.String("relay-listen", "127.0.0.1:8090", "relay HTTP listen address; use a TLS reverse proxy for remote access")
	generateLogToken := flag.String("generate-log-token", "", "create a new protected remote log token file and exit")
	mapDrawings := flag.String("map-drawings", "", "read the maps, soldiers and weapons in this copy of the game and save drawings of them for the live match view")
	flag.Parse()
	modes := 0
	for _, active := range []bool{*setup, *reset, *resetTwoFactor, *importLog != "", oldAdmin.path != "" || oldAdmin.dsnFile != "", *pluginCommand != "", *mapDrawings != "", *healthcheck, *credentialKeyFile != "", *rconKeyDirectory != "", *relay, *generateLogToken != "", *checkConfig, *backupSQLite != "", *verifyBackup != "", *restoreSQLite != ""} {
		if active {
			modes++
		}
	}
	if modes > 1 {
		return errors.New("choose only one command mode")
	}
	if oldAdmin.path == "" && oldAdmin.dsnFile == "" && (oldAdmin.apply || oldAdmin.provider != "" || len(oldAdmin.pairs) > 0) {
		return errors.New("--apply, --iw4madmin-server and --iw4madmin-provider belong to an IW4MAdmin import")
	}
	if oldAdmin.path != "" && (oldAdmin.dsnFile != "" || oldAdmin.provider != "") {
		return errors.New("import IW4MAdmin from a file or from a database server, not both")
	}
	if *configFile != "" && (*relay || *generateLogToken != "" || *credentialKeyFile != "" || *rconKeyDirectory != "") {
		return errors.New("--config is for application modes; standalone relay and key generation use their own options")
	}
	if *restoreDir != "" && *restoreSQLite == "" {
		return errors.New("--restore-dir requires --restore-sqlite")
	}
	if *verifyBackup != "" || *restoreSQLite != "" {
		if *configFile != "" {
			return errors.New("verification and restore use explicit bundle/destination paths, not application --config")
		}
		if *restoreSQLite != "" && *restoreDir == "" {
			return errors.New("--restore-sqlite requires a new --restore-dir")
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		ctx, timeoutCancel := context.WithTimeout(ctx, 15*time.Minute)
		defer timeoutCancel()
		if *verifyBackup != "" {
			m, err := database.VerifySQLiteBackup(ctx, *verifyBackup)
			if err != nil {
				return err
			}
			log.Info("backup verified", "schema", m.Schema, "bytes", m.Bytes)
			return nil
		}
		report, err := database.RestoreSQLite(ctx, *restoreSQLite, *restoreDir)
		if err != nil {
			return err
		}
		log.Info("restore validated in new directory; review isolated startup configuration before use", "schema", report.Schema, "sessions_revoked", report.SessionsRevoked, "queued_cancelled", report.QueuedCancelled, "running_unknown", report.RunningUnknown)
		return nil
	}
	if *generateLogToken != "" {
		return security.GenerateCredentialKeyFile(*generateLogToken)
	}
	if *relay {
		return runLogRelay(*relaySources, *relayToken, *relayListen, log)
	}
	if *relaySources != "" || *relayToken != "" {
		return errors.New("relay options require --log-relay")
	}
	if *credentialKeyFile != "" || *rconKeyDirectory != "" {
		if *setup || *importLog != "" || *healthcheck || (*credentialKeyFile != "" && *rconKeyDirectory != "") {
			return errors.New("key generation cannot be combined with other command modes")
		}
		if *credentialKeyFile != "" {
			if err := security.GenerateCredentialKeyFile(*credentialKeyFile); err != nil {
				return err
			}
			log.Info("credential key file created; preserve it separately from database backups")
			return nil
		}
		if err := security.GenerateRCONKeyFiles(*rconKeyDirectory); err != nil {
			return err
		}
		log.Info("RCON key pair created; install only rsa-public.key on the intended game server")
		return nil
	}
	c, err := config.LoadFile(*configFile)
	if err != nil {
		return err
	}
	if *backupSQLite != "" {
		if c.Provider != "sqlite" {
			return errors.New("built-in snapshots support SQLite only; use the selected provider's native backup tools")
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		ctx, timeoutCancel := context.WithTimeout(ctx, 15*time.Minute)
		defer timeoutCancel()
		m, err := database.BackupSQLite(ctx, c.DataDir, *backupSQLite)
		if err != nil {
			return err
		}
		log.Info("SQLite backup created and verified; preserve configuration and keys separately", "schema", m.Schema, "bytes", m.Bytes)
		return nil
	}
	if oldAdmin.path != "" || oldAdmin.dsnFile != "" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return importIW4MAdmin(ctx, c, oldAdmin, os.Stdout)
	}
	if *mapDrawings != "" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return mapshape.Build(ctx, *mapDrawings, c.DataDir, os.Stdout)
	}
	if *pluginCommand != "" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		store, err := database.OpenExisting(ctx, c)
		if err != nil {
			return err
		}
		defer store.DB.Close()
		return plugin.Command(ctx, store, c, log, *pluginCommand, flag.Args(), os.Stdout)
	}
	if *checkConfig {
		log.Info("configuration valid", "database_provider", c.Provider, "shadow_mode", c.Shadow)
		return nil
	}
	if *healthcheck {
		host, port, err := net.SplitHostPort(c.Listen)
		if err != nil {
			return err
		}
		if host == "0.0.0.0" || host == "" {
			host = "127.0.0.1"
		}
		if host == "::" {
			host = "::1"
		}
		client, scheme := &http.Client{Timeout: 3 * time.Second}, "http"
		if c.TLSCert != "" {
			certificate, err := tls.LoadX509KeyPair(c.TLSCert, c.TLSKey)
			if err != nil {
				return errors.New("health probe cannot read the HTTPS certificate")
			}
			scheme, client.Transport = "https", httpapi.OnlyCertificate(certificate)
		}
		response, err := client.Get(scheme + "://" + net.JoinHostPort(host, port) + "/healthz")
		if err != nil {
			return errors.New("health probe failed")
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			return errors.New("health probe returned unhealthy status")
		}
		return nil
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if !*reset && !*resetTwoFactor && !*setup && *importLog == "" {
		for {
			restart, err := serve(ctx, c, log)
			if err != nil || !restart || ctx.Err() != nil {
				return err
			}
			log.Info("HiveOps restarting on request from an owner")
			if c, err = config.LoadFile(*configFile); err != nil {
				return err
			}
		}
	}
	openCtx, openCancel := context.WithTimeout(ctx, 30*time.Second)
	defer openCancel()
	store, err := database.Open(openCtx, c)
	if err != nil {
		return err
	}
	defer store.DB.Close()
	if *reset || *resetTwoFactor {
		name := strings.ToLower(strings.TrimSpace(*username))
		lookupCtx, lookupCancel := context.WithTimeout(ctx, 10*time.Second)
		u, err := store.UserByName(lookupCtx, name)
		lookupCancel()
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("account not found; verify username and database configuration")
		}
		if err != nil {
			return errors.New("read account failed")
		}
		if *resetTwoFactor {
			resetCtx, resetCancel := context.WithTimeout(ctx, 10*time.Second)
			defer resetCancel()
			if err = store.RemoveTwoFactor(resetCtx, "local-console", u.ID); errors.Is(err, sql.ErrNoRows) {
				return errors.New("two-factor login is not on for this account")
			} else if err != nil {
				return errors.New("two-factor reset failed")
			}
			log.Info("two-factor login turned off; all account sessions revoked", "username", name)
			return nil
		}
		password, err := readNewPassword()
		if err != nil {
			return err
		}
		hash, err := security.HashPassword(password)
		if err != nil {
			return err
		}
		resetCtx, resetCancel := context.WithTimeout(ctx, 10*time.Second)
		defer resetCancel()
		if err = store.ChangePassword(resetCtx, u.ID, u.PasswordHash, hash, "local-console", "auth.password.reset"); err != nil {
			return errors.New("password reset failed; account may have changed, retry")
		}
		log.Info("account password reset; all account sessions revoked", "username", name)
		return nil
	}
	if *importLog != "" {
		if *setup || *serverID == "" {
			return errors.New("log import requires --server-id and cannot be combined with --setup-admin")
		}
		report, err := ingestion.ImportWithPause(ctx, store, *serverID, *importLog, c.ImportPause)
		log.Info("log import progress", "imported", report.Imported, "unparsed", report.Unparsed, "position", report.Position, "partial_line", report.PartialLine, "source_id", report.SourceID)
		return err
	}
	if *setup {
		name := strings.ToLower(strings.TrimSpace(*username))
		if !regexp.MustCompile(`^[a-z0-9_.-]{3,64}$`).MatchString(name) {
			return errors.New("username must be 3-64 ASCII letters, digits, dots, underscores or hyphens")
		}
		// The fixed owner ID makes simultaneous first-run attempts fail safely.
		var count int
		if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
			return errors.New("read administrator state failed")
		}
		if count != 0 {
			return errors.New("an administrator already exists")
		}
		password, err := readNewPassword()
		if err != nil {
			return err
		}
		hash, err := security.HashPassword(password)
		if err != nil {
			return err
		}
		_, err = store.DB.ExecContext(ctx, store.Bind(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES (?,?,?,?,?)`), "initial-owner", name, hash, "owner", time.Now().Unix())
		if err != nil {
			return errors.New("create administrator failed")
		}
		log.Info("initial administrator created", "username", name)
	}
	return nil
}

// serve runs the application until it is stopped. It owns everything it starts,
// so an in-game restart is an ordinary shutdown followed by a new call.
func serve(parent context.Context, c config.Config, log *slog.Logger) (restart bool, err error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	openCtx, openCancel := context.WithTimeout(ctx, 30*time.Second)
	defer openCancel()
	store, err := database.Open(openCtx, c)
	if err != nil {
		return false, err
	}
	defer store.DB.Close()
	boardsStopped := store.CacheStats(ctx, time.Minute)
	defer func() { cancel(); boardsStopped() }()
	website, err := site.New(ctx, store, config.Version, log)
	if err != nil {
		return false, err
	}
	websiteStopped := make(chan struct{})
	go func() { defer close(websiteStopped); website.Run(ctx) }()
	defer func() { cancel(); <-websiteStopped }()
	commands, err := chat.New(ctx, store, c.Shadow, log)
	if err != nil {
		return false, err
	}
	guard, err := protection.New(ctx, store, c.Shadow, log)
	if err != nil {
		return false, err
	}
	notices, err := notify.New(ctx, store, c, log)
	if err != nil {
		return false, err
	}
	scripts, err := gamescript.New(ctx, store, c.Shadow, log)
	if err != nil {
		return false, err
	}
	plugins, err := plugin.New(ctx, store, c, log, commands.Reserved)
	if err != nil {
		return false, err
	}
	commands.Extras(plugins)
	countries, err := protection.OpenCountries(c.CountryFile)
	if err != nil {
		return false, err
	}
	defer countries.Close()
	ranges, err := protection.OpenRanges(c.VPNFile)
	if err != nil {
		return false, err
	}
	var monitoring *monitor.Manager
	monitorStopped := make(chan struct{})
	if c.Monitoring {
		monitoring = monitor.New(store, log)
		go func() { defer close(monitorStopped); monitoring.Run(ctx) }()
	} else {
		close(monitorStopped)
	}
	defer func() { cancel(); <-monitorStopped }()
	processor := pipeline.New(store, log)
	processor.HideChat(commands.Hidden)
	tailers := ingestion.NewSupervisor(store, c.LogSources, log)
	tailers.Listen(ingestion.Listeners{commands, guard, notices, scripts, plugins})
	workersStopped := make(chan struct{})
	go func() {
		var workers sync.WaitGroup
		workers.Go(func() { processor.Run(ctx) })
		workers.Go(func() { tailers.Run(ctx) })
		workers.Wait()
		close(workersStopped)
	}()
	defer func() { cancel(); <-workersStopped }()
	commander, err := rcon.New(ctx, store, c, log)
	if err != nil {
		return false, err
	}
	defer commander.Close()
	rosterManager := roster.New(store, commander, tailers.HealthyServer)
	rosterCtx, stopRoster := context.WithCancel(ctx)
	rosterStopped := make(chan struct{})
	go func() { defer close(rosterStopped); rosterManager.Run(rosterCtx) }()
	defer func() { stopRoster(); <-rosterStopped }()
	moderator, err := moderation.New(ctx, store, commander, c.Shadow, log)
	if err != nil {
		return false, err
	}
	guard.Attach(commander, moderator, protection.Options{Countries: countries, Ranges: ranges, Command: commands.Hidden, MaxClients: func(server string) int {
		if monitoring == nil {
			return 0
		}
		return monitoring.MaxClients(server)
	}})
	notices.Attach(commander, notify.Options{
		Country: countries.Name,
		Unread: func(server string) string {
			if !commands.Available(server, "readmessage") {
				return ""
			}
			return commands.Command("readmessage")
		},
		NextMap: chat.NextMap,
		States: func() map[string]monitor.State {
			if monitoring == nil {
				return nil
			}
			return monitoring.Snapshot()
		},
		Following: tailers.HealthyServer, Monitoring: monitoring != nil, CountryFile: countries != nil,
	})
	moderator.OnPenalty(notices.Penalty)
	moderator.Follow(tailers.HealthyServer)
	commands.OnReport(notices.Report)
	commands.Pictures(func() bool { return website.Settings().Pictures })
	moderationCtx, stopModeration := context.WithCancel(ctx)
	moderationStopped := make(chan struct{})
	go func() { defer close(moderationStopped); moderator.Run(moderationCtx) }()
	defer func() { stopModeration(); <-moderationStopped }()
	control := make(chan bool, 1)
	stop := func(restart bool) {
		select {
		case control <- restart:
		default:
		}
	}
	commands.Attach(commander, moderator, stop)
	commands.Script(scripts.Enabled)
	scripts.Attach(commander, moderator, tailers.HealthyServer)
	scripts.FollowLive(c.LogSources)
	chatCtx, stopChat := context.WithCancel(ctx)
	chatStopped := make(chan struct{})
	go func() { defer close(chatStopped); commands.Run(chatCtx) }()
	defer func() { stopChat(); <-chatStopped }()
	guardCtx, stopGuard := context.WithCancel(ctx)
	guardStopped := make(chan struct{})
	go func() { defer close(guardStopped); guard.Run(guardCtx) }()
	defer func() { stopGuard(); <-guardStopped }()
	noticeCtx, stopNotices := context.WithCancel(ctx)
	noticesStopped := make(chan struct{})
	go func() { defer close(noticesStopped); notices.Run(noticeCtx) }()
	defer func() { stopNotices(); <-noticesStopped }()
	scriptCtx, stopScripts := context.WithCancel(ctx)
	scriptsStopped := make(chan struct{})
	go func() { defer close(scriptsStopped); scripts.Run(scriptCtx) }()
	defer func() { stopScripts(); <-scriptsStopped }()
	pluginCtx, stopPlugins := context.WithCancel(ctx)
	pluginsStopped := make(chan struct{})
	go func() { defer close(pluginsStopped); plugins.Run(pluginCtx) }()
	defer func() { stopPlugins(); <-pluginsStopped }()
	srv := &http.Server{Addr: c.Listen, Handler: httpapi.NewWithWorkers(store, c, log, httpapi.Workers{Monitor: monitoring, Tailers: tailers, Processor: processor, RCON: commander, Roster: rosterManager, Moderation: moderator, Chat: commands, Protection: guard, Notify: notices, Script: scripts, Plugins: plugins, Site: website, Restart: func() { stop(true) }}), BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	stopped := make(chan error, 1)
	if c.TLSCert != "" {
		certificates, err := httpapi.NewCertificates(c.TLSCert, c.TLSKey, log)
		if err != nil {
			return false, err
		}
		srv.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: certificates.Get}
		go func() { stopped <- srv.ListenAndServeTLS("", "") }()
	} else {
		go func() { stopped <- srv.ListenAndServe() }()
	}
	log.Info("HiveOps listening", "address", c.Listen, "https", c.TLSCert != "", "database_provider", c.Provider, "shadow_mode", c.Shadow)
	select {
	case err := <-stopped:
		if !errors.Is(err, http.ErrServerClosed) {
			return false, err
		}
		return false, nil
	case <-ctx.Done():
	case restart = <-control:
		// Open activity streams end with this context instead of delaying shutdown.
		cancel()
	}
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	return restart, srv.Shutdown(shutdownCtx)
}
