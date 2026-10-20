package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"core/internal/api"
	"core/internal/db"
	"core/internal/intel"
	"core/internal/monitor"

	"github.com/getsentry/sentry-go"
	sentryhttp "github.com/getsentry/sentry-go/http"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func envFloat(key string, def float64) float64 {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

// initSentry starts error reporting when SENTRY_DSN is set; calling it again
// replaces the client with the new options.
func initSentry(environment string, tracesSampleRate float64) bool {
	dsn := os.Getenv("SENTRY_DSN")
	if dsn == "" {
		return false
	}
	if err := sentry.Init(sentry.ClientOptions{
		Dsn:              dsn,
		Environment:      environment,
		SendDefaultPII:   false,
		AttachStacktrace: true,
		EnableTracing:    true,
		TracesSampleRate: tracesSampleRate,
		EnableLogs:       true,
	}); err != nil {
		slog.Error("sentry.Init failed", "err", err)
		return false
	}
	slog.Info("Sentry initialized", "environment", environment)
	return true
}

func envBool(key string, def bool) bool {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		slog.Warn("invalid boolean environment value; using safe default", "key", key, "err", err)
		return def
	}
	return value
}

func validateRequiredSecret(name, value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return fmt.Errorf("%s is required but not set", name)
	}
	if len(value) < 8 {
		return fmt.Errorf("%s must be at least 8 characters", name)
	}
	if strings.Contains(strings.ToLower(value), "changethisinproduction") {
		return fmt.Errorf("%s uses the insecure default value", name)
	}
	return nil
}

