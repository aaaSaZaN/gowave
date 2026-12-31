package server

import (
	"context"
	"fmt"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"gowave/config"
	"gowave/internal/auth"
	"gowave/internal/cli"
	"gowave/internal/configprofiles"
	"gowave/internal/cron"
	"gowave/internal/database"
	"gowave/internal/infrabilling"
	"gowave/internal/jobs"
	"gowave/internal/keygen"
	"gowave/internal/logx"
	"gowave/internal/middleware"
	"gowave/internal/nodes"
	"gowave/internal/nodessh"
	"gowave/internal/notify"
	"gowave/internal/prometheus"
	"gowave/internal/serviceunit"
	"gowave/internal/squads"
	"gowave/internal/stubs"
	"gowave/internal/subscription"
	"gowave/internal/subtemplates"
	"gowave/internal/system"
	"gowave/internal/tokens"
	"gowave/internal/users"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	"gorm.io/gorm"
)

func ensureGlobalSymlink() {
	if os.Geteuid() != 0 {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	exe, _ = filepath.EvalSymlinks(exe)
	tmp := os.TempDir()
	if strings.HasPrefix(exe, tmp) || strings.Contains(exe, "go-build") {
		return
	}
	symlinkPath := "/usr/local/bin/gowave"
	if info, err := os.Lstat(symlinkPath); err == nil && info.Mode()&os.ModeSymlink == 0 {
		// A regular file is the wrapper `migrate to-docker` installs to forward
		// CLI commands into the container; a host binary must not replace it.
		return
	}
	target, err := os.Readlink(symlinkPath)
	if err == nil && target == exe {
		return
	}
	_ = os.Remove(symlinkPath)
	_ = os.Symlink(exe, symlinkPath)
}

// warnIfRoot only warns: the installer's unprivileged service is recommended,
// not enforced, so custom setups keep working.
func warnIfRoot() {
	if os.Geteuid() != 0 {
		return
	}
	logx.Warnf("security", "Gowave is running as root. This is not recommended; install.sh sets up an unprivileged service.")
}

// warnWritableExecutable flags installations whose binary the service account can
// replace. Root runs the same file for CLI commands and updates, so a compromised
// panel could escalate; the installer's update restores root ownership.
func warnWritableExecutable() {
	if os.Geteuid() == 0 || system.IsRunningInDocker() {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return
	}
	if syscall.Access(exe, 2) == nil {
		logx.Warnf("security", "%s is writable by the service account. Update with the installer to make the code root-owned: %s", exe, system.InstallerUpdateCommand)
	}
}

func parseGlobalFlags(args []string) (cleaned []string, customDB string, keepRoot bool) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		lower := strings.ToLower(arg)
		if lower == "--yes-i-know-root-db-mode-enough-go-ahead-please" ||
			lower == "--yes-i-know-dns-manual-mode-enough-go-ahead-please" ||
			lower == "--keep-root-db" ||
			lower == "--no-chown" {
			keepRoot = true
			continue
		}
		if arg == "--db" || arg == "--database" || arg == "--database-url" {
			if i+1 < len(args) {
				customDB = args[i+1]
				i++
				continue
			}
		}
		if strings.HasPrefix(arg, "--db=") {
			customDB = strings.TrimPrefix(arg, "--db=")
			continue
		}
		if strings.HasPrefix(arg, "--database=") {
			customDB = strings.TrimPrefix(arg, "--database=")
			continue
		}
		if strings.HasPrefix(arg, "--database-url=") {
			customDB = strings.TrimPrefix(arg, "--database-url=")
			continue
		}
		cleaned = append(cleaned, arg)
	}
	return cleaned, customDB, keepRoot
}

