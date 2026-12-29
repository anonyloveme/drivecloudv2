// Copyright (C) 2026 @hoanganhblog
//
// This file is part of Drive, based on TeleCloud by @hoanganhblog.
// Licensed under the GNU Affero General Public License v3.0 (AGPL-3.0).

package main

import (
	"bufio"
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"telecloud/writers"
	"time"

	"github.com/google/uuid"

	"telecloud/api"
	"telecloud/config"
	"telecloud/database"
	"telecloud/migration"
	"telecloud/stageguard"
	"telecloud/tgclient"
	"telecloud/utils"
	"telecloud/ws"
)

//go:embed all:web-next/dist
var contentFS embed.FS

//go:embed all:web/templates all:web/static
var legacyContentFS embed.FS

var restartCh = make(chan struct{}, 1)

func restartApp() {
	log.Println("Restart trigger received...")
	// Small delay to allow HTTP response to be sent
	time.Sleep(500 * time.Millisecond)
	select {
	case restartCh <- struct{}{}:
	default:
	}
}

func executeRestart() {
	log.Println("Restarting Drive...")
	executable, err := os.Executable()
	if err != nil {
		log.Printf("Error getting executable path: %v. Exiting instead.", err)
		os.Exit(0)
	}

	if runtime.GOOS == "windows" {
		// syscall.Exec does not exist on Windows, so spawn a detached copy of
		// ourselves and let the current process exit. Phần SysProcAttr nằm trong
		// restart_windows.go / restart_unix.go vì CreationFlags chỉ có trên Windows.
		proc, err := os.StartProcess(executable, os.Args, &os.ProcAttr{
			Dir:   mustGetwd(),
			Env:   os.Environ(),
			Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
			Sys:   detachedProcAttr(),
		})
		if err != nil {
			log.Printf("Failed to spawn restarted process: %v. Exiting instead.", err)
			os.Exit(0)
		}
		log.Printf("Spawned new process (pid=%d), exiting old one.", proc.Pid)
		os.Exit(0)
	}

	err = syscall.Exec(executable, os.Args, os.Environ())
	if err != nil {
		log.Printf("Failed to restart app: %v. Exiting instead.", err)
		os.Exit(0)
	}
}

var (
	version = "v3.8.0"
	commit  = "none"
	date    = "unknown"
)

