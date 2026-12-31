// @title           Gym Pulse API
// @version         1.0
// @description     REST API for the Gym Pulse workout tracking app.
// @host            localhost:8080
// @BasePath        /
// @securityDefinitions.apikey BearerAuth
// @in              header
// @name            Authorization
// @description     JWT Bearer token — prefix value with "Bearer "
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	// Embeds the IANA timezone database so time.LoadLocation resolves saved
	// training-profile zones in the runtime image, which ships no zoneinfo.
	_ "time/tzdata"

	"github.com/go-playground/validator/v10"
	"github.com/jackc/pgx/v5/pgxpool"

	_ "github.com/gym-pulse/gym-pulse-api/docs"
	"github.com/gym-pulse/gym-pulse-api/internal/config"
	"github.com/gym-pulse/gym-pulse-api/internal/dao"
	"github.com/gym-pulse/gym-pulse-api/internal/dbmigrate"
	"github.com/gym-pulse/gym-pulse-api/internal/handler"
	"github.com/gym-pulse/gym-pulse-api/internal/middleware"
	"github.com/gym-pulse/gym-pulse-api/internal/router"
	"github.com/gym-pulse/gym-pulse-api/internal/service"
)

// generationLedgerMargin is added to the generation timeout for the ledger's
// pending window and the server write timeout, covering repair and encoding.
const generationLedgerMargin = 10 * time.Second