func Run() {
	// The panel keeps every timestamp in UTC like upstream's container; pgx and
	// encoding/json would otherwise render the host's zone.
	time.Local = time.UTC
	rawArgs := os.Args[1:]
	args, customDB, keepRoot := parseGlobalFlags(rawArgs)
	if keepRoot {
		database.DisablePermissionFix = true
	}
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		fmt.Println(system.AppVersion)
		return
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		cli.PrintUsage()
		return
	}
	if len(args) >= 2 && args[0] == "service" && args[1] == "install" {
		if len(args) > 3 {
			fmt.Fprintln(os.Stderr, "Usage: gowave service install [directory]")
			os.Exit(1)
		}
		dir := "/opt/gowave"
		if len(args) == 3 {
			dir = args[2]
		}
		if err := serviceunit.Install(dir, "/etc/systemd/system"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(args) >= 2 && args[0] == "update" && args[1] == "apply" {
		if len(args) != 3 {
			fmt.Fprintln(os.Stderr, "Usage: gowave update apply <directory>")
			os.Exit(1)
		}
		if err := system.ApplyRelease(args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	cfg := config.Load()
	if customDB != "" {
		cfg.DatabaseURL = customDB
		cfg.DatabaseDirectURL = ""
		if !strings.HasPrefix(customDB, "postgres://") && !strings.HasPrefix(customDB, "postgresql://") {
			cfg.DBDriver = "sqlite"
		}
	}
	if keepRoot {
		cfg.KeepRootDB = true
		fmt.Println("[!] Note: root database ownership preserved (--yes-I-know-root-db-mode-enough-go-ahead-please).")
	}
	if cli.IsPostgresToSQLiteMigrationCommand(args) {
		cli.RunRescue(nil, cfg, args)
		return
	}

	ensureGlobalSymlink()
	serving := len(args) == 0
	if serving {
		// CLI commands keep their plain console output.
		if err := logx.Setup(cfg.LogLevel, cfg.LogFormat); err != nil {
			logx.Warnf("config", "%v; using LOG_LEVEL=info, LOG_FORMAT=text", err)
		}
		logx.Infof("startup", "Gowave %s starting (%s channel%s, %s, %s/%s, pid %d)",
			system.AppVersion, system.CurrentChannel(), commitSuffix(), runtime.Version(), runtime.GOOS, runtime.GOARCH, os.Getpid())
	}

	db, err := database.Init(cfg.DBDriver, cfg.DatabaseURL)
	if err != nil {
		logx.Errorf("database", "Cannot open %s: %v", describeDatabase(cfg), err)
		os.Exit(1)
	}
	if cfg.DBMaxConnections > 0 {
		database.SetMaxConnections(db, cfg.DBMaxConnections)
	}
	if cfg.DatabaseDirectURL != "" {
		database.SetDirectURL(db, cfg.DatabaseDirectURL)
	}

	appliedBefore := countMigrations(db)
	migrateStart := time.Now()
	if err := database.AutoMigrate(db); err != nil {
		logx.Errorf("database", "Migration failed: %v", err)
		os.Exit(1)
	}
	if !cfg.KeepRootDB {
		_ = database.FixPermissions(cfg.DatabaseURL)
	}
	if serving {
		applied := countMigrations(db)
		logx.Infof("database", "Connected to %s; schema has %d migrations, %d applied now (%s)",
			describeDatabase(cfg), applied, applied-appliedBefore, time.Since(migrateStart).Round(time.Millisecond))
	}

	if len(args) > 0 {
		firstArg := args[0]
		if firstArg == "--rescue" || firstArg == "rescue" || firstArg == "cli" || firstArg == "--cli" {
			cli.RunRescue(db, cfg, args[1:])
			closeAndFixDB(db, cfg)
			return
		}
		if firstArg == "--import-3x-ui" || firstArg == "import-3x-ui" || firstArg == "import" || firstArg == "--import" || firstArg == "--import-pasarguard" || firstArg == "import-pasarguard" || firstArg == "migrate" || firstArg == "--migrate" || firstArg == "--migrate-pg-to-sqlite" || firstArg == "--migrate-sqlite-to-pg" || firstArg == "migrate-sqlite-to-pg" || firstArg == "--migrate-pg-to-pg" || firstArg == "migrate-pg-to-pg" {
			cli.RunRescue(db, cfg, args)
			closeAndFixDB(db, cfg)
			return
		}
	}

	warnIfRoot()
	warnWritableExecutable()
	if err := cfg.Validate(); err != nil {
		logx.Errorf("config", "Invalid configuration: %v", err)
		os.Exit(1)
	}

	serverAddr := net.JoinHostPort(cfg.AppHost, cfg.AppPort)
	// Bind before the workers start: a busy port must stop the process with
	// a non-zero status so systemd and Docker see the failure.
	listener, err := net.Listen("tcp", serverAddr)
	if err != nil {
		logx.Errorf("http", "Cannot listen on %s: %v", serverAddr, err)
		os.Exit(1)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := NewApp(cfg, db)
	logStartupSummary(cfg, db, app)
	app.Start(ctx)

	if !cfg.IsLoopbackHost() {
		logx.Warnf("security", "APP_HOST=%s exposes the panel without HTTPS. Keep APP_HOST=127.0.0.1 and serve the panel through a reverse proxy (Caddy/Nginx).", cfg.AppHost)
	}
	srv := &http.Server{
		Addr:              serverAddr,
		Handler:           app.Router,
		ReadHeaderTimeout: 15 * time.Second,
		// Backup uploads and large exports outlive the header timeout; the SSH
		// WebSocket is hijacked, which clears both deadlines.
		ReadTimeout:  5 * time.Minute,
		WriteTimeout: 5 * time.Minute,
		ErrorLog:     log.New(httpErrorWriter{}, "", 0),
	}
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)

	serveErr := make(chan error, 1)
	go func() {
		logx.Infof("http", "Gowave %s is ready on http://%s", system.AppVersion, serverAddr)
		serveErr <- srv.Serve(listener)
	}()

	exitCode := 0
	select {
	case sig := <-quit:
		logx.Infof("startup", "%s received, shutting down", sig)
	case err := <-serveErr:
		logx.Errorf("http", "Server failed: %v", err)
		exitCode = 1
	}

	cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logx.Warnf("http", "Forced shutdown: %v", err)
	}
	// Background writers flush what requests queued before the shutdown.
	app.wait(5 * time.Second)
	closeAndFixDB(db, cfg)
	logx.Infof("startup", "Gowave stopped")
	if exitCode != 0 {
		os.Exit(exitCode)
	}
}

func closeAndFixDB(db *gorm.DB, cfg *config.Config) {
	if db != nil {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	}
	if cfg != nil && !cfg.KeepRootDB {
		_ = database.FixPermissions(cfg.DatabaseURL)
	}
}

// httpErrorWriter sends net/http's own errors (TLS handshakes, broken
// connections) to the service log at debug level: they are noise otherwise.
type httpErrorWriter struct{}

func (httpErrorWriter) Write(p []byte) (int, error) {
	logx.Debugf("http", "%s", strings.TrimSpace(string(p)))
	return len(p), nil
}

func commitSuffix() string {
	if system.CommitSha == "" {
		return ""
	}
	sha := system.CommitSha
	if len(sha) > 7 {
		sha = sha[:7]
	}
	return ", commit " + sha
}

func countMigrations(db *gorm.DB) int64 {
	var n int64
	if !db.Migrator().HasTable("gowave_migrations") {
		return 0
	}
	if err := db.Table("gowave_migrations").Count(&n).Error; err != nil {
		return 0
	}
	return n
}

// describeDatabase names the database without credentials.
func describeDatabase(cfg *config.Config) string {
	if cfg.DBDriver != "postgres" {
		name := cfg.DatabaseURL
		if name == "" {
			name = "gowave.db"
		}
		name, _, _ = strings.Cut(strings.TrimPrefix(name, "file:"), "?")
		if abs, err := filepath.Abs(name); err == nil {
			name = abs
		}
		return "SQLite " + name
	}
	if u, err := url.Parse(cfg.DatabaseURL); err == nil && u.Host != "" {
		return "PostgreSQL " + u.Host + u.Path
	}
	fields := map[string]string{}
	for _, part := range strings.Fields(cfg.DatabaseURL) {
		if key, value, ok := strings.Cut(part, "="); ok {
			fields[key] = strings.Trim(value, "'")
		}
	}
	host := fields["host"]
	if host == "" {
		host = "localhost"
	}
	if port := fields["port"]; port != "" {
		host = net.JoinHostPort(host, port)
	}
	return "PostgreSQL " + host + "/" + fields["dbname"]
}

func onOff(enabled bool) string {
	if enabled {
		return "on"
	}
	return "off"
}

// logStartupSummary reports what this instance is configured to do, so an
// admin can check the panel's state from `journalctl` or `docker compose logs`.
func logStartupSummary(cfg *config.Config, db *gorm.DB, app *App) {
	if who, err := user.Current(); err == nil {
		where := "native service"
		if system.IsRunningInDocker() {
			where = "Docker"
		}
		logx.Infof("startup", "Running as %s (%s), timezone UTC", who.Username, where)
	}

	if app.StaticDir != "" {
		abs, err := filepath.Abs(app.StaticDir)
		if err != nil {
			abs = app.StaticDir
		}
		base := cfg.PanelBasePath
		if base == "" {
			base = "/"
		}
		logx.Infof("http", "Dashboard served from %s at base path %s", abs, base)
	} else {
		logx.Warnf("http", "No frontend build found (looked in %s); only the API is served", strings.Join(staticDirs, ", "))
	}
	logx.Infof("http", "Panel domain %s, subscription domain %s, HTTP access log %s",
		valueOr(cfg.PanelDomain, "not set"), valueOr(cfg.SubPublicDomain, "not set"), onOff(cfg.HTTPLogging))
	if cfg.MetricsEnabled && cfg.MetricsPort != "" {
		auth := "without basic auth"
		if cfg.MetricsUser != "" {
			auth = "with basic auth"
		}
		logx.Infof("metrics", "Prometheus metrics on http://%s/metrics %s", net.JoinHostPort(cfg.AppHost, cfg.MetricsPort), auth)
	} else {
		logx.Infof("metrics", "Prometheus metrics disabled")
	}

	n := cfg.Notifications
	if n.TelegramEnabled {
		var chats []string
		for _, chat := range []struct{ name, target string }{
			{"users", n.TelegramUsers}, {"nodes", n.TelegramNodes}, {"crm", n.TelegramCRM},
			{"service", n.TelegramService}, {"tblocker", n.TelegramTBlocker},
		} {
			if chat.target != "" {
				chats = append(chats, chat.name)
			}
		}
		proxy := ""
		if n.TelegramProxy != "" {
			proxy = " through a proxy"
		}
		logx.Infof("telegram", "Telegram notifications on for %s%s; checking the bot token…", valueOr(strings.Join(chats, ", "), "no chats"), proxy)
	} else {
		logx.Infof("telegram", "Telegram notifications off (IS_TELEGRAM_NOTIFICATIONS_ENABLED)")
	}
	if n.WebhookEnabled {
		logx.Infof("webhook", "Webhooks on, %d URL(s)", len(n.WebhookURLs))
	} else {
		logx.Infof("webhook", "Webhooks off (WEBHOOK_ENABLED)")
	}

	var users, activeUsers, nodesTotal, nodesEnabled, pending, failed int64
	db.Model(&database.User{}).Count(&users)
	db.Model(&database.User{}).Where("status = ?", "ACTIVE").Count(&activeUsers)
	db.Model(&database.Node{}).Count(&nodesTotal)
	db.Model(&database.Node{}).Where("is_disabled = ?", false).Count(&nodesEnabled)
	db.Model(&database.Job{}).Where("state IN ?", []string{"pending", "running"}).Count(&pending)
	db.Model(&database.Job{}).Where("state = ?", "failed").Count(&failed)
	logx.Infof("startup", "%d users (%d active), %d nodes (%d enabled)", users, activeUsers, nodesTotal, nodesEnabled)
	if failed > 0 {
		logx.Warnf("jobs", "%d background jobs are queued, %d failed for good (see the jobs table)", pending, failed)
	} else {
		logx.Infof("jobs", "%d background jobs queued", pending)
	}
	if !app.NodeClientReady {
		logx.Warnf("nodes", "Node certificates are missing; nodes cannot be reached until keygen data exists")
	}

	switch {
	case system.IsRunningInDocker():
		logx.Infof("update", "In-panel updates are off in Docker; update with docker compose pull")
	case system.UpdateHelperInstalled():
		logx.Infof("update", "In-panel updates available (gowave-update.path installed)")
	default:
		logx.Infof("update", "In-panel updates unavailable: the update helper is not installed (gowave service install)")
	}
}

func valueOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// staticDirs are searched in order for the frontend build.
var staticDirs = []string{"./frontend/dist", "./dist", "../frontend/dist", "./static", "/opt/gowave/frontend/dist", "/opt/gowave/dist"}

// App holds the HTTP router and the background workers. Construction has no
// side effects so tests can inspect routes; Start launches the workers.
type App struct {
	Router http.Handler
	// StaticDir is the frontend build being served, empty when none was found.
	StaticDir string
	// NodeClientReady is false when no node certificates exist yet.
	NodeClientReady bool
	start           func(ctx context.Context)
	wait            func(timeout time.Duration)
}

// Start launches the scheduler, job workers and node health checks; they stop
// when ctx is cancelled.
func (a *App) Start(ctx context.Context) { a.start(ctx) }

// NewApp wires services and registers every route once.
func NewApp(cfg *config.Config, db *gorm.DB) *App {
	scheduler := cron.New(db)
	scheduler.SetConfig(cfg)

	authHandler := auth.NewHandler(db, cfg.AppSecret, cfg.JWTLifetime)
	oauthHandler := auth.NewOAuthHandler(db, cfg.AppSecret, cfg.JWTLifetime, cfg.PanelBasePath)
	users.SetShortUUIDLength(cfg.ShortUUIDLength)
	users.SetSubPublicDomain(cfg.SubPublicDomain)
	notifier, err := notify.New(cfg)
	if err != nil {
		// Like upstream, an invalid notifications config stops startup.
		logx.Errorf("config", "Invalid notifications config: %v", err)
		os.Exit(1)
	}
	notify.SetDefault(notifier)
	userService := users.NewService(db)
	userHandler := users.NewHandler(userService, cfg.SubPublicDomain)
	keygenSvc := keygen.NewService(db)
	var nodeClient *nodes.Client
	if km, err := keygenSvc.GetMasterKeygen(); err == nil {
		nodeClient, _ = nodes.NewNodeClient([]byte(km.CACert), []byte(km.ClientCert), []byte(km.ClientKey), []byte(km.PrivKey), []byte(km.PubKey))
	}
	nodeService := nodes.NewService(db, nodeClient)
	nodeService.SetUsageOptions(nodes.UsageOptions{
		IgnoreBelowBytes: cfg.UserUsageIgnoreBelowBytes, DisableUserRecords: cfg.Service.DisableUserUsageRecords,
		PollInterval: cfg.NodeStatsPollInterval, Writers: cfg.UsageWriters,
	})
	workQueue := jobs.New(db)
	notifier.Register(workQueue)
	workQueue.Register("user-sync", nodeService.ApplyUserJob)
	workQueue.Register(jobs.UserSyncBulk, nodeService.ApplyUserBatchJob)
	workQueue.RegisterLongRunning("user-resync", 10*time.Minute, true, nodeService.ApplyUserResyncJob)
	workQueue.RegisterLongRunning("node-start", 5*time.Minute, true, nodeService.ApplyNodeJob)
	workQueue.Register("node-stop", nodeService.ApplyNodeJob)
	workQueue.Register("node-retire", nodeService.ApplyRetireJob)
	workQueue.Register("torrent-collect", nodeService.ApplyCollectJob)
	for _, kind := range []string{"plugin-sync", "plugin-exec", "connections-drop", "geocheck"} {
		workQueue.Register(kind, nodeService.ApplyCommandJob)
	}
	userService.RegisterBulkJobs(workQueue)
	userHandler.EnableAsyncBulk()
	userService.SetSyncer(nodeService)
	scheduler.SetSyncer(nodeService)
	scheduler.SetNodeFormatter(nodeService.EventData)
	nodeHandler := nodes.NewHandler(nodeService)
	cpService := configprofiles.NewService(db, nodeService)
	cpService.SetSyncer(nodeService)
	cpHandler := configprofiles.NewHandler(cpService)
	subHandler := subscription.NewHandler(db, cfg.SubPublicDomain, cfg.SubUserCacheSize, cfg.SubUserCacheTTL)
	metricsExporter := prometheus.NewExporter(db, nodeService)
	subHandler.SetDisableHistory(cfg.Service.DisableSrhRecords)
	sysHandler := system.NewHandler(db)

	squadsHandler := squads.NewHandler(db)
	subtemplatesHandler := subtemplates.NewHandler(db)
	tokensHandler := tokens.NewHandler(db, cfg.AppSecret)
	infrabillingHandler := infrabilling.NewHandler(db)
	authenticator := middleware.NewAuthenticator(cfg.AppSecret, db)
	sshHandler := nodessh.NewHandler(db, cfg.AppSecret, authenticator.Wrap)
	stubHandler := stubs.NewHandler(db, cfg.AppSecret, cfg.JWTLifetime, subHandler, nodeClient)
	stubHandler.SetSubPublicDomain(cfg.SubPublicDomain)
	stubHandler.SetConfig(cfg)
	stubHandler.SetClientSource(nodeService.Client)
	stubHandler.RegisterConnectionJobs(workQueue)
	sysHandler.OnRestored = func() {
		nodeService.ResetClient()
		go nodeService.SyncAllUsersToConnectedNodes()
	}

	r := chi.NewRouter()
	r.Use(chimiddleware.StripSlashes)
	r.Use(middleware.Cors())
	if cfg.HTTPLogging {
		r.Use(middleware.Logger)
	}
	r.Use(system.RouteCounterMiddleware)
	r.Use(middleware.ContractStatus)
	system.NewTools(db, cfg.AppSecret).Register(r)
	r.Get("/api/node-ssh/ws", sshHandler.Socket)

	r.Get("/api/system/health", sysHandler.GetHealth)
	r.Head("/api/system/health", sysHandler.GetHealth)
	r.Group(func(public chi.Router) {
		public.Use(middleware.BodyLimit(16 << 10))
		public.Get("/api/auth/status", authHandler.GetStatus)
		public.Head("/api/auth/status", authHandler.GetStatus)
		public.Post("/api/auth/login", authHandler.Login)
		public.Post("/api/auth/register", authHandler.Register)
		public.Get("/api/auth/passkey/authentication/options", stubHandler.GetPasskeyAuthOptions)
		public.Post("/api/auth/passkey/authentication/verify", stubHandler.VerifyPasskeyAuth)
		public.Post("/api/auth/oauth2/authorize", oauthHandler.Authorize)
		public.Post("/api/auth/oauth2/callback", oauthHandler.Callback)
		public.Post("/api/auth/oauth2/tg/callback", oauthHandler.Callback)
	})

	r.Get("/api/sub/{shortUuid}", subHandler.GetSubscription)
	r.Get("/api/sub/{shortUuid}/info", subHandler.GetSubscriptionInfo)
	r.Get("/api/sub/{shortUuid}/{clientType}", subHandler.GetSubscription)

	r.Group(func(protected chi.Router) {
		protected.Use(authenticator.Wrap)

		protected.Get("/api/system/metadata", sysHandler.GetMetadata)
		protected.Get("/api/system/updates/check", sysHandler.CheckUpdate)
		protected.Post("/api/system/updates/apply", sysHandler.ApplyUpdate)
		protected.Get("/api/system/updates/status", sysHandler.UpdateStatus)
		protected.Get("/api/tokens", tokensHandler.GetApiTokens)
		protected.Post("/api/tokens", tokensHandler.CreateApiToken)
		protected.Delete("/api/tokens/{uuid}", tokensHandler.DeleteApiToken)
		protected.Get("/api/tokens/scopes", tokensHandler.GetScopes)
		protected.Post("/api/tokens/ott", tokensHandler.GetOtt)

		protected.Get("/api/subscription-settings", sysHandler.GetSubscriptionSettings)
		protected.Patch("/api/subscription-settings", sysHandler.UpdateSubscriptionSettings)
		protected.Get("/api/system/stats", sysHandler.GetStats)
		protected.Get("/api/system/stats/bandwidth", sysHandler.GetBandwidthStats)
		protected.Get("/api/system/stats/nodes", sysHandler.GetNodesStatistics)
		protected.Get("/api/system/nodes/metrics", sysHandler.GetNodesMetrics)
		protected.Get("/api/system/stats/recap", sysHandler.GetRecap)
		protected.Get("/api/system/stats/http", sysHandler.GetHttpStats)
		protected.Get("/api/remnawave-settings", sysHandler.GetSettings)
		protected.Patch("/api/remnawave-settings", sysHandler.UpdateSettings)
		protected.Post("/api/system/actions/restore", sysHandler.RestoreBackup)

		protected.Get("/api/users", userHandler.GetUsers)
		protected.Get("/api/users/stream", userHandler.GetUsersStream)
		protected.Get("/api/users/tags", userHandler.GetTags)
		protected.Post("/api/users", userHandler.CreateUser)
		protected.Patch("/api/users", userHandler.PatchUser)
		protected.Post("/api/users/resolve", userHandler.ResolveUser)
		protected.Post("/api/users/actions/resolve", userHandler.ResolveUser)

		protected.Post("/api/users/bulk/all/extend-expiration-date", userHandler.BulkAllExtendExpirationDate)
		protected.Post("/api/users/bulk/all/reset-traffic", userHandler.BulkAllResetTraffic)
		protected.Post("/api/users/bulk/all/update", userHandler.BulkAllUpdate)
		protected.Post("/api/users/bulk/delete", userHandler.BulkDelete)
		protected.Post("/api/users/bulk/delete-by-status", userHandler.BulkDeleteByStatus)
		protected.Post("/api/users/bulk/extend-expiration-date", userHandler.BulkExtendExpirationDate)
		protected.Post("/api/users/bulk/reset-traffic", userHandler.BulkResetTraffic)
		protected.Post("/api/users/bulk/revoke-subscription", userHandler.BulkRevokeSubscription)
		protected.Post("/api/users/bulk/update", userHandler.BulkUpdate)
		protected.Post("/api/users/bulk/update-squads", userHandler.BulkUpdateSquads)

		protected.Get("/api/users/{userId}", userHandler.GetUser)
		protected.Patch("/api/users/{userId}", userHandler.UpdateUser)
		protected.Delete("/api/users/{userId}", userHandler.DeleteUser)
		protected.Get("/api/users/by-short-uuid/{shortUuid}", userHandler.GetUserByShortUuid)
		protected.Get("/api/users/by-username/{username}", userHandler.GetUserByUsername)
		protected.Get("/api/users/{userId}/accessible-nodes", userHandler.GetUserAccessibleNodes)
		protected.Get("/api/users/{userId}/subscription-request-history", userHandler.GetUserSubscriptionRequestHistory)
		protected.Post("/api/users/{userId}/actions/reset-traffic", userHandler.ResetTraffic)
		protected.Post("/api/users/{userId}/actions/enable", userHandler.EnableUser)
		protected.Post("/api/users/{userId}/actions/disable", userHandler.DisableUser)
		protected.Post("/api/users/{userId}/actions/extend", userHandler.ExtendUser)
		protected.Post("/api/users/{userId}/actions/revoke", userHandler.RevokeUser)

		protected.Get("/api/nodes", nodeHandler.GetNodes)
		protected.Get("/api/nodes/tags", nodeHandler.GetTags)
		protected.Get("/api/nodes/traffic-summary", nodeHandler.GetTrafficSummary)
		protected.Post("/api/nodes", nodeHandler.CreateNode)
		protected.Patch("/api/nodes", nodeHandler.PatchNode)
		protected.Get("/api/nodes/{uuid}", nodeHandler.GetNode)
		protected.Get("/api/nodes/{uuid}/logs", nodeHandler.GetNodeLogs)
		protected.Get("/api/nodes/{uuid}/updates", nodeHandler.GetNodeUpdates)
		protected.Post("/api/nodes/{uuid}/updates/apply", nodeHandler.ApplyNodeUpdate)
		protected.Patch("/api/nodes/{uuid}", nodeHandler.UpdateNode)
		protected.Delete("/api/nodes/{uuid}", nodeHandler.DeleteNode)
		protected.Post("/api/nodes/{uuid}/actions/enable", nodeHandler.EnableNode)
		protected.Post("/api/nodes/{uuid}/actions/disable", nodeHandler.DisableNode)
		protected.Post("/api/nodes/{uuid}/actions/reset-traffic", nodeHandler.ResetTraffic)
		protected.Post("/api/nodes/{uuid}/actions/restart", nodeHandler.RestartNode)
		protected.Post("/api/nodes/actions/restart-all", nodeHandler.RestartAllNodes)
		protected.Post("/api/nodes/actions/reorder", nodeHandler.ReorderNodes)
		protected.Post("/api/nodes/bulk-actions", nodeHandler.BulkActions)
		protected.Post("/api/nodes/bulk-actions/profile-modification", nodeHandler.BulkActions)
		protected.Post("/api/nodes/bulk-actions/update", nodeHandler.BulkActions)

		protected.Get("/api/hosts/tags", cpHandler.GetHostsTags)
		protected.Get("/api/hosts", cpHandler.GetHosts)
		protected.Post("/api/hosts", cpHandler.CreateHost)
		protected.Get("/api/hosts/{uuid}", cpHandler.GetHost)
		protected.Patch("/api/hosts", cpHandler.UpdateHost)
		protected.Delete("/api/hosts/{uuid}", cpHandler.DeleteHost)
		protected.Post("/api/hosts/preview", subHandler.PreviewHost)
		protected.Post("/api/hosts/actions/clone", cpHandler.CloneHost)
		protected.Post("/api/hosts/actions/reorder", cpHandler.ReorderHosts)
		protected.Post("/api/hosts/bulk/delete", cpHandler.BulkDeleteHosts)
		protected.Post("/api/hosts/bulk/disable", cpHandler.BulkDisableHosts)
		protected.Post("/api/hosts/bulk/enable", cpHandler.BulkEnableHosts)
		protected.Patch("/api/hosts/bulk/update", cpHandler.BulkUpdateHosts)

		cpHandler.RegisterTemplates(protected)
		protected.Get("/api/config-profiles/tags", cpHandler.GetConfigProfilesTags)
		protected.Patch("/api/config-profiles/tags", cpHandler.SetConfigProfilesTags)
		protected.Get("/api/config-profiles/inbounds", cpHandler.GetAllInbounds)
		protected.Get("/api/config-profiles", cpHandler.GetProfiles)
		protected.Post("/api/config-profiles", cpHandler.CreateConfigProfile)
		protected.Get("/api/config-profiles/{uuid}", cpHandler.GetConfigProfile)
		protected.Patch("/api/config-profiles", cpHandler.UpdateConfigProfile)
		protected.Patch("/api/config-profiles/{uuid}", cpHandler.UpdateConfigProfile)
		protected.Delete("/api/config-profiles/{uuid}", cpHandler.DeleteConfigProfile)
		protected.Post("/api/config-profiles/actions/reorder", cpHandler.ReorderConfigProfiles)
		protected.Get("/api/config-profiles/{uuid}/inbounds", cpHandler.GetProfileInbounds)
		protected.Get("/api/config-profiles/{uuid}/computed-config", cpHandler.GetComputedConfig)

		protected.Get("/api/internal-squads", squadsHandler.GetInternalSquads)
		protected.Post("/api/internal-squads", squadsHandler.CreateInternalSquad)
		protected.Get("/api/internal-squads/{uuid}", squadsHandler.GetInternalSquad)
		protected.Patch("/api/internal-squads", squadsHandler.UpdateInternalSquad)
		protected.Delete("/api/internal-squads/{uuid}", squadsHandler.DeleteInternalSquad)
		protected.Post("/api/internal-squads/actions/reorder", squadsHandler.ReorderInternalSquads)
		protected.Get("/api/internal-squads/tags", squadsHandler.GetInternalSquadsTags)
		protected.Patch("/api/internal-squads/tags", squadsHandler.SetInternalSquadsTags)
		protected.Get("/api/internal-squads/{uuid}/accessible-nodes", squadsHandler.GetInternalSquadAccessibleNodes)
		protected.Post("/api/internal-squads/{uuid}/bulk-actions/add-users", squadsHandler.SquadBulkAction)
		protected.Post("/api/internal-squads/{uuid}/bulk-actions/add-many-users", squadsHandler.SquadBulkAction)
		protected.Delete("/api/internal-squads/{uuid}/bulk-actions/remove-users", squadsHandler.SquadBulkAction)
		protected.Delete("/api/internal-squads/{uuid}/bulk-actions/remove-many-users", squadsHandler.SquadBulkAction)

		protected.Get("/api/external-squads", squadsHandler.GetExternalSquads)
		protected.Post("/api/external-squads", squadsHandler.CreateExternalSquad)
		protected.Get("/api/external-squads/{uuid}", squadsHandler.GetExternalSquad)
		protected.Patch("/api/external-squads", squadsHandler.UpdateExternalSquad)
		protected.Delete("/api/external-squads/{uuid}", squadsHandler.DeleteExternalSquad)
		protected.Post("/api/external-squads/actions/reorder", squadsHandler.ReorderExternalSquads)
		protected.Get("/api/external-squads/tags", squadsHandler.GetExternalSquadsTags)
		protected.Patch("/api/external-squads/tags", squadsHandler.SetExternalSquadsTags)
		protected.Post("/api/external-squads/{uuid}/bulk-actions/add-users", squadsHandler.SquadBulkAction)
		protected.Delete("/api/external-squads/{uuid}/bulk-actions/remove-users", squadsHandler.SquadBulkAction)

		protected.Get("/api/subscription-templates", subtemplatesHandler.GetAllTemplates)
		protected.Post("/api/subscription-templates", subtemplatesHandler.CreateTemplate)
		protected.Get("/api/subscription-templates/{uuid}", subtemplatesHandler.GetTemplateByUuid)
		protected.Patch("/api/subscription-templates", subtemplatesHandler.UpdateTemplate)
		protected.Delete("/api/subscription-templates/{uuid}", subtemplatesHandler.DeleteTemplate)
		protected.Post("/api/subscription-templates/actions/reorder", subtemplatesHandler.ReorderTemplates)
		protected.Get("/api/subscription-templates/tags", subtemplatesHandler.GetTemplateTags)
		protected.Patch("/api/subscription-templates/tags", subtemplatesHandler.SetTemplateTags)

		protected.Get("/api/subscription-page-configs", subtemplatesHandler.GetAllConfigs)
		protected.Post("/api/subscription-page-configs", subtemplatesHandler.CreateConfig)
		protected.Get("/api/subscription-page-configs/{uuid}", subtemplatesHandler.GetConfigByUuid)
		protected.Patch("/api/subscription-page-configs", subtemplatesHandler.UpdateConfig)
		protected.Delete("/api/subscription-page-configs/{uuid}", subtemplatesHandler.DeleteConfig)
		protected.Post("/api/subscription-page-configs/actions/clone", subtemplatesHandler.CloneConfig)
		protected.Post("/api/subscription-page-configs/actions/reorder", subtemplatesHandler.ReorderConfigs)
		protected.Get("/api/subscription-page-configs/tags", subtemplatesHandler.GetConfigTags)
		protected.Patch("/api/subscription-page-configs/tags", subtemplatesHandler.SetConfigTags)

		protected.Get("/api/infra-billing/providers", infrabillingHandler.GetProviders)
		protected.Post("/api/infra-billing/providers", infrabillingHandler.CreateProvider)
		protected.Get("/api/infra-billing/providers/{uuid}", infrabillingHandler.GetProvider)
		protected.Patch("/api/infra-billing/providers", infrabillingHandler.UpdateProvider)
		protected.Delete("/api/infra-billing/providers/{uuid}", infrabillingHandler.DeleteProvider)
		protected.Get("/api/infra-billing/nodes", infrabillingHandler.GetNodes)
		protected.Post("/api/infra-billing/nodes", infrabillingHandler.CreateNode)
		protected.Patch("/api/infra-billing/nodes", infrabillingHandler.UpdateNode)
		protected.Delete("/api/infra-billing/nodes/{uuid}", infrabillingHandler.DeleteNode)
		protected.Get("/api/infra-billing/history", infrabillingHandler.GetHistory)
		protected.Post("/api/infra-billing/history", infrabillingHandler.CreateHistory)
		protected.Delete("/api/infra-billing/history/{uuid}", infrabillingHandler.DeleteHistory)

		stubHandler.RegisterRoutes(protected)
	})

	_ = mime.AddExtensionType(".wasm", "application/wasm")
	_ = mime.AddExtensionType(".json", "application/json")
	_ = mime.AddExtensionType(".js", "application/javascript")

	var staticDir string
	candidates := staticDirs
	if cfg != nil && cfg.InstallDir != "" {
		candidates = append(candidates,
			filepath.Join(cfg.InstallDir, "frontend/dist"),
			filepath.Join(cfg.InstallDir, "dist"),
			filepath.Join(cfg.InstallDir, "static"),
		)
	}
	for _, dir := range candidates {
		if _, err := os.Stat(dir); err == nil {
			staticDir = dir
			break
		}
	}
	if staticDir != "" {
		spa := dashboardHandler(staticDir, cfg.PanelBasePath)
		r.Get("/*", spa.ServeHTTP)
		r.Head("/*", spa.ServeHTTP)
	}

	backgroundStopped := make(chan struct{})
	jobsStopped := make(chan struct{})
	waitCh := func(ch <-chan struct{}, deadline time.Time) {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return
		}
		timer := time.NewTimer(remaining)
		defer timer.Stop()
		select {
		case <-ch:
		case <-timer.C:
		}
	}
	waitForWriters := func(timeout time.Duration) {
		deadline := time.Now().Add(timeout)
		subHandler.WaitRequestWriters(timeout)
		waitCh(jobsStopped, deadline)
		waitCh(backgroundStopped, deadline)
	}
	backgroundWork := func(ctx context.Context) {
		var tasks sync.WaitGroup
		tasks.Go(func() { notifier.CheckTelegram(ctx) })
		if err := notify.Emit(db.WithContext(ctx), notify.Event{Name: "service.panel_started", Data: map[string]string{"panelVersion": strings.TrimPrefix(system.AppVersion, "v")}}); err != nil {
			logx.Errorf("notify", "panel_started notification: %v", err)
		}
		logx.Infof("scheduler", "Scheduler started: %s", strings.Join(scheduler.TaskNames(), ", "))
		tasks.Go(func() { scheduler.Start(ctx) })
		tasks.Go(func() { nodeService.StartHealthCheckLoop(ctx) })
		tasks.Go(nodeService.SyncAllUsersToConnectedNodes)
		tasks.Wait()
	}
	return &App{Router: r, StaticDir: staticDir, NodeClientReady: nodeClient != nil, wait: waitForWriters, start: func(ctx context.Context) {
		subHandler.StartRequestWriters(ctx)
		go runReplicaCacheListener(ctx, db, subHandler, authenticator)
		go func() {
			defer close(backgroundStopped)
			runBackgroundLeader(ctx, db, backgroundWork)
		}()
		jobWorkers := cfg.JobWorkers
		if jobWorkers == 0 {
			jobWorkers = config.DefaultJobWorkers
		}
		go func() {
			defer close(jobsStopped)
			workQueue.Start(ctx, jobWorkers)
		}()
		go nodeService.RunLiveMetricsRefresh(ctx)
		logx.Infof("jobs", "%d job workers started", jobWorkers)
		go metricsExporter.Run(ctx)
		if cfg.MetricsEnabled && cfg.MetricsPort != "" {
			go prometheus.Serve(ctx, net.JoinHostPort(cfg.AppHost, cfg.MetricsPort), prometheus.Handler(db, cfg.MetricsUser, cfg.MetricsPass))
		}
	}}
}