// mustGetwd returns the current working directory, falling back to "." so a
// restart never fails just because the cwd could not be resolved.
func mustGetwd() string {
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--updater-offline-preflight" {
		if updaterOfflineProbe() != nil {
			os.Exit(2)
		}
		return
	}

	// Fix environment variables for Termux/Android to ensure FFmpeg/YT-DLP work correctly
	fixTermuxEnvironment()

	authFlag := flag.Bool("auth", false, "Run the terminal authentication flow for a Userbot session")
	versionFlag := flag.Bool("version", false, "Show version information")
	resetPassFlag := flag.Bool("resetpass", false, "Reset admin username and password")
	preserveMigrationCleanup := flag.Bool("preserve-migration-cleanup", false, "Hold automatic cleanup and backup during migration acceptance")
	stagedReadiness := flag.Bool("staged-readiness", false, "Start verified V2 clone with all HTTP and bot intake closed until root-only promotion")
	flag.Parse()

	if *versionFlag {
		log.Printf("Drive %s (commit: %s, date: %s)\n", version, commit, date)
		waitExitOnWindows()
		return
	}

	if e := writers.InitFromEnv(); e != nil {
		fatalf("Writer control preflight failed: %v", e)
	}
	if writers.Managed() && (*authFlag || *resetPassFlag) {
		fatalf("Managed updater run cannot perform CLI auth/reset")
	}
	fmt.Printf("\n")
	fmt.Printf("  ╔╦╗┬─┐┌─┐┌─┐\n")
	fmt.Printf("   ║ ├┬┘├┤ └─┐\n")
	fmt.Printf("   ╩ ┴└─└─┘└─┘\n")
	fmt.Printf("  Drive %s - Powered by @hoanganhblog\n\n", version)
	log.Println("Drive is starting, please wait...")

	cfg, err := config.Load()
	if err != nil {
		fatalf("%v", err)
	}
	cfg.Version = version
	if *stagedReadiness {
		if *authFlag || *resetPassFlag {
			fatalf("Staged readiness cannot authenticate or reset admin.")
		}
		if err = stageguard.ValidatePlatformAndControlDir(); err != nil {
			fatalf("Staged readiness control preflight failed: %v", err)
		}
		if err = validateStagedConfig(cfg); err != nil {
			fatalf("Staged readiness clone preflight failed: %v", err)
		}
		if err = tgclient.ConfigureStagedReadiness(); err != nil {
			fatalf("Staged readiness initialization failed.")
		}
	}

	// Before creating key/DB directories or invoking any schema writes, authenticate
	// the existing key and encrypted SQLite records.
	keyCtx, keyCancel := context.WithTimeout(context.Background(), 30*time.Second)
	err = migration.PrepareStartupEncryption(keyCtx, cfg.DatabaseDriver, cfg.DatabasePath)
	keyCancel()
	if err != nil {
		fatalf("Startup encryption safety check failed: %v", err)
	}

	if cfg.DatabaseDriver == "sqlite" || cfg.DatabaseDriver == "" {
		// Ensure the directory for the SQLite database exists.
		dbDir := filepath.Dir(cfg.DatabasePath)
		if err := os.MkdirAll(dbDir, 0755); err != nil {
			cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("Warning: Could not create database directory: %v", err))
		}
	}

	if err := database.InitDB(cfg.DatabaseDriver, cfg.DatabasePath, cfg.DatabaseDSN); err != nil {
		fatalf("%v", err)
	}

	if err := database.MigrateEncryptV1(); err != nil {
		fatalf("Encryption migration failed: %v", err)
	}

	cfg.LoadFromDB(database.GetSetting)
	holdMigrationCleanup := *preserveMigrationCleanup || *stagedReadiness
	if review, e := database.MigrationReviewStatus(); e != nil || review.Files > 0 || review.UploadTasks > 0 || review.Receipts > 0 {
		holdMigrationCleanup = true
	}
	if holdMigrationCleanup {
		log.Println("Automatic cleanup is held for migration review.")
	}

	if *resetPassFlag {
		token := uuid.New().String()
		expiry := time.Now().Add(15 * time.Minute).Unix()
		database.SetSetting("admin_reset_token", token)
		database.SetSetting("admin_reset_expiry", fmt.Sprintf("%d", expiry))

		siteURL := database.GetSetting("site_url")
		if siteURL == "" {
			siteURL = "http://<your-domain-or-ip>"
		}

		log.Println("================================================================")
		log.Println("ADMIN PASSWORD RESET INITIATED")
		log.Printf("Please visit the following URL to reset your admin password:\n")
		log.Printf("%s/reset-admin?token=%s\n", siteURL, token)
		log.Println("This link will expire in 15 minutes.")
		log.Println("================================================================")
		waitExitOnWindows()
		return
	}

	if err := os.MkdirAll(cfg.TempDir, 0755); err != nil {
		cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("Warning: Could not create TempDir: %v", err))
	} else if !holdMigrationCleanup {
		// Startup cleanup: remove only old files in temp dir from previous sessions
		// to allow resumable uploads after server restart.
		now := time.Now()
		files, _ := os.ReadDir(cfg.TempDir)
		for _, f := range files {
			if !f.IsDir() {
				info, err := f.Info()
				if err == nil && now.Sub(info.ModTime()) > 24*time.Hour {
					os.Remove(filepath.Join(cfg.TempDir, f.Name()))
				}
			}
		}
	}
	if err := utils.InitCrypto(); err != nil {
		fatalf("%v", err)
	}
	utils.InitMedia(cfg.ThumbsDir)

	// Initialize WebAuthn (logic moved to api.InitWebAuthn for consistency)
	api.InitWebAuthn("", nil)

	if !holdMigrationCleanup {
		startCleanupTask(cfg)
		startTrashCleanupTask(cfg)
		startSessionCleanupTask()
	}
	// cancelCtx is used to signal the Telegram client to stop
	appCtx, cancelApp := context.WithCancel(context.Background())
	defer cancelApp()

	if !holdMigrationCleanup {
		tgclient.StartBackupTask(appCtx, cfg)
	}

	// Catch OS signals for graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)

	// Initialise the WebSocket hub with the app context so it shuts down gracefully
	ws.InitHub(appCtx)

	// Sub-folder for the SPA dist
	distFS, err := fs.Sub(contentFS, "web-next/dist")
	if err != nil {
		fatalf("Failed to create sub FS for web-next/dist: %v", err)
	}

	legacyFS, err := fs.Sub(legacyContentFS, "web")
	if err != nil {
		fatalf("Failed to create sub FS for legacy web/: %v", err)
	}

	tgErrCh := make(chan error, 1)
	var stagedLogGroupReady atomic.Bool
	var stagedControl *stageguard.ControlServer
	var stagedGate *stageguard.Gate
	var backupOperator *api.PrivateBackupOperator

	startTG := func(newCfg *config.Config) {
		if err := tgclient.InitClient(newCfg, *authFlag); err != nil {
			log.Printf("Telegram client init error: %v", err)
			return
		}
		tgclient.InitUploader(newCfg)
		go func() {
			tgErrCh <- tgclient.Run(appCtx, newCfg, func(ctx context.Context) error {
				var verifyErr error
				if *stagedReadiness {
					verifyErr = tgclient.VerifyStagedLogGroupReadOnly(ctx, newCfg)
				} else {
					verifyErr = tgclient.VerifyLogGroup(ctx, newCfg)
				}
				if verifyErr != nil {
					log.Printf("Warning: Log Group verification failed: %v", verifyErr)
					tgclient.SetSystemReady(false)
					stagedLogGroupReady.Store(false)
				} else if *stagedReadiness {
					stagedLogGroupReady.Store(true)
				}
				tgclient.SetInitializationDone(true)
				printStartupBox(newCfg)
				log.Println("Starting Drive on port " + newCfg.Port + "...")
				<-ctx.Done()
				return nil
			})
		}()
	}

	// Lazily open only on eligible authenticated admin use or private promotion.
	backupRef := api.NewSecureBackupRuntimeRef(appCtx, cfg)
	router, workerLife := api.SetupRouterWithWorkerLifecycle(cfg, distFS, legacyFS, startTG, restartApp, api.WorkerLifecycleOptions{Defer: *stagedReadiness, Backup: backupRef})

	adminUser := database.GetSetting("admin_username")
	var handler http.Handler = router
	if *stagedReadiness {
		if adminUser == "" || cfg.APIID == 0 || cfg.APIHash == "" || cfg.LogGroupID == "" {
			fatalf("Staged readiness requires existing configured admin and Telegram session; Setup Mode forbidden.")
		}
		gate, e := makeStagedGate(cfg, distFS, &stagedLogGroupReady, workerLife.Parked, workerLife.Activate)
		if e != nil {
			fatalf("Staged readiness gate failed.")
		}
		stagedGate = gate
		handler = gate.WrapHTTP(router)
		stagedControl, e = stageguard.StartControl(appCtx, gate)
		if e != nil {
			fatalf("Staged readiness private control failed: %v", e)
		}
		backupOperator, e = api.StartPrivateBackupOperator(appCtx, cfg, backupRef, gate.IsPromoted)
		if e != nil {
			log.Print("Private backup lifecycle unavailable; no transfer authority.")
		}
		log.Println("Staged readiness active: all public HTTP and bot intake closed; waiting for private root promotion.")
	}

	writers.ConfigureHooks(workerLife.IdleForUpdate, func() bool {
		return tgclient.IsAuthorized() && tgclient.IsRunning() && tgclient.IsSystemReady() && (stagedGate == nil || stagedGate.IsPromoted())
	})
	handler = writers.WrapHTTP(handler)
	if e := writers.StartControl(appCtx); e != nil {
		fatalf("Writer control startup failed: %v", e)
	}
	listenAddr := cfg.ListenAddr
	if listenAddr == "" {
		listenAddr = "0.0.0.0"
	}

	httpServer := &http.Server{
		Addr:    listenAddr + ":" + cfg.Port,
		Handler: handler,
	}
	if cfg.APIID == 0 || cfg.APIHash == "" || adminUser == "" {
		setupHost := listenAddr
		if setupHost == "0.0.0.0" || setupHost == "::" {
			setupHost = "YOUR_IP_OR_DOMAIN"
		}
		setupURL := fmt.Sprintf("http://%s:%s/setup", setupHost, cfg.Port)
		log.Printf("Setup is incomplete. Starting in Setup Mode. Please visit: %s", setupURL)
		log.Println("Starting Drive on port " + cfg.Port + "...")
	} else {
		startTG(cfg)
	}

	go func() {
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("HTTP server error: %v", err)
			if p, err := os.FindProcess(os.Getpid()); err == nil {
				p.Signal(syscall.SIGTERM)
			}
		}
	}()

	// Wait for shutdown signal or Telegram client to exit
	var exitCode int
	var shouldRestart bool