func main() {
	// Load config.
	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load config", "error", err)
		os.Exit(1)
	}

	// Setup logger.
	var logLevel slog.Level
	switch cfg.LogLevel {
	case "debug":
		logLevel = slog.LevelDebug
	case "warn":
		logLevel = slog.LevelWarn
	case "error":
		logLevel = slog.LevelError
	default:
		logLevel = slog.LevelInfo
	}

	var slogHandler slog.Handler
	if cfg.Environment == "production" {
		slogHandler = slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel})
	} else {
		slogHandler = slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel})
	}
	logger := slog.New(slogHandler)
	slog.SetDefault(logger)

	// Development and test migrate as the schema owner before any request
	// pool opens; the request pools below may connect as the least-privilege
	// runtime role, which cannot run DDL. Staging and production never migrate
	// here: ./migrate (cmd/migrate) runs as the pre-deploy step and a failure
	// there aborts the deploy before this server starts.
	if !cfg.MigrateOnStart {
		logger.Info("skipping startup migrations; ./migrate owns them in this environment")
	} else {
		result, err := dbmigrate.Up(cfg.DatabaseMigrateURL, dbmigrate.DefaultSource)
		if err != nil {
			logger.Error("failed to run migrations", "error", err)
			os.Exit(1)
		}
		logger.Info("migrations complete", "version", result.Version, "changed", result.Changed)
	}

	// Connect to database.
	poolConfig, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		logger.Error("failed to parse database pool configuration", "error", err)
		os.Exit(1)
	}
	poolConfig.MaxConns = cfg.DatabaseMaxConns
	poolConfig.MinConns = cfg.DatabaseMinConns
	poolConfig.MaxConnLifetime = cfg.DatabaseMaxConnLifetime
	poolConfig.MaxConnIdleTime = cfg.DatabaseMaxConnIdleTime
	poolConfig.HealthCheckPeriod = cfg.DatabaseHealthCheckPeriod

	pool, err := pgxpool.NewWithConfig(context.Background(), poolConfig)
	if err != nil {
		logger.Error("failed to create connection pool", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := pool.Ping(context.Background()); err != nil {
		logger.Error("failed to ping database", "error", err)
		os.Exit(1) //nolint:gocritic // pool.Close defer intentionally skipped on fatal startup error
	}
	logger.Info("connected to database")

	// A release server never migrates, so nothing above proves the schema
	// matches this build. Refuse to serve on a schema that is behind or dirty:
	// the platform then keeps the previous deployment running.
	schemaVersion, err := dbmigrate.CheckCurrent(context.Background(), pool, dbmigrate.DefaultSource)
	if err != nil {
		logger.Error("database schema is not ready for this build", "error", err)
		os.Exit(1)
	}
	logger.Info("schema version verified", "version", schemaVersion)

	// Advisory locks must never consume the main query pool. A separate,
	// bounded pool prevents N concurrent deletion/avatar operations from
	// holding all N query connections while each waits for one more.
	lockPoolConfig, err := pgxpool.ParseConfig(cfg.DatabaseLockURL)
	if err != nil {
		logger.Error("failed to parse database lock pool configuration", "error", err)
		os.Exit(1)
	}
	lockPoolConfig.MaxConns = cfg.DatabaseLockMaxConns
	lockPoolConfig.MinConns = 0
	lockPoolConfig.MaxConnLifetime = cfg.DatabaseMaxConnLifetime
	lockPoolConfig.MaxConnIdleTime = cfg.DatabaseMaxConnIdleTime
	lockPoolConfig.HealthCheckPeriod = cfg.DatabaseHealthCheckPeriod

	lockPool, err := pgxpool.NewWithConfig(context.Background(), lockPoolConfig)
	if err != nil {
		logger.Error("failed to create database lock pool", "error", err)
		os.Exit(1)
	}
	defer lockPool.Close()

	if err := lockPool.Ping(context.Background()); err != nil {
		logger.Error("failed to ping database lock pool", "error", err)
		os.Exit(1)
	}

	// Create shared validator.
	v := validator.New()

	// Build dependency graph.
	templateRepo := dao.NewTemplateDAO(pool)
	logRepo := dao.NewLogDAO(pool)
	statsRepo := dao.NewStatsDAO(pool)
	settingsRepo := dao.NewSettingsDAO(pool)
	profileRepo := dao.NewProfileDAO(pool)
	bodyWeightRepo := dao.NewBodyWeightDAO(pool)
	exportRepo := dao.NewExportDAO(pool)
	workoutImportRepo := dao.NewWorkoutImportDAO(pool)
	exerciseCatalogRepo := dao.NewExerciseCatalogDAO(pool)
	planRepo := dao.NewPlanDAO(pool)
	trainingProfileRepo := dao.NewTrainingProfileDAO(pool)
	starterProgramRepo := dao.NewStarterProgramDAO(pool)
	programRepo := dao.NewProgramDAO(pool)
	scheduleRepo := dao.NewScheduleDAO(pool)
	workoutSessionRepo := dao.NewWorkoutSessionDAO(pool)
	performedSetRepo := dao.NewPerformedSetDAO(pool)
	participationRepo := dao.NewParticipationDAO(pool)
	sportActivityRepo := dao.NewSportActivityDAO(pool)
	mobilitySessionRepo := dao.NewMobilitySessionDAO(pool)
	kneeKitRepo := dao.NewKneeKitDAO(pool)
	healthExportRepo := dao.NewHealthExportDAO(pool)
	nutritionRepo := dao.NewNutritionDAO(pool)
	foodRepo := dao.NewFoodDAO(pool)
	foodEntryRepo := dao.NewFoodEntryDAO(pool)
	savedMealRepo := dao.NewSavedMealDAO(pool)
	prepRepo := dao.NewPrepDAO(pool)
	stretchLibraryRepo := dao.NewStretchLibraryDAO(pool)
	weekOffRepo := dao.NewWeekOffDAO(pool)
	weeklyChangeRepo := dao.NewWeeklyChangeDAO(pool)
	exerciseNoteRepo := dao.NewExerciseNoteDAO(pool)
	programRecapRepo := dao.NewProgramRecapDAO(pool)
	nutritionProfileRepo := dao.NewNutritionProfileDAO(pool)
	trainingBlockRepo := dao.NewTrainingBlockDAO(pool)
	programGenerationRepo := dao.NewProgramGenerationDAO(pool, cfg.ProgramGenerationTimeout+generationLedgerMargin)
	idempotencyRepo := dao.NewIdempotencyDAO(pool)
	trainingMutationRepo := dao.NewTrainingMutationDAO(pool)
	planTransitionRepo := dao.NewPlanTransitionDAO(pool)
	authUserRepo := dao.NewAuthUserDAO(pool)
	userOperationLocker := dao.NewUserOperationLocker(lockPool)

	templateSvc := service.NewTemplateService(templateRepo, v)
	logSvc := service.NewLogService(logRepo, templateRepo, v)
	statsSvc := service.NewStatsService(statsRepo, settingsRepo)
	settingsSvc := service.NewSettingsService(settingsRepo, v)
	var avatarStorage service.AvatarStorage
	var avatarDeleter service.AvatarDeleter
	if cfg.SupabaseURL != "" && cfg.SupabaseServiceRoleKey != "" {
		storage := service.NewSupabaseAvatarStorage(cfg.SupabaseURL, cfg.SupabaseServiceRoleKey, cfg.SupabaseAvatarBucket)
		avatarStorage = storage
		avatarDeleter = storage
	}
	profileSvc := service.NewProfileServiceWithUserBoundary(profileRepo, v, avatarStorage, authUserRepo, userOperationLocker)
	bodyWeightSvc := service.NewBodyWeightService(bodyWeightRepo, v)
	exportSvc := service.NewExportService(exportRepo)
	workoutImportSvc := service.NewWorkoutImportService(workoutImportRepo)
	exerciseCatalogSvc := service.NewExerciseCatalogService(exerciseCatalogRepo)
	planSvc := service.NewPlanService(planRepo, templateRepo, v)
	trainingProfileSvc := service.NewTrainingProfileService(trainingProfileRepo, trainingMutationRepo, v)
	programSvc := service.NewProgramService(starterProgramRepo, programRepo, trainingMutationRepo, idempotencyRepo, v)
	scheduleSvc := service.NewScheduleService(scheduleRepo, programRepo, trainingProfileRepo, workoutSessionRepo, performedSetRepo, participationRepo, trainingMutationRepo, idempotencyRepo, v)
	workoutSessionSvc := service.NewWorkoutSessionService(workoutSessionRepo, scheduleRepo, participationRepo, trainingProfileRepo, trainingMutationRepo, idempotencyRepo, v)
	participationSvc := service.NewParticipationService(scheduleSvc, participationRepo)
	sportActivitySvc := service.NewSportActivityService(sportActivityRepo, trainingProfileRepo)
	mobilitySessionSvc := service.NewMobilitySessionService(mobilitySessionRepo, trainingProfileRepo)
	kneeKitSvc := service.NewKneeKitService(kneeKitRepo, trainingProfileRepo)
	healthExportSvc := service.NewHealthExportService(healthExportRepo)
	nutritionSvc := service.NewNutritionService(nutritionRepo, trainingProfileRepo)
	if cfg.USDAFDCAPIKey == "" && (cfg.Environment == "staging" || cfg.Environment == "production") {
		logger.Warn("USDA_FDC_API_KEY is empty; food search answers from the catalog only")
	}
	usdaSource := service.NewUSDAFoodSource(cfg.USDAFDCBaseURL, cfg.USDAFDCAPIKey, nil)
	openFoodFactsSource := service.NewOpenFoodFactsSource(cfg.OpenFoodFactsBaseURL, cfg.FoodSourceUserAgent, nil)
	foodSvc := service.NewFoodService(foodRepo, foodEntryRepo, trainingProfileRepo, usdaSource, openFoodFactsSource)
	savedMealSvc := service.NewSavedMealService(savedMealRepo, trainingProfileRepo)
	// Claude writes prep drafts wherever a key is set; the service's own
	// engine writes them otherwise, and stands in whenever the provider
	// cannot (spec 051, part 3).
	prepProvider := service.PrepDraftProvider{}
	if cfg.PrepDraftUsesClaude() {
		prepProvider = service.PrepDraftProvider{
			Writer:  service.NewAnthropicPrepDraftWriter(cfg.AnthropicAPIKey, cfg.AnthropicBaseURL, cfg.PrepDraftModel, cfg.PrepDraftTimeout),
			Ledger:  dao.NewPrepDraftDAO(pool, cfg.PrepDraftTimeout+generationLedgerMargin),
			Model:   cfg.PrepDraftModel,
			Limit:   cfg.PrepDraftDailyLimit,
			Timeout: cfg.PrepDraftTimeout,
		}
	} else if cfg.PrepDraftProviderFallback {
		logger.Warn("PREP_DRAFT_PROVIDER=claude without ANTHROPIC_API_KEY; the engine writes prep drafts instead")
	}
	prepDraftSvc := service.NewPrepDraftService(nutritionRepo, nutritionProfileRepo, trainingProfileRepo, foodRepo, dao.NewPrepAcceptDAO(pool), prepProvider)
	prepSvc := service.NewPrepService(prepRepo, trainingProfileRepo, prepDraftSvc)
	stretchLibrarySvc := service.NewStretchLibraryService(stretchLibraryRepo)
	weekOffSvc := service.NewWeekOffService(weekOffRepo)
	weeklyChangeSvc := service.NewWeeklyChangeService(weeklyChangeRepo, v)
	exerciseNoteSvc := service.NewExerciseNoteService(exerciseNoteRepo)
	programRecapSvc := service.NewProgramRecapService(programRecapRepo)
	nutritionPlanSvc := service.NewNutritionPlanService(nutritionProfileRepo, foodRepo)
	trainingBlockSvc := service.NewTrainingBlockService(trainingBlockRepo, trainingProfileRepo)
	planTransitionSvc := service.NewPlanTransitionService(starterProgramRepo, programRepo, trainingProfileRepo, planTransitionRepo, v)
	// The rules engine serves drafts by default; the model path is opt-in (spec 016 FR-001).
	draftGenerator := service.NewRulesDraftGenerator()
	if cfg.ProgramGenerationUsesModel() {
		draftGenerator = service.NewAnthropicDraftGenerator(cfg.AnthropicAPIKey, cfg.AnthropicBaseURL, cfg.ProgramGenerationModel, cfg.ProgramGenerationTimeout)
	} else if cfg.ProgramGenerationProviderFallback {
		logger.Warn("PROGRAM_GENERATION_PROVIDER=model without ANTHROPIC_API_KEY; the rules engine serves drafts instead")
	}
	programGenerationSvc := service.NewProgramGenerationService(trainingProfileRepo, exerciseCatalogRepo, programGenerationRepo, draftGenerator, cfg.ProgramGenerationProvider, cfg.ProgramGenerationDailyLimit, cfg.ProgramGenerationModel)

	accountRepo := dao.NewAccountDAO(pool)
	var authDeleter service.AuthUserDeleter
	if cfg.SupabaseURL != "" && cfg.SupabaseServiceRoleKey != "" {
		authDeleter = service.NewSupabaseAdmin(cfg.SupabaseURL, cfg.SupabaseServiceRoleKey)
	}
	accountSvc := service.NewAccountService(accountRepo, avatarDeleter, authDeleter, userOperationLocker)

	templateHandler := handler.NewTemplateHandler(templateSvc)
	logHandler := handler.NewLogHandler(logSvc)
	statsHandler := handler.NewStatsHandler(statsSvc)
	settingsHandler := handler.NewSettingsHandler(settingsSvc)
	profileHandler := handler.NewProfileHandler(profileSvc)
	bodyWeightHandler := handler.NewBodyWeightHandler(bodyWeightSvc)
	exportHandler := handler.NewExportHandler(exportSvc)
	workoutImportHandler := handler.NewWorkoutImportHandler(workoutImportSvc)
	exerciseCatalogHandler := handler.NewExerciseCatalogHandler(exerciseCatalogSvc)
	planHandler := handler.NewPlanHandler(planSvc)
	accountHandler := handler.NewAccountHandler(accountSvc)
	readinessHandler := handler.NewReadinessHandler(pool)
	trainingProfileHandler := handler.NewTrainingProfileHandler(trainingProfileSvc)
	programHandler := handler.NewProgramHandler(programSvc)
	scheduleHandler := handler.NewScheduleHandler(scheduleSvc)
	workoutSessionHandler := handler.NewWorkoutSessionHandler(workoutSessionSvc)
	participationHandler := handler.NewParticipationHandler(participationSvc)
	sportActivityHandler := handler.NewSportActivityHandler(sportActivitySvc)
	mobilitySessionHandler := handler.NewMobilitySessionHandler(mobilitySessionSvc)
	kneeKitHandler := handler.NewKneeKitHandler(kneeKitSvc)
	healthExportHandler := handler.NewHealthExportHandler(healthExportSvc)
	nutritionHandler := handler.NewNutritionHandler(nutritionSvc)
	foodHandler := handler.NewFoodHandler(foodSvc)
	savedMealHandler := handler.NewSavedMealHandler(savedMealSvc)
	prepHandler := handler.NewPrepHandler(prepSvc).WithDrafts(prepDraftSvc, cfg.PrepDraftTimeout)
	nutritionPlanHandler := handler.NewNutritionPlanHandler(nutritionPlanSvc)
	stretchLibraryHandler := handler.NewStretchLibraryHandler(stretchLibrarySvc)
	weekOffHandler := handler.NewWeekOffHandler(weekOffSvc)
	weeklyChangeHandler := handler.NewWeeklyChangeHandler(weeklyChangeSvc)
	exerciseNoteHandler := handler.NewExerciseNoteHandler(exerciseNoteSvc)
	programRecapHandler := handler.NewProgramRecapHandler(programRecapSvc)
	trainingBlockHandler := handler.NewTrainingBlockHandler(trainingBlockSvc)
	planTransitionHandler := handler.NewPlanTransitionHandler(planTransitionSvc)
	programGenerationHandler := handler.NewProgramGenerationHandler(programGenerationSvc, cfg.ProgramGenerationTimeout)

	// Create router.
	// The request guard trusts a confirmed identity for a few seconds so a
	// screen's burst of requests costs one lookup; avatar uploads above keep
	// asking the database.
	activeUsers := middleware.NewActiveUserCache(authUserRepo, middleware.DefaultActiveUserCacheTTL)
	r := router.New(cfg, logger, activeUsers, templateHandler, logHandler, statsHandler, settingsHandler, profileHandler, bodyWeightHandler, exerciseCatalogHandler, planHandler, accountHandler, readinessHandler, trainingProfileHandler, programHandler, scheduleHandler, planTransitionHandler, workoutSessionHandler, participationHandler, sportActivityHandler, healthExportHandler, nutritionHandler, foodHandler, trainingBlockHandler, programGenerationHandler, exportHandler, mobilitySessionHandler, kneeKitHandler, workoutImportHandler, savedMealHandler, nutritionPlanHandler, stretchLibraryHandler, weekOffHandler, exerciseNoteHandler, programRecapHandler, weeklyChangeHandler, prepHandler)

	// Start server with graceful shutdown.
	// Program generation and prep drafts hold a response open for up to
	// their timeouts, so the server write timeout must exceed both; every
	// other route stays well inside the previous 15 s.
	writeTimeout := 15 * time.Second
	if generationWrite := cfg.ProgramGenerationTimeout + generationLedgerMargin; generationWrite > writeTimeout {
		writeTimeout = generationWrite
	}
	if draftWrite := cfg.PrepDraftTimeout + generationLedgerMargin; draftWrite > writeTimeout {
		writeTimeout = draftWrite
	}
	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		<-sigCh

		logger.Info("shutting down server")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := srv.Shutdown(ctx); err != nil {
			logger.Error("server shutdown error", "error", err)
		}
	}()

	if len(cfg.AllowedUserIDs) > 0 {
		logger.Info("access limited to ALLOWED_USER_IDS", "count", len(cfg.AllowedUserIDs))
	}
	logger.Info("server starting", "port", cfg.Port, "env", cfg.Environment)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		logger.Error("server error", "error", err)
		os.Exit(1)
	}
	logger.Info("server stopped")
}
