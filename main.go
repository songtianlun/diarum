package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"github.com/songtianlun/diarum/internal/api"
	"github.com/songtianlun/diarum/internal/audit"
	"github.com/songtianlun/diarum/internal/auth"
	"github.com/songtianlun/diarum/internal/backup"
	"github.com/songtianlun/diarum/internal/config"
	"github.com/songtianlun/diarum/internal/embedding"
	"github.com/songtianlun/diarum/internal/geocode"
	"github.com/songtianlun/diarum/internal/holidays"
	"github.com/songtianlun/diarum/internal/logger"
	"github.com/songtianlun/diarum/internal/medialib"
	"github.com/songtianlun/diarum/internal/static"
	"github.com/songtianlun/diarum/internal/store"
	"github.com/songtianlun/diarum/internal/systems3"
	"github.com/songtianlun/diarum/internal/visits"
)

var startServer = func(e *echo.Echo, addr string) error {
	return e.Start(addr)
}

func getDataDir() string {
	if dataDir := os.Getenv("DIARUM_DATA_PATH"); dataDir != "" {
		return dataDir
	}
	if dataDir := os.Getenv("DIARIA_DATA_PATH"); dataDir != "" {
		return dataDir
	}
	return "./diarum_data"
}

func serveSPA(c echo.Context, fsys fs.FS) error {
	path := c.Request().URL.Path
	if strings.HasPrefix(path, "/api/") {
		return echo.ErrNotFound
	}
	path = filepath.Clean(path)
	if path == "." {
		path = "/"
	}
	path = strings.TrimPrefix(path, "/")
	file, err := fsys.Open(path)
	if err == nil {
		defer file.Close()
		stat, err := file.Stat()
		if err != nil {
			return err
		}
		if stat.IsDir() {
			file.Close()
			file, err = fsys.Open(filepath.Join(path, "index.html"))
			if err == nil {
				defer file.Close()
				stat, err = file.Stat()
				if err != nil {
					return err
				}
			}
		}
		if err == nil {
			http.ServeContent(c.Response(), c.Request(), stat.Name(), stat.ModTime(), file.(io.ReadSeeker))
			return nil
		}
	}
	indexFile, err := fsys.Open("index.html")
	if err != nil {
		return echo.ErrNotFound
	}
	defer indexFile.Close()
	stat, err := indexFile.Stat()
	if err != nil {
		return err
	}
	http.ServeContent(c.Response(), c.Request(), "index.html", stat.ModTime(), indexFile.(io.ReadSeeker))
	return nil
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(args []string, stdout io.Writer) error {
	command := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command = args[0]
		args = args[1:]
	}
	if command == "version" {
		_, err := fmt.Fprintf(stdout, "%s version %s\n", Name, Version)
		return err
	}
	if command == "users" {
		return runUsers(args, stdout)
	}
	if command == "help" {
		_, err := fmt.Fprint(stdout, usage)
		return err
	}
	if command != "serve" {
		return fmt.Errorf("unknown command: %s (run '%s help')", command, Name)
	}

	serveFlags := flag.NewFlagSet("serve", flag.ExitOnError)
	dataDir := serveFlags.String("data-dir", getDataDir(), "the directory to store application data")
	httpAddr := serveFlags.String("http", ":8090", "HTTP listen address")
	if err := serveFlags.Parse(args); err != nil {
		return err
	}

	appStore, err := store.Open(*dataDir)
	if err != nil {
		return err
	}
	defer appStore.Close()

	absDataDir, err := filepath.Abs(appStore.DataDir)
	if err != nil {
		log.Printf("Data directory: %s", appStore.DataDir)
	} else {
		log.Printf("Data directory: %s", absDataDir)
	}

	vectorDB, err := embedding.NewVectorDB(appStore.DataDir)
	if err != nil {
		log.Printf("Warning: Failed to initialize vector database: %v", err)
	}
	var embeddingService *embedding.EmbeddingService
	if vectorDB != nil {
		embeddingService = embedding.NewEmbeddingService(appStore, vectorDB)
	}

	configService := config.NewConfigService(appStore)
	authService := auth.NewService(appStore)
	oidcProvider, err := configureAuth(authService, appStore.AuthSecret, os.Environ(), os.LookupEnv, os.ReadFile)
	if err != nil {
		return err
	}

	// The audit trail is best effort: if its directory cannot be created the
	// app still runs, just without recording.
	// The system S3 services an admin manages (Admin → S3 storage); user
	// images, user backups and the log archives can each choose one offered
	// for that use.
	systemS3 := systems3.New(appStore, nil)
	appStore.SystemImageS3 = api.SystemImageS3(systemS3)

	audit.RemoveLegacy(appStore.DataDir)
	auditLog, err := audit.New(appStore.DataDir, audit.Options{Settings: appStore, SystemS3: systemS3.Func(systems3.UseLogs, systems3.FolderAudit)})
	if err != nil {
		logger.Error("[AUDIT] !!! audit logging disabled: %v", err)
	} else {
		defer auditLog.Close()
		auditLog.StartScheduler()
		log.Printf("Audit logs: %s", audit.Dir(appStore.DataDir))
	}

	// Diary visit tracking keeps its own database; like the audit trail it
	// is best effort and the app runs without it.
	visitOpts := visits.Options{Settings: appStore, SystemS3: systemS3.Func(systems3.UseLogs, systems3.FolderVisits)}
	if auditLog != nil {
		visitOpts.SharedS3 = func() backup.S3Config {
			cfg, _ := auditLog.ArchiveTarget()
			return cfg
		}
	}
	visitTracker, err := visits.New(appStore.DataDir, visitOpts)
	if err != nil {
		logger.Error("[Visits] visit tracking unavailable: %v", err)
	} else {
		defer visitTracker.Close()
		visitTracker.StartScheduler()
	}
	stopSignals := flushAuditOnSignal(auditLog, visitTracker.Close)
	defer stopSignals()

	geocoder, err := geocode.New(os.Getenv("DIARUM_GEOCODER_URL"))
	if err != nil {
		// Check-ins work without addresses.
		logger.Error("[checkins] address look-ups are off: %v", err)
	}

	e := echo.New()
	// The audit middleware sits outside Recover so panics are recorded as
	// the 500s they turn into; visit tracking likewise.
	e.Use(api.AuditMiddleware(auditLog))
	e.Use(api.VisitMiddleware(visitTracker, appStore))
	e.Use(middleware.Recover())
	e.Use(middleware.Logger())

	authMiddleware := authService.Middleware
	onDiaryChanged := func(userID string) {
		enabled, _ := configService.GetBool(userID, "ai.enabled")
		if !enabled || embeddingService == nil {
			return
		}
		go func() {
			timeout := 5 * time.Minute
			if userTimeout := configService.GetAIRequestTimeout(userID); userTimeout > timeout {
				timeout = userTimeout
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			logger.Info("[AutoVectorBuild] triggered for user: %s", userID)
			result, err := embeddingService.BuildIncrementalVectors(ctx, userID)
			if err != nil {
				logger.Error("[AutoVectorBuild] failed for user %s: %v", userID, err)
				return
			}
			logger.Info("[AutoVectorBuild] completed for user %s: %d built, %d failed", userID, result.Success, result.Failed)
		}()
	}

	api.RegisterAuthRoutes(e, appStore, authService)
	api.RegisterOIDCRoutes(e, appStore, authService, oidcProvider)
	api.RegisterDiaryRoutes(e, appStore, authMiddleware, onDiaryChanged)
	api.RegisterSyncRoutes(e, appStore, authMiddleware, onDiaryChanged)
	api.RegisterMediaRoutes(e, appStore, authMiddleware)
	api.RegisterDayRoutes(e, appStore, authMiddleware)
	api.RegisterCheckinRoutes(e, appStore, authMiddleware, geocoder)
	holidayService := holidays.NewService(appStore)
	holidayService.StartScheduler(context.Background())
	api.RegisterHolidayRoutes(e, holidayService, authMiddleware)
	api.RegisterAdminHolidayRoutes(e, holidayService, authMiddleware)
	mediaLibrary := medialib.New(appStore, auditLog)
	appStore.MediaEvent = mediaLibrary.OnStoreEvent
	api.RegisterMediaLibraryRoutes(e, appStore, authMiddleware, mediaLibrary)
	mediaLibrary.Start(context.Background())
	photoLocator := medialib.NewLocator(appStore)
	api.RegisterMediaMapRoutes(e, appStore, authMiddleware, photoLocator)
	photoLocator.Start(context.Background())
	api.RegisterImageUploadRoutes(e, appStore, authMiddleware, systemS3)
	api.RegisterSettingsRoutes(e, appStore, authMiddleware)
	api.RegisterMemosRoutes(e, appStore, authMiddleware, onDiaryChanged)
	api.RegisterAIRoutes(e, appStore, authMiddleware, embeddingService)
	api.RegisterExportImportRoutes(e, appStore, authMiddleware, embeddingService)
	backupService := backup.NewService(appStore, Version)
	backupService.OnRestored = onDiaryChanged
	backupService.SystemS3 = systemS3.Func(systems3.UseBackups, systems3.FolderUserBackups)
	backupScheduler := backup.NewScheduler(backupService)
	backupScheduler.Start(context.Background())
	api.RegisterBackupRoutes(e, appStore, authMiddleware, backupService, backupScheduler, systemS3)
	api.RegisterCheveretoRoutes(e, appStore, authMiddleware)
	api.RegisterImageProxyRoutes(e, appStore, authMiddleware)
	api.RegisterPublicRoutes(e, appStore)
	api.RegisterMCPRoutes(e, appStore, Version)
	api.RegisterAdminRoutes(e, appStore, authMiddleware, auditLog, Version, systemS3)
	api.RegisterVisitRoutes(e, appStore, authMiddleware, visitTracker)
	api.RegisterAdminVisitRoutes(e, appStore, authMiddleware, visitTracker, systemS3)
	api.RegisterAdminS3Routes(e, authMiddleware, systemS3, appStore, auditLog, visitTracker)
	api.RegisterVersionRoutes(e, Version, Name)
	if logger.GetLevel() <= logger.LevelDebug {
		api.RegisterOpenAPIRoutes(e, Version, Name)
		logger.Info("[Docs] OpenAPI docs enabled in debug mode at /api/docs and /api/v1/docs")
	}

	staticFS, err := static.GetFS()
	if err != nil {
		log.Printf("Warning: Failed to get embedded static files: %v", err)
	} else {
		e.GET("/*", func(c echo.Context) error { return serveSPA(c, staticFS) })
	}

	if err := startServer(e, *httpAddr); err != nil && err != http.ErrServerClosed {
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
	return nil
}

// configureAuth applies the sign-in settings from the environment: who may
// register, who may use a password, and the identity provider, if any. It
// returns a nil provider when single sign-on is not configured, and an error
// (which stops the server) when the settings are incomplete or invalid.
func configureAuth(authService *auth.Service, authSecret []byte, environ []string, lookup func(string) (string, bool), readFile func(string) ([]byte, error)) (*auth.OIDC, error) {
	if unknown := auth.UnknownOIDCSettings(environ); len(unknown) > 0 {
		return nil, fmt.Errorf("unknown single sign-on setting(s): %s", strings.Join(unknown, ", "))
	}
	getenv := func(key string) string {
		value, _ := lookup(key)
		return value
	}
	oidcConfig, err := auth.OIDCConfigFromEnv(lookup, readFile)
	if err != nil {
		return nil, err
	}
	if authService.Policy, err = auth.PolicyFromEnv(getenv, oidcConfig != nil); err != nil {
		return nil, err
	}
	if oidcConfig == nil {
		return nil, nil
	}
	provider, err := auth.NewOIDC(*oidcConfig, authSecret)
	if err != nil {
		return nil, err
	}
	if !provider.SecureCookies() {
		log.Printf("Warning: DIARUM_OIDC_REDIRECT_URL is plain http; sign-in cookies can be read or planted by anyone on the network or a neighbouring site")
	}
	if len(oidcConfig.AllowedGroups) > 0 {
		log.Printf("Single sign-on: %s (%s), groups %s", oidcConfig.Name, oidcConfig.Issuer, strings.Join(oidcConfig.AllowedGroups, ", "))
	} else {
		log.Printf("Single sign-on: %s (%s), no group limit", oidcConfig.Name, oidcConfig.Issuer)
	}
	return provider, nil
}

// flushAuditOnSignal writes out merged audit entries (and runs closers, such
// as the visit tracker's) when the process is asked to stop, then lets the signal take its usual effect.
func flushAuditOnSignal(auditLog *audit.Logger, closers ...func()) func() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		if sig := awaitStopSignal(signals, done, auditLog, closers...); sig != nil {
			signal.Stop(signals)
			resendSignal(sig)
		}
	}()
	return func() {
		signal.Stop(signals)
		close(done)
	}
}

// awaitStopSignal blocks until a signal arrives (running closers, flushing
// the audit log and returning it) or done is closed (returning nil).
func awaitStopSignal(signals <-chan os.Signal, done <-chan struct{}, auditLog *audit.Logger, closers ...func()) os.Signal {
	select {
	case sig := <-signals:
		for _, closer := range closers {
			closer()
		}
		auditLog.Close()
		return sig
	case <-done:
		return nil
	}
}

var resendSignal = func(sig os.Signal) {
	if process, err := os.FindProcess(os.Getpid()); err == nil && process.Signal(sig) == nil {
		return
	}
	os.Exit(1)
}