Loop:
	for {
		select {
		case sig := <-sigCh:
			log.Printf("Received signal: %v — initiating graceful shutdown...", sig)
			break Loop
		case <-restartCh:
			log.Println("Restart signal received — initiating graceful shutdown before restart...")
			shouldRestart = true
			break Loop
		case err := <-tgErrCh:
			if err != nil {
				if strings.Contains(err.Error(), "AUTH_REQUIRED") {
					log.Printf("Telegram session not authorized. App will remain in Maintenance Mode.")
					log.Println("Starting Drive on port " + cfg.Port + "...")
					continue
				}
				log.Printf("Telegram client exited with error: %v", err)
				adminUser := database.GetSetting("admin_username")
				if adminUser == "" {
					log.Println("Setup is incomplete. Keeping HTTP server alive for Web Setup.")
					continue
				}
				exitCode = 1
				break Loop
			}
		}
	}

	managedFenceStop := writers.Managed() && !writers.Admitted()
	var stopUncertain bool
	// Step 1: Gracefully shut down HTTP server (wait up to 15s for in-flight requests)
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer shutdownCancel()

	log.Println("Shutting down HTTP server...")
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		stopUncertain = true
		log.Printf("HTTP server forced to shut down: %v", err)
	} else {
		log.Println("HTTP server stopped cleanly.")
	}

	// Step 2: Cancel app context → signals Telegram client goroutine to exit
	if stagedControl != nil {
		stagedControl.Close()
		if stagedGate == nil || !stagedGate.IsPromoted() {
			cancelApp()
		}
		waitCtx, waitCancel := context.WithTimeout(context.Background(), 20*time.Second)
		if e := stagedControl.Wait(waitCtx); e != nil {
			log.Println("Staged promotion/control still pending; manual recovery required.")
			waitCancel()
			os.Exit(2)
		}
		waitCancel()
	}
	backupOperator.Close()
	opCtx, opCancel := context.WithTimeout(context.Background(), 20*time.Second)
	if e := backupOperator.Wait(opCtx); e != nil {
		opCancel()
		log.Print("Private backup operation did not finish; do not retry an unknown send.")
		os.Exit(2)
	}
	opCancel()
	if err := backupRef.Close(); err != nil {
		log.Print("Secure backup did not close cleanly; do not assume a recoverable backup.")
	}
	if workerLife.Drain != nil {
		workerCtx, cancelWorkers := context.WithTimeout(context.Background(), 30*time.Second)
		workerLife.Drain(workerCtx)
		if workerCtx.Err() != nil {
			stopUncertain = true
		}
		cancelWorkers()
	}
	cancelApp()
	tgclient.StopClient()

	// Step 3: Wait for Telegram client to finish (with timeout)
	select {
	case err := <-tgErrCh:
		if err != nil && !errors.Is(err, context.Canceled) {
			stopUncertain = true
			log.Println("Telegram client exited with an unverified stop.")
		} else {
			log.Println("Telegram client stopped.")
		}
	case <-time.After(10 * time.Second):
		stopUncertain = true
		log.Println("Telegram client did not stop in time; forcing exit.")
	}

	if *stagedReadiness {
		tgclient.DiscardUnpromotedStagedMain()
		waitCtx, waitCancel := context.WithTimeout(context.Background(), 15*time.Second)
		if e := tgclient.WaitStagedBotClients(waitCtx); e != nil {
			log.Println("Staged bot shutdown pending; manual recovery required.")
			waitCancel()
			os.Exit(2)
		}
		waitCancel()
	}
	// An admitted updater stop must join actual Telegram client loops, not
	// merely the wrapper Run, before reporting a clean process exit.
	if writers.Managed() {
		deadline := time.Now().Add(30 * time.Second)
		for !writers.RuntimeIdle() && time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
		}
		if !writers.RuntimeIdle() {
			log.Println("Telegram session runtime shutdown pending; manual recovery required.")
			os.Exit(2)
		}
	}
	// Step 4: Close database connection safely
	if err := database.CloseDB(); err != nil {
		stopUncertain = true
		log.Printf("Error closing database: %v", err)
	} else {
		log.Println("Database closed cleanly.")
	}

	// A host may accept a managed updater stop only when every component
	// joined and the DB closed cleanly. Uncertain completion forbids snapshot.
	if managedFenceStop && stopUncertain {
		log.Println("Managed shutdown could not be verified; refuse clean exit.")
		os.Exit(2)
	}
	log.Println("Drive shut down successfully.")
	if shouldRestart {
		executeRestart()
	} else {
		waitExitOnWindows()
		os.Exit(exitCode)
	}
}

