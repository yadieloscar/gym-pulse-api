package router

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	httpswagger "github.com/swaggo/http-swagger"

	"github.com/gym-pulse/gym-pulse-api/internal/config"
	"github.com/gym-pulse/gym-pulse-api/internal/handler"
	"github.com/gym-pulse/gym-pulse-api/internal/middleware"
)

func New(
	cfg *config.Config,
	logger *slog.Logger,
	activeUserChecker middleware.ActiveUserChecker,
	templateHandler *handler.TemplateHandler,
	logHandler *handler.LogHandler,
	statsHandler *handler.StatsHandler,
	settingsHandler *handler.SettingsHandler,
	profileHandler *handler.ProfileHandler,
	bodyWeightHandler *handler.BodyWeightHandler,
	exerciseCatalogHandler *handler.ExerciseCatalogHandler,
	planHandler *handler.PlanHandler,
	accountHandler *handler.AccountHandler,
	readinessHandler *handler.ReadinessHandler,
	trainingProfileHandler *handler.TrainingProfileHandler,
	programHandler *handler.ProgramHandler,
	scheduleHandler *handler.ScheduleHandler,
	planTransitionHandler *handler.PlanTransitionHandler,
	workoutSessionHandler *handler.WorkoutSessionHandler,
	participationHandler *handler.ParticipationHandler,
	sportActivityHandler *handler.SportActivityHandler,
	healthExportHandler *handler.HealthExportHandler,
	nutritionHandler *handler.NutritionHandler,
	foodHandler *handler.FoodHandler,
	trainingBlockHandler *handler.TrainingBlockHandler,
	programGenerationHandler *handler.ProgramGenerationHandler,
	exportHandler *handler.ExportHandler,
	mobilitySessionHandler *handler.MobilitySessionHandler,
	kneeKitHandler *handler.KneeKitHandler,
	workoutImportHandler *handler.WorkoutImportHandler,
	savedMealHandler *handler.SavedMealHandler,
	nutritionPlanHandler *handler.NutritionPlanHandler,
	stretchLibraryHandler *handler.StretchLibraryHandler,
	weekOffHandler *handler.WeekOffHandler,
	exerciseNoteHandler *handler.ExerciseNoteHandler,
	programRecapHandler *handler.ProgramRecapHandler,
	weeklyChangeHandler *handler.WeeklyChangeHandler,
	prepHandler *handler.PrepHandler,
) http.Handler {
	r := chi.NewRouter()

	// Global middleware.
	r.Use(middleware.RequestIDMiddleware)
	r.Use(middleware.ContractVersionMiddleware)
	r.Use(middleware.LoggingMiddleware(logger))
	// HSTS only where TLS is guaranteed; a local HTTP API must stay reachable.
	r.Use(middleware.SecurityHeaders(cfg.IsReleaseEnvironment()))
	r.Use(middleware.CORSMiddleware(cfg.AllowedOrigins))
	r.Use(chimiddleware.Recoverer)

	// Public routes.
	r.Get("/health", handler.HealthCheck)
	r.Get("/ready", readinessHandler.ServeHTTP)
	// The Swagger UI is a development aid. docs/CONTRACTS.md is the client
	// contract, so a publicly reachable environment has no reason to publish
	// the route inventory.
	if !cfg.IsReleaseEnvironment() {
		r.Get("/docs/*", httpswagger.WrapHandler)
	}

	// Authenticated routes.
	r.Group(func(r chi.Router) {
		r.Use(middleware.AuthMiddlewareWithConfig(middleware.AuthConfig{JWTSecret: cfg.SupabaseJWTSecret, JWKSURL: cfg.SupabaseJWKSURL, Issuer: cfg.SupabaseJWTIssuer, Audience: cfg.SupabaseJWTAudience}))

		// ALLOWED_USER_IDS keeps a pre-launch deployment private: a verified
		// token for anyone else gets 403 before any limiter or database work.
		r.Use(middleware.RequireAllowedUser(cfg.AllowedUserIDs))

		// Every authenticated route shares a per-user ceiling; costlier routes
		// add tighter limits below. It runs before the active-user lookup so a
		// flood does not reach the database.
		r.Use(middleware.RateLimitPerUser(middleware.DefaultUserLimit))

		// A cryptographically valid JWT may retry deletion cleanup after the
		// auth identity itself has already been removed. No other route gets
		// this exception.
		// The deletion also drops any cached proof that the identity exists.
		forgetter, _ := activeUserChecker.(middleware.ActiveUserForgetter)
		r.With(middleware.RateLimitPerUser(middleware.StorageBoundLimit), middleware.ForgetActiveUser(forgetter)).Delete("/api/v1/account", accountHandler.Delete)

		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireActiveUser(activeUserChecker))
			r.Route("/api/v1", func(r chi.Router) {
				// Goal-based training
				r.Get("/training-profile", trainingProfileHandler.Get)
				r.Put("/training-profile", trainingProfileHandler.Update)
				r.Get("/starter-programs", programHandler.ListStarters)
				// Program-draft generation: read-only, provider-backed, bounded per minute
				// here and per local day in the ledger.
				r.Get("/program-generation", programGenerationHandler.Status)
				r.With(middleware.RateLimitPerUser(middleware.ProgramGenerationLimit)).Post("/program-generation", programGenerationHandler.Generate)
				r.Route("/programs", func(r chi.Router) {
					r.Get("/", programHandler.List)
					r.Post("/", programHandler.Create)
					r.Post("/from-starter", programHandler.CloneStarter)
					r.Post("/adopt-legacy", programHandler.AdoptLegacy)
					r.Route("/{id}", func(r chi.Router) {
						r.Get("/", programHandler.Get)
						r.Put("/", programHandler.Update)
						r.Delete("/", programHandler.Delete)
						r.Get("/recap", programRecapHandler.Get)
					})
				})
				r.Get("/schedule", scheduleHandler.List)
				r.Group(func(r chi.Router) {
					r.Use(middleware.RateLimitPerUser(middleware.ScheduleRewriteLimit))
					r.Post("/schedule/materialize", scheduleHandler.Materialize)
					r.Post("/schedule/regenerate", scheduleHandler.Regenerate)
					r.Post("/schedule/recover", scheduleHandler.Recover)
					r.Post("/plan-transitions/preview", planTransitionHandler.Preview)
					r.Post("/plan-transitions/apply", planTransitionHandler.Apply)
				})
				r.Route("/scheduled-workouts/{id}", func(r chi.Router) {
					r.Patch("/", scheduleHandler.Patch)
					r.Delete("/", scheduleHandler.Delete)
					r.Put("/sets/{set_id}", scheduleHandler.PutSet)
					r.Patch("/sets/{set_id}/target", scheduleHandler.PatchSetTarget)
					r.Post("/extra-sets", scheduleHandler.AddExtra)
					r.Post("/exercises/{exercise_order}/swap", scheduleHandler.SwapExercise)
					r.Post("/exercises/{exercise_order}/skip", scheduleHandler.SkipExercise)
					r.Post("/exercises/{exercise_order}/remove-set", scheduleHandler.RemoveExerciseSet)
					r.Post("/complete", scheduleHandler.Complete)
					r.Post("/skip", scheduleHandler.Skip)
					r.Post("/unskip", scheduleHandler.Unskip)
					r.Post("/move", scheduleHandler.Move)
				})
				r.Route("/workout-sessions", func(r chi.Router) {
					r.Get("/", workoutSessionHandler.List)
					r.Post("/", workoutSessionHandler.Create)
					r.Route("/{id}", func(r chi.Router) {
						r.Get("/", workoutSessionHandler.Get)
						r.Patch("/", workoutSessionHandler.Patch)
					})
				})
				r.Get("/participation", participationHandler.List)
				r.Route("/sport-activities", func(r chi.Router) {
					r.Get("/", sportActivityHandler.List)
					r.Post("/", sportActivityHandler.Create)
					r.Get("/{id}", sportActivityHandler.Get)
					r.Post("/{id}/link", sportActivityHandler.Link)
					r.Post("/{id}/unlink", sportActivityHandler.Unlink)
					r.Put("/{id}/health-sessions", sportActivityHandler.SetHealthSessions)
					r.Delete("/{id}", sportActivityHandler.Delete)
				})
				r.Route("/mobility-sessions", func(r chi.Router) {
					r.Get("/", mobilitySessionHandler.List)
					r.Post("/", mobilitySessionHandler.Create)
					r.Get("/{id}", mobilitySessionHandler.Get)
					r.Delete("/{id}", mobilitySessionHandler.Delete)
				})
				// The athlete's own stretch moves and routines, one document.
				r.Get("/stretching/library", stretchLibraryHandler.Get)
				r.Put("/stretching/library", stretchLibraryHandler.Save)
				// Weeks the athlete took off, named by their Monday.
				r.Get("/weeks-off", weekOffHandler.List)
				r.Put("/weeks-off/{week_start}", weekOffHandler.Take)
				r.Delete("/weeks-off/{week_start}", weekOffHandler.End)
				r.Get("/weekly-changes", weeklyChangeHandler.List)
				r.Post("/weekly-changes", weeklyChangeHandler.Answer)
				r.Post("/weekly-changes/{id}/undo", weeklyChangeHandler.Undo)
				// The athlete's one short private note per exercise.
				r.Get("/exercise-notes", exerciseNoteHandler.List)
				r.Put("/exercise-notes", exerciseNoteHandler.Save)
				r.Route("/knee-kit", func(r chi.Router) {
					r.Get("/days", kneeKitHandler.ListDays)
					r.Put("/days/{date}", kneeKitHandler.SaveDay)
				})
				r.Route("/health-exports", func(r chi.Router) {
					r.Get("/", healthExportHandler.List)
					r.Put("/{workout_kind}/{workout_id}", healthExportHandler.Record)
				})
				r.Route("/nutrition", func(r chi.Router) {
					r.Get("/days", nutritionHandler.ListDays)
					r.Put("/days/{date}", nutritionHandler.SaveDay)
					r.Get("/target", nutritionHandler.GetTarget)
					r.Put("/target", nutritionHandler.SaveTarget)
					lookup := middleware.RateLimitPerUser(middleware.FoodLookupLimit)
					r.With(lookup).Get("/foods/search", foodHandler.Search)
					r.With(lookup).Get("/foods/barcode/{code}", foodHandler.LookupBarcode)
					r.Get("/foods/recent", foodHandler.ListRecent)
					r.Post("/foods", foodHandler.CreateUserFood)
					r.Put("/foods/{id}", foodHandler.UpdateUserFood)
					r.Delete("/foods/{id}", foodHandler.ArchiveUserFood)
					r.Get("/days/{date}/entries", foodHandler.ListDayEntries)
					r.Post("/days/{date}/entries", foodHandler.CreateEntry)
					r.Put("/entries/{id}", foodHandler.UpdateEntry)
					r.Put("/entries/{id}/section", foodHandler.MoveEntry)
					r.Delete("/entries/{id}", foodHandler.DeleteEntry)
					r.Get("/meals", savedMealHandler.List)
					r.Post("/meals", savedMealHandler.Create)
					r.Put("/meals/{id}", savedMealHandler.Update)
					r.Delete("/meals/{id}", savedMealHandler.Delete)
					r.Post("/days/{date}/meal-logs", savedMealHandler.Log)
					r.Get("/prep", prepHandler.List)
					r.Post("/prep/batches", prepHandler.Add)
					r.Put("/prep/batches/{id}", prepHandler.Change)
					r.Delete("/prep/batches/{id}", prepHandler.Remove)
					r.With(middleware.RateLimitPerUser(middleware.PrepDraftLimit)).Post("/prep/drafts", prepHandler.Draft)
					r.Post("/prep/drafts/accept", prepHandler.AcceptDraft)
					r.Post("/days/{date}/prep-logs", prepHandler.Log)
					r.Get("/calculator/options", nutritionPlanHandler.Options)
					r.Post("/calculate", nutritionPlanHandler.Calculate)
					r.Put("/profile", nutritionPlanHandler.SaveProfile)
					r.Get("/plan", nutritionPlanHandler.GetPlan)
				})
				r.Route("/training-blocks", func(r chi.Router) {
					r.Get("/", trainingBlockHandler.List)
					r.Post("/", trainingBlockHandler.Create)
					r.Route("/{block_id}", func(r chi.Router) {
						r.Get("/", trainingBlockHandler.Get)
						r.Post("/exposures", trainingBlockHandler.AddExposure)
						r.Post("/exposures/{exposure_id}/next-morning", trainingBlockHandler.RecordNextMorning)
						r.Post("/transitions", trainingBlockHandler.Transition)
					})
				})

				// Templates
				r.Route("/templates", func(r chi.Router) {
					r.Get("/", templateHandler.List)
					r.Post("/", templateHandler.Create)
					r.Route("/{id}", func(r chi.Router) {
						r.Get("/", templateHandler.GetByID)
						r.Put("/", templateHandler.Update)
						r.Delete("/", templateHandler.Delete)
					})
				})

				// Day Logs
				r.Route("/logs", func(r chi.Router) {
					r.Get("/", logHandler.ListByWeek)
					r.Post("/", logHandler.Create)
					r.Route("/{date}", func(r chi.Router) {
						r.Get("/", logHandler.GetByDate)
						r.Put("/", logHandler.Update)
						r.Delete("/", logHandler.Delete)
					})
				})

				// Stats
				r.Get("/stats", statsHandler.Summary)
				r.Get("/stats/summary", statsHandler.Summary)
				r.Get("/stats/distribution", statsHandler.Distribution)
				r.Get("/stats/volume", statsHandler.Volume)

				// Settings
				r.Get("/settings", settingsHandler.Get)
				r.Put("/settings", settingsHandler.Update)

				// Profile
				r.Get("/profile", profileHandler.Get)
				r.Put("/profile", profileHandler.Update)
				r.With(middleware.RateLimitPerUser(middleware.StorageBoundLimit)).Put("/profile/avatar", profileHandler.UploadAvatar)

				// Exercise catalog (read-only v1)
				r.Get("/exercises", exerciseCatalogHandler.List)
				// Per-exercise set history ("last time you did X")
				r.Get("/exercises/history", logHandler.ExerciseHistory)
				// Per-exercise all-time records (heaviest + best e1RM)
				r.Get("/exercises/records", logHandler.ExerciseRecords)
				// Every lift's record, planned work included (Records page, finish)
				r.Get("/exercises/lift-records", logHandler.LiftRecords)
				// Per-exercise weekly heaviest set (Progress trend)
				r.Get("/exercises/progression", logHandler.ExerciseProgression)
				// One lift's past sessions, paged (exercise history page)
				r.Get("/exercises/sessions", logHandler.ExerciseSessions)

				// Weekly plan
				r.Route("/plan", func(r chi.Router) {
					r.Get("/", planHandler.Get)
					r.Put("/weekly", planHandler.PutWeekly)
					r.Put("/overrides/{date}", planHandler.PutOverride)
					r.Delete("/overrides/{date}", planHandler.DeleteOverride)
				})

				// Data export: whole-history reads, bounded per minute.
				r.Group(func(r chi.Router) {
					r.Use(middleware.RateLimitPerUser(middleware.ExportLimit))
					r.Get("/export", exportHandler.Export)
					r.Get("/export/workout-sets", exportHandler.WorkoutSets)
				})

				// Workout history import: whole-file parses share the export budget.
				r.Route("/imports", func(r chi.Router) {
					r.Get("/", workoutImportHandler.List)
					r.Delete("/{id}", workoutImportHandler.Delete)
					r.Group(func(r chi.Router) {
						r.Use(middleware.RateLimitPerUser(middleware.ExportLimit))
						r.Post("/preview", workoutImportHandler.Preview)
						r.Post("/", workoutImportHandler.Commit)
					})
				})

				// Body Weight
				r.Route("/body/weight", func(r chi.Router) {
					r.Post("/", bodyWeightHandler.Create)
					r.Get("/", bodyWeightHandler.List)
					r.Delete("/{id}", bodyWeightHandler.Delete)
				})
			})
		})
	})

	return r
}