func main() {
	// Deployment validation must not initialize databases, telemetry or workers.
	if len(os.Args) > 1 {
		if len(os.Args) == 2 && os.Args[1] == "--configuration-preflight" {
			if err := configurationPreflight(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println("vidi-configuration-preflight-v1")
			return
		}
		if len(os.Args) != 2 || os.Args[1] != "--compliance-preflight" {
			fmt.Fprintln(os.Stderr, "unsupported command")
			os.Exit(64)
		}
		if err := api.ValidateIOSComplianceConfiguration(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("iOS compliance encryption configuration is valid")
		return
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "core")
	slog.SetDefault(logger)

	sentryEnvironment, sentryRate := os.Getenv("SENTRY_ENVIRONMENT"), envFloat("SENTRY_TRACES_SAMPLE_RATE", 0.1)
	if initSentry(sentryEnvironment, sentryRate) {
		defer sentry.Flush(2 * time.Second)
	}

	if err := api.InitializeIntegrityDecoder(envBool("PLAY_INTEGRITY_REQUIRED", false)); err != nil {
		slog.Error("invalid Play Integrity configuration — refusing to start", "err", err)
		os.Exit(1)
	}

	if err := db.Init(); err != nil {
		slog.Error("failed to initialize database", "err", err)
		os.Exit(1)
	}
	if err := db.InitNanoMDM(); err != nil {
		slog.Error("failed to initialize NanoMDM reader database", "err", err)
		db.Pool.Close()
		os.Exit(1)
	}

	for _, secret := range []struct {
		name  string
		value string
	}{
		{"SECRET_KEY", os.Getenv("SECRET_KEY")},
		{"INTERNAL_API_KEY", os.Getenv("INTERNAL_API_KEY")},
		{"DNS_API_KEY", os.Getenv("DNS_API_KEY")},
		{"NANOMDM_WEBHOOK_KEY", os.Getenv("NANOMDM_WEBHOOK_KEY")},
	} {
		if err := validateRequiredSecret(secret.name, secret.value); err != nil {
			slog.Error("invalid secret configuration — refusing to start", "err", err)
			os.Exit(1)
		}
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())

	api.StartRuntimeSettingsRefresh(bgCtx)
	if environment, rate := api.SentrySettings(sentryEnvironment, sentryRate); environment != sentryEnvironment || rate != sentryRate {
		initSentry(environment, rate)
	}

	if err := api.ActivateIncidents(bgCtx); err != nil {
		slog.Error("incident cutover failed", "err", err)
		os.Exit(1)
	}
	api.StartIncidentWorker(bgCtx)
	api.StartDeviceOperationNotifications(bgCtx)
	api.StartRelayReconciler(bgCtx)
	api.StartRelayGuard(bgCtx)
	api.StartRelayDNSActivity(bgCtx)
	api.StartProfileIntegrityRefresh(bgCtx)
	api.StartAppHistoryRefresh(bgCtx)
	api.StartDatabaseCapacityMonitor(bgCtx)
	if err := api.StartIOSComplianceWorker(bgCtx); err != nil {
		slog.Error("iOS app compliance startup failed", "err", err)
		os.Exit(1)
	}
	monitor.Start(bgCtx)
	intel.StartCleanup(bgCtx)
	api.StartIntegrityCleanup(bgCtx.Done())
	api.StartRepairJobExpiry(bgCtx.Done())

	port := os.Getenv("PORT")
	if port == "" {
		port = "8002"
	}

	// Per-client rate limiting. Enroll is unauthenticated (token is the
	// credential) so it is keyed on the client IP; authenticated endpoints
	// are keyed on the device ID so a single stolen token cannot flood.
	enrollLimiter := api.NewIPRateLimiter(30, 60)           // 30 req/s burst 60 per source IP
	deviceLimiter := api.NewDeviceRateLimiter(120, 300)     // 120 req/s burst 300 per device ID
	complianceSecretLimiter := api.NewIPRateLimiter(0.1, 3) // six/minute, burst three per authenticated actor

	// Periodically evict idle limiter keys to bound memory.
	api.StartRateLimitPruning(enrollLimiter, 5*time.Minute, bgCtx.Done())
	api.StartRateLimitPruning(deviceLimiter, 5*time.Minute, bgCtx.Done())
	api.StartRateLimitPruning(complianceSecretLimiter, 5*time.Minute, bgCtx.Done())

	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(vidiRequestLogger)
	// Cross-origin dashboard API requests are allowed only for the exact
	// configured browser origins; WebSocket origin checking stays separate.
	r.Use(api.CORS)

	// /internal/dns-stream is a persistent WebSocket — must NOT have a timeout.
	r.Get("/internal/dns-stream", api.HandleDnsStream)

	r.Group(func(r chi.Router) {
		r.Use(middleware.Timeout(60 * time.Second))

		r.Get("/api/health", api.HandleHealth)
		r.Post("/api/internal/runner-health", api.WithRateLimit(api.RateLimitIP(enrollLimiter), api.HandleRunnerHealth))
		r.Get("/health", api.HandleHealth)
		r.Post("/api/dns/log", api.HandleDnsLog)
		r.Post("/api/mdm/event", api.HandleMdmEvent)
		r.Post("/api/mdm/app-remediation/delivery", api.HandleIOSAppRemediationDelivery)
		r.Post("/api/mdm/profile-repair/delivery", api.HandleIOSProfileRepairDelivery)
		r.Post("/api/mdm/secure-lock/delivery", api.HandleIOSLockDelivery)
		r.Post("/api/mdm/checkin", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleCheckin))
		r.Post("/api/mdm/checkin/screen-time", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleScreenTimeCheckin))
		r.Post("/api/mdm/checkin/apps", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleAppSnapshotCheckin))
		r.Post("/api/mdm/checkin/media-activity", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleMediaActivityCheckin))
		r.Put("/api/mdm/checkin/media-assets/{sha256}", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleMediaAssetCheckin))
		r.Post("/api/mdm/app-access", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleDeviceCreateAccess))
		r.Get("/api/mdm/app-access", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleDeviceAccessState))
		r.Post("/api/mdm/checkin/vpn-recovery", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleVPNRecoveryReport))
		r.Post("/api/mdm/checkin/dns-retry", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleDNSRetryReport))
		r.Post("/api/mdm/checkin/devmode", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleRetiredDevPortal))
		r.Post("/api/mdm/devportal/auth", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleRetiredDevPortal))
		r.Post("/api/mdm/devportal/passphrase", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleRetiredDevPortal))
		r.Post("/api/mdm/devportal/passkey", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleRetiredDevPortal))
		r.Post("/api/mdm/devportal/transactions", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleDevAuthTransaction))
		r.Post("/api/mdm/devportal/transactions/{transaction}/factors/{factor}/begin", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleDevAuthTransaction))
		r.Post("/api/mdm/devportal/transactions/{transaction}/factors/{factor}", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleDevAuthTransaction))
		r.Post("/api/mdm/devportal/close", api.HandleDevPortalClose)
		r.Get("/api/mdm/devportal/state", api.HandleDeviceDevState)
		r.Patch("/api/mdm/devportal/state", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleDeviceDevState))
		r.Post("/api/mdm/devportal/state", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleDeviceDevState))
		r.Post("/api/mdm/integrity/challenge", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleIntegrityChallenge))
		r.Post("/api/mdm/integrity/verify", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleIntegrityVerify))
		r.Get("/api/device/update-policy", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleDeviceUpdatePolicy))
		r.Get("/api/mdm/update-policy", api.WithRateLimit(api.RateLimitDevice(deviceLimiter), api.HandleDeviceUpdatePolicy))
		r.Get("/api/mdm/profile/{token}", api.HandleMdmProfile)
		r.Post("/internal/broadcast", api.HandleInternalBroadcast)
		r.Post("/internal/device/{id}/lock", api.HandleInternalDeviceLock)
		r.Post("/internal/device/{id}/unlock", api.HandleInternalDeviceUnlock)
		r.Post("/internal/device/{id}/invalidate-cache", api.HandleInternalInvalidateDeviceCache)
	})

	// ── Teacher-facing endpoints (JWT required) ────────────────────────────────
	r.Group(func(r chi.Router) {
		r.Use(middleware.Timeout(60 * time.Second))
		r.Use(api.RequireTeacher)

		r.Get("/api/teacher/dev-controls/policy", api.HandleDevAuthPolicy)
		r.Put("/api/teacher/dev-controls/policy", api.HandleDevAuthPolicy)
		r.Get("/api/teacher/devices/{id}/dev-controls", api.HandleRemoteDevState)
		r.Patch("/api/teacher/devices/{id}/dev-controls", api.HandleRemoteDevState)
		// Devices
		r.Get("/api/teacher/operations/lookup", api.HandleTeacherOperationLookup)
		r.Get("/api/teacher/operations/{operation_id}", api.HandleTeacherGetOperation)
		r.Get("/api/teacher/devices/{id}/operations", api.HandleTeacherDeviceOperations)
		r.Get("/api/teacher/devices", api.HandleTeacherListDevices)
		r.Get("/api/teacher/overview/screen-time", api.HandleTeacherOverviewScreenTime)
		r.Post("/api/teacher/overview/usage-refresh", api.HandleTeacherRefreshOverviewUsage)
		r.Get("/api/teacher/devices/{id}", api.HandleTeacherGetDevice)
		r.Get("/api/teacher/devices/{id}/protection", api.HandleTeacherProtection)
		r.Get("/api/teacher/devices/{id}/apps-summary", api.HandleTeacherAppsSummary)
		r.Get("/api/teacher/devices/{id}/apps/history", api.HandleTeacherAppHistory)
		r.Get("/api/teacher/devices/{id}/relay", api.HandleGetRelay)
		r.Put("/api/teacher/devices/{id}/relay", api.HandleSetRelay)
		r.Get("/api/teacher/devices/{id}/network-activity", api.HandleRelayActivity)
		r.Get("/api/teacher/relay/config", api.HandleRelayConfig)
		r.Put("/api/teacher/relay/config", api.HandleRelayConfig)
		r.Put("/api/teacher/devices/{id}", api.HandleTeacherUpdateDevice)
		r.Put("/api/teacher/devices/{id}/update-restriction", api.HandleTeacherSetUpdateRestriction)
		r.Delete("/api/teacher/devices/{id}", api.HandleTeacherDeleteDevice)
		r.Post("/api/teacher/devices/{id}/purge", api.HandleTeacherPurgeDevice)
		r.Post("/api/teacher/devices/{id}/lock", api.HandleTeacherLockDevice)
		r.Post("/api/teacher/devices/{id}/unlock", api.HandleTeacherUnlockDevice)
		r.Post("/api/teacher/devices/{id}/ios/refresh", api.HandleTeacherRefreshIOSStatus)
		r.Post("/api/teacher/devices/{id}/ios/apps/refresh", api.HandleTeacherRefreshIOSApps)
		r.Post("/api/teacher/devices/{id}/ios/reconcile", api.HandleTeacherReconcileIOSProfiles)
		r.Get("/api/teacher/devices/{id}/ios/apps", api.HandleTeacherListIOSApps)
		r.Get("/api/teacher/devices/{id}/ios/compliance", api.HandleIOSCompliance)
		r.Post("/api/teacher/devices/{id}/ios/remediations/{episode}/retry", api.HandleRetryIOSAppRemoval)
		r.Get("/api/teacher/ios-profile-repair", api.HandleIOSProfileRepairSetting)
		r.Put("/api/teacher/ios-profile-repair", api.HandleIOSProfileRepairSetting)
		r.Get("/api/teacher/devices/{id}/ios/profile-repair-setting", api.HandleIOSProfileRepairSetting)
		r.Put("/api/teacher/devices/{id}/ios/profile-repair-setting", api.HandleIOSProfileRepairSetting)
		r.Get("/api/teacher/devices/{id}/ios/profile-integrity", api.HandleIOSProfileIntegrity)
		r.Post("/api/teacher/devices/{id}/ios/profile-repair", api.HandleIOSProfileRepair)
		r.Get("/api/teacher/ios-app-remediation", api.HandleIOSAppRemediationSetting)
		r.Put("/api/teacher/ios-app-remediation", api.HandleIOSAppRemediationSetting)
		r.Get("/api/teacher/devices/{id}/ios/remediation-setting", api.HandleIOSAppRemediationSetting)
		r.Put("/api/teacher/devices/{id}/ios/remediation-setting", api.HandleIOSAppRemediationSetting)
		r.Post("/api/teacher/devices/{id}/ios/compliance/secret", api.WithRateLimit(api.RateLimitIOSComplianceSecret(complianceSecretLimiter), api.HandleIOSComplianceSecret))
		r.Get("/api/teacher/devices/{id}/screen-time", api.HandleTeacherGetScreenTime)
		r.Post("/api/teacher/devices/{id}/screen-time/requests", api.HandleTeacherCreateScreenTimeRequest)
		r.Post("/api/teacher/devices/{id}/vpn-recovery", api.HandleTeacherCreateVPNRecovery)
		r.Get("/api/teacher/devices/{id}/vpn-recovery", api.HandleTeacherGetVPNRecovery)
		r.Post("/api/teacher/devices/{id}/dns-retry", api.HandleTeacherCreateDNSRetry)
		r.Get("/api/teacher/devices/{id}/dns-retry", api.HandleTeacherGetDNSRetry)
		r.Get("/api/teacher/devices/{id}/user-switches", api.HandleTeacherGetUserSwitches)

		// Block rules
		r.Get("/api/teacher/blocks", api.HandleTeacherListBlocks)
		r.Post("/api/teacher/blocks", api.HandleTeacherCreateBlock)
		r.Delete("/api/teacher/blocks/{id}", api.HandleTeacherDeleteBlock)
		r.Get("/api/teacher/app-blocking", api.HandleTeacherListAppBlocking)
		r.Put("/api/teacher/app-blocking/rules", api.HandleTeacherUpsertAppBlockRule)

		r.Get("/api/teacher/access-requests", api.HandleTeacherListAccess)
		r.Post("/api/teacher/access-requests/{id}", api.HandleTeacherResolveAccess)

		// Category filtering
		r.Get("/api/teacher/categories", api.HandleTeacherListCategories)
		r.Put("/api/teacher/categories/{category}", api.HandleTeacherUpdateCategory)

		// Alerts
		r.Get("/api/teacher/incidents", api.HandleIncidentList)
		r.Get("/api/teacher/incidents/counts", api.HandleIncidentCounts)
		r.Get("/api/teacher/incidents/catalog", api.HandleIncidentCatalog)
		r.Get("/api/teacher/incidents/legacy", api.HandleLegacyIncidentHistory)
		r.Put("/api/teacher/incidents/locale", api.HandleIncidentLocale)
		r.Get("/api/teacher/incidents/preferences/{type}", api.HandleIncidentPreference)
		r.Put("/api/teacher/incidents/preferences/{type}", api.HandleIncidentPreference)
		r.Put("/api/teacher/incidents/mutes/{id}", api.HandleIncidentMute)
		r.Delete("/api/teacher/incidents/mutes/{id}", api.HandleIncidentMute)
		r.Get("/api/teacher/incidents/{id}", api.HandleIncidentDetail)
		r.Post("/api/teacher/incidents/{id}/acknowledge", api.HandleIncidentAcknowledge)
		r.Delete("/api/teacher/incidents/{id}", api.HandleIncidentDelete)
		r.Get("/api/teacher/system-incidents", api.HandleIncidentList)
		r.Get("/api/teacher/system-incidents/{id}", api.HandleIncidentDetail)
		r.Post("/api/teacher/system-incidents/{id}/acknowledge", api.HandleIncidentAcknowledge)
		r.Delete("/api/teacher/system-incidents/{id}", api.HandleIncidentDelete)
		r.Get("/api/teacher/alerts", api.HandleTeacherListAlerts)
		r.Put("/api/teacher/alerts/{id}", api.HandleTeacherUpdateAlert)

		// Maintenance mode
		r.Get("/api/teacher/maintenance", api.HandleTeacherGetMaintenance)
		r.Post("/api/teacher/maintenance", api.HandleTeacherSetMaintenance)

		// Android update policy (dev-only management)
		r.Get("/api/teacher/android-update-policy", api.HandleTeacherGetAndroidUpdatePolicy)
		r.Put("/api/teacher/android-update-policy", api.HandleTeacherSetAndroidUpdatePolicy)
	})

	// Enrollment — no auth; short-lived token is the credential
	r.Post("/api/mdm/enroll", api.WithRateLimit(api.RateLimitIP(enrollLimiter), api.HandleEnroll))

	r.Get("/api/ws", api.HandleWebSocket)

	sentryMiddleware := sentryhttp.New(sentryhttp.Options{
		Repanic: true,
	})

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           sentryMiddleware.Handle(r),
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	go func() {
		slog.Info("vidi-core starting", "port", port)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("server failed", "err", err)
			os.Exit(1)
		}
	}()

	// Graceful shutdown
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	slog.Info("shutting down vidi-core")
	bgCancel() // stop background workers
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		slog.Error("shutdown failed", "err", err)
	}
	slog.Info("closing database pool")
	db.NanoMDMPool.Close()
	db.Pool.Close()
}