func waitExitOnWindows() {
	if runtime.GOOS != "windows" {
		return
	}

	// Check if output is redirected (e.g. to a log file)
	// If it's not a character device, we're likely in a script or background task.
	if stats, _ := os.Stdout.Stat(); (stats.Mode() & os.ModeCharDevice) == 0 {
		return
	}

	fmt.Println("\n[!] Press Enter to exit...")
	bufio.NewReader(os.Stdin).ReadBytes('\n')
}

func fatalf(format string, v ...interface{}) {
	log.Printf(format, v...)
	waitExitOnWindows()
	os.Exit(1)
}

func printStartupBox(cfg *config.Config) {
	// Prepare data
	dbDisplay := cfg.DatabasePath
	if cfg.DatabaseDriver == "mysql" || cfg.DatabaseDriver == "postgres" {
		dsn := cfg.DatabaseDSN
		if strings.Contains(dsn, ":") && strings.Contains(dsn, "@") {
			parts := strings.SplitN(dsn, "@", 2)
			if len(parts) == 2 {
				userPass := parts[0]
				if strings.Contains(userPass, ":") {
					up := strings.SplitN(userPass, ":", 2)
					dsn = up[0] + ":****@" + parts[1]
				}
			}
		}
		dbDisplay = "MySQL (" + dsn + ")"
		if cfg.DatabaseDriver == "postgres" {
			dbDisplay = "postgreSQL (" + dsn + ")"
		}
	} else {
		dbDisplay = "SQLite (" + cfg.DatabasePath + ")"
	}

	ffmpegEnabled := cfg.FFMPEGPath != "disabled" && cfg.FFMPEGPath != "disable"
	ffmpegStatus := "Disabled"
	if ffmpegEnabled {
		ffmpegStatus = "Enabled"
	}

	ytdlpEnabled := cfg.YTDLPPath != "disabled" && cfg.YTDLPPath != "disable"
	if !ffmpegEnabled {
		ytdlpEnabled = false
	}
	ytdlpStatus := "Disabled"
	if ytdlpEnabled {
		ytdlpStatus = "Enabled"
	}

	proxyStatus := "Disabled"
	if cfg.ProxyURL != "" {
		proxyStatus = "Enabled"
	}

	torrentStatus := "Disabled"
	if cfg.TorrentEnabled {
		torrentStatus = "Enabled"
	}

	// Print table
	fmt.Println("  ┌──────────────────────────────────────────────────────────────────┐")
	fmt.Println("  │                      SYSTEM CONFIGURATION                        │")
	fmt.Println("  ├────────────────────────────┬─────────────────────────────────────┤")
	fmt.Printf("  │ %-26s │ %-35s │\n", "Service Port", cfg.Port)
	fmt.Printf("  │ %-26s │ %-35s │\n", "Database", truncateString(dbDisplay, 35))
	fmt.Printf("  │ %-26s │ %-35s │\n", "Upload Threads", fmt.Sprintf("%d", cfg.UploadThreads))
	fmt.Printf("  │ %-26s │ %-35s │\n", "Active Bot Pool", fmt.Sprintf("%d bots", tgclient.GetBotCount()))
	fmt.Printf("  │ %-26s │ %-35s │\n", "Max Part Size", utils.FormatBytes(cfg.MaxPartSize))
	fmt.Printf("  │ %-26s │ %-35s │\n", "Premium Status", fmt.Sprintf("%v", cfg.IsPremium))
	fmt.Println("  ├────────────────────────────┼─────────────────────────────────────┤")
	fmt.Printf("  │ %-26s │ %-35s │\n", "FFmpeg Support", ffmpegStatus)
	fmt.Printf("  │ %-26s │ %-35s │\n", "YouTube-DLP Support", ytdlpStatus)
	fmt.Printf("  │ %-26s │ %-35s │\n", "Torrent Support", torrentStatus)
	fmt.Printf("  │ %-26s │ %-35s │\n", "Proxy Connection", proxyStatus)
	fmt.Println("  └────────────────────────────┴─────────────────────────────────────┘")
	fmt.Println()

	// Print delayed warnings
	for _, w := range cfg.Warnings {
		log.Println("Warning: " + w)
	}
}

func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen-3] + "..."
}

// startSessionCleanupTask periodically deletes expired rows from the
// sessions and share_sessions tables so they don't grow unbounded and so
// stale tokens are evicted close to their actual expiry.
func startSessionCleanupTask() {
	go func() {
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		// Run once on boot to catch anything left over from the previous run.
		runOnce := func() {
			done, ok := writers.Acquire(writers.Maintenance)
			if !ok {
				return
			}
			defer done()
			if s, sh := database.CleanupExpiredSessions(); s > 0 || sh > 0 {
				log.Printf("[Sessions] cleaned %d expired session(s), %d expired share session(s)", s, sh)
			}
			if a := database.CleanupExpiredAudit(); a > 0 {
				log.Printf("[Audit] purged %d audit row(s) older than retention horizon", a)
			}
			if err := database.CaptureDriveStorage(time.Now()); err != nil {
				log.Print("[Home] storage history capture failed; will retry at next scheduled capture")
			}
		}
		runOnce()
		for range ticker.C {
			runOnce()
		}
	}()
}

func startCleanupTask(cfg *config.Config) {
	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		for range ticker.C {
			done, ok := writers.Acquire(writers.Maintenance)
			if !ok {
				continue
			}
			func() {
				defer done()
				now := time.Now()
				filepath.WalkDir(cfg.TempDir, func(path string, d os.DirEntry, err error) error {
					if err != nil || d.IsDir() {
						return nil
					}
					info, err := d.Info()
					if err != nil {
						return nil
					}
					if now.Sub(info.ModTime()) > 24*time.Hour {
						if idx := strings.Index(filepath.Base(path), "_"); idx != -1 {
							held, e := database.MigrationUploadProtected(filepath.Base(path)[:idx])
							if e != nil || held {
								return nil
							}
						}
						if err := os.Remove(path); err != nil {
							return nil
						}
						// Extract taskId from filename (taskId_filename)
						filename := filepath.Base(path)
						if idx := strings.Index(filename, "_"); idx != -1 {
							taskId := filename[:idx]
							database.DB.Exec("DELETE FROM upload_chunks WHERE task_id = ?", taskId)
							database.DB.Exec("DELETE FROM upload_tasks WHERE id = ?", taskId)
						}
					}
					return nil
				})
			}()
		}
	}()
}

func startTrashCleanupTask(cfg *config.Config) {
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			done, ok := writers.Acquire(writers.Maintenance)
			if !ok {
				continue
			}
			func() {
				defer done()
				var files []database.File
				if err := database.RODB.Select(&files, "SELECT * FROM files WHERE deleted_at IS NOT NULL AND deleted_at < ?", time.Now().AddDate(0, 0, -30)); err != nil {
					log.Print("[Trash] lookup failed")
					return
				}
				for _, item := range files {
					ids := []int{item.ID}
					if item.IsFolder {
						children, e := database.FolderDescendantIDs(item.Owner, database.JoinPath(item.Path, item.Filename))
						if e != nil {
							continue
						}
						ids = append(ids, children...)
					}
					result, e := database.DeleteOwnedFileIDs(ids, item.Owner, true)
					if e != nil {
						log.Print("[Trash] retained items pending review or failed transaction")
						continue
					}
					for _, p := range result.Thumbnails {
						if database.ThumbnailStillUnreferenced(p) {
							_ = os.Remove(p)
						}
					}
					if ids := database.FilterCommittedMessages(result.Messages); len(ids) > 0 {
						_ = tgclient.DeleteMessages(context.Background(), cfg, ids)
					}
					log.Print("[Trash] committed permanent deletion")
				}
			}()
		}
	}()
}

func fixTermuxEnvironment() {

	prefix := os.Getenv("PREFIX")
	if prefix == "" && runtime.GOOS == "android" {
		prefix = "/data/data/com.termux/files/usr"
	}

	if prefix != "" {
		binDir := filepath.Join(prefix, "bin")
		currentPath := os.Getenv("PATH")
		if !strings.Contains(currentPath, binDir) {
			os.Setenv("PATH", binDir+string(os.PathListSeparator)+currentPath)
		}

		libDir := filepath.Join(prefix, "lib")
		currentLD := os.Getenv("LD_LIBRARY_PATH")
		if !strings.Contains(currentLD, libDir) {
			newLD := libDir
			if currentLD != "" {
				newLD = libDir + string(os.PathListSeparator) + currentLD
			}
			os.Setenv("LD_LIBRARY_PATH", newLD)
		}

		if os.Getenv("TMPDIR") == "" {
			tmpDir := filepath.Join(prefix, "tmp")
			os.MkdirAll(tmpDir, 0755)
			os.Setenv("TMPDIR", tmpDir)
		}

		preload := filepath.Join(prefix, "lib", "libtermux-exec.so")
		if _, err := os.Stat(preload); err == nil {
			currentPreload := os.Getenv("LD_PRELOAD")
			if !strings.Contains(currentPreload, "libtermux-exec.so") {
				if currentPreload != "" {
					os.Setenv("LD_PRELOAD", preload+" "+currentPreload)
				} else {
					os.Setenv("LD_PRELOAD", preload)
				}
			}
		}
	}
}
