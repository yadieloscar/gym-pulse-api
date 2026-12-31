// Package config loads application configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	ErrMissingDatabaseURL        = errors.New("DATABASE_URL is required")
	ErrMissingJWTConfig          = errors.New("SUPABASE_JWT_SECRET or SUPABASE_JWKS_URL is required")
	ErrProductionAuth            = errors.New("staging and production require SUPABASE_JWT_AUDIENCE")
	ErrProductionAdmin           = errors.New("staging and production require a canonical HTTPS SUPABASE_URL and SUPABASE_SERVICE_ROLE_KEY")
	ErrSupabaseProjectMismatch   = errors.New("supabase issuer and JWKS URLs must match SUPABASE_URL")
	ErrProductionDatabaseLock    = errors.New("staging and production require a direct or session-mode DATABASE_LOCK_URL")
	ErrProductionDatabaseMigrate = errors.New("staging and production require DATABASE_MIGRATE_URL to be a direct or session-mode connection for the schema owner")
	ErrMissingMigrateURL         = errors.New("DATABASE_MIGRATE_URL is required in staging and production; development and test fall back to DATABASE_URL")
	ErrProductionDatabaseTLS     = errors.New("staging and production require sslmode=require, verify-ca, or verify-full on DATABASE_URL, DATABASE_LOCK_URL, and DATABASE_MIGRATE_URL")
	ErrProductionCORS            = errors.New("staging and production require explicit HTTPS ALLOWED_ORIGINS without wildcards")
	ErrProductionOwnerConnection = errors.New("staging and production require DATABASE_URL to use the least-privilege runtime role, not the schema owner; set ALLOW_OWNER_DATABASE_URL=true only while bootstrapping or rolling back the role")
	ErrInvalidEnvironment        = errors.New("ENVIRONMENT is required and must be development, test, staging, or production")
	ErrInvalidDatabasePool       = errors.New("invalid database pool configuration")
	ErrInvalidAllowedUserIDs     = errors.New("ALLOWED_USER_IDS must be a comma-separated list of user UUIDs")
)

// Defaults for the food sources; see docs/CONTRACTS.md "Food logging".
const (
	DefaultUSDAFDCBaseURL       = "https://api.nal.usda.gov"
	DefaultOpenFoodFactsBaseURL = "https://world.openfoodfacts.org"
	DefaultFoodSourceUserAgent  = "GymPulse/1.0 (https://github.com/yadieloscar/gym-pulse-api)"
)

// Defaults for program generation; see docs/CONTRACTS.md "Program generation".
const (
	// ProgramGenerationProviderRules builds drafts in-process; ProgramGenerationProviderModel
	// uses the Anthropic adapter and needs ANTHROPIC_API_KEY.
	ProgramGenerationProviderRules = "rules"
	ProgramGenerationProviderModel = "model"

	DefaultProgramGenerationModel      = "claude-opus-5-5"
	DefaultProgramGenerationDailyLimit = 5
	DefaultProgramGenerationTimeout    = 45 * time.Second
)

// Defaults for prep drafts; see docs/CONTRACTS.md "Meal prep".
const (
	// PrepDraftProviderClaude has Claude write prep drafts and needs
	// ANTHROPIC_API_KEY; PrepDraftProviderEngine, the default, has the
	// service's own engine write every draft.
	PrepDraftProviderClaude = "claude"
	PrepDraftProviderEngine = "engine"

	DefaultPrepDraftModel      = "claude-opus-5-6"
	DefaultPrepDraftDailyLimit = 10
	DefaultPrepDraftTimeout    = 30 * time.Second
)

// Config holds the application configuration.
type Config struct {
	Port            string
	DatabaseURL     string
	DatabaseLockURL string
	// DatabaseMigrateURL is the schema-owner connection. Development and test
	// default it to DATABASE_URL and migrate with it at startup. Staging and
	// production never migrate in the server: the cmd/migrate pre-deploy job
	// does, and here the value (optional) only feeds the owner-connection check.
	DatabaseMigrateURL string
	// MigrateOnStart is true in development and test only.
	MigrateOnStart      bool
	SupabaseJWTSecret   string
	SupabaseJWKSURL     string
	SupabaseJWTIssuer   string
	SupabaseJWTAudience string
	// Optional in development/test. Staging and production require these so
	// account deletion can remove the auth identity and avatar object.
	SupabaseURL            string
	SupabaseServiceRoleKey string
	SupabaseAvatarBucket   string
	// Food logging reads USDA FoodData Central (key required for live search;
	// empty means degraded, catalog-only search) and Open Food Facts (no key,
	// identifying User-Agent required). Base URLs are overridable for tests.
	USDAFDCAPIKey        string
	USDAFDCBaseURL       string
	OpenFoodFactsBaseURL string
	FoodSourceUserAgent  string
	// Program generation calls the Anthropic API from the server. An empty key
	// turns the feature off (the status route reports enabled: false). The
	// base URL is overridable for tests and staging only.
	AnthropicAPIKey string
	// ProgramGenerationProvider is the effective provider: "model" only when
	// requested and a key is present, otherwise "rules".
	ProgramGenerationProvider string
	// ProgramGenerationProviderFallback is true when "model" was requested
	// without a key; main logs it.
	ProgramGenerationProviderFallback bool
	AnthropicBaseURL                  string
	ProgramGenerationModel            string
	ProgramGenerationDailyLimit       int
	ProgramGenerationTimeout          time.Duration
	// PrepDraftProvider is the effective writer of prep drafts: "claude" when
	// it was asked for by name and a key is present, otherwise "engine".
	PrepDraftProvider string
	// PrepDraftProviderFallback is true when "claude" was asked for without a
	// key; main logs it.
	PrepDraftProviderFallback bool
	PrepDraftModel            string
	// PrepDraftDailyLimit is how many Claude-written drafts an athlete may
	// ask for in a local day; past it the engine writes the draft.
	PrepDraftDailyLimit int
	PrepDraftTimeout    time.Duration
	AllowedOrigins      []string
	// AllowedUserIDs, when non-empty, limits every authenticated route to
	// these Supabase user ids; anyone else gets 403. Empty allows every
	// verified user. It keeps a pre-launch deployment private to its owner.
	AllowedUserIDs            []uuid.UUID
	Environment               string
	LogLevel                  string
	DatabaseMaxConns          int32
	DatabaseMinConns          int32
	DatabaseLockMaxConns      int32
	DatabaseMaxConnLifetime   time.Duration
	DatabaseMaxConnIdleTime   time.Duration
	DatabaseHealthCheckPeriod time.Duration
}

// Load reads configuration from environment variables.
func Load() (*Config, error) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		return nil, ErrMissingDatabaseURL
	}

	jwtSecret := strings.TrimSpace(os.Getenv("SUPABASE_JWT_SECRET"))
	jwksURL := strings.TrimSpace(os.Getenv("SUPABASE_JWKS_URL"))
	issuer := strings.TrimSpace(os.Getenv("SUPABASE_JWT_ISSUER"))
	audience := strings.TrimSpace(os.Getenv("SUPABASE_JWT_AUDIENCE"))
	supabaseURL := strings.TrimSpace(os.Getenv("SUPABASE_URL"))
	serviceRoleKey := strings.TrimSpace(os.Getenv("SUPABASE_SERVICE_ROLE_KEY"))

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	env := strings.ToLower(strings.TrimSpace(os.Getenv("ENVIRONMENT")))
	if env == "" {
		return nil, ErrInvalidEnvironment
	}
	switch env {
	case "development", "test", "staging", "production":
	default:
		return nil, ErrInvalidEnvironment
	}

	logLevel := os.Getenv("LOG_LEVEL")
	if logLevel == "" {
		logLevel = "info"
	}

	allowedUserIDs, err := parseAllowedUserIDs(os.Getenv("ALLOWED_USER_IDS"))
	if err != nil {
		return nil, err
	}

	var origins []string
	if raw := os.Getenv("ALLOWED_ORIGINS"); raw != "" {
		for o := range strings.SplitSeq(raw, ",") {
			if trimmed := strings.TrimSpace(o); trimmed != "" {
				origins = append(origins, trimmed)
			}
		}
	}

	isReleaseEnvironment := env == "staging" || env == "production"
	lockURL := strings.TrimSpace(os.Getenv("DATABASE_LOCK_URL"))
	allowOwnerDatabaseURL := strings.TrimSpace(os.Getenv("ALLOW_OWNER_DATABASE_URL")) == "true"
	migrateURL := strings.TrimSpace(os.Getenv("DATABASE_MIGRATE_URL"))
	if isReleaseEnvironment {
		canonicalSupabaseURL, err := canonicalHTTPSBaseURL(supabaseURL)
		if err != nil || serviceRoleKey == "" {
			return nil, ErrProductionAdmin
		}
		supabaseURL = canonicalSupabaseURL

		expectedIssuer := supabaseURL + "/auth/v1"
		expectedJWKSURL := expectedIssuer + "/.well-known/jwks.json"
		if (issuer != "" && strings.TrimRight(issuer, "/") != expectedIssuer) ||
			(jwksURL != "" && strings.TrimRight(jwksURL, "/") != expectedJWKSURL) {
			return nil, ErrSupabaseProjectMismatch
		}
		issuer = expectedIssuer
		jwksURL = expectedJWKSURL
		if audience == "" {
			return nil, ErrProductionAuth
		}

		if err := validateProductionLockURL(lockURL); err != nil {
			return nil, err
		}
		// DATABASE_MIGRATE_URL is optional here: the cmd/migrate pre-deploy job
		// owns release migrations. When the platform still exposes it to the
		// server (Railway pre-deploy shares service variables) it is validated
		// and used only to refuse an owner request connection.
		releaseURLs := []string{dbURL, lockURL}
		if migrateURL != "" {
			if err := validateProductionMigrateURL(migrateURL); err != nil {
				return nil, err
			}
			releaseURLs = append(releaseURLs, migrateURL)
		}
		for _, databaseURL := range releaseURLs {
			if err := validateProductionDatabaseTLS(databaseURL); err != nil {
				return nil, err
			}
		}
		if !allowOwnerDatabaseURL && connectsAsOwner(dbURL, migrateURL) {
			return nil, ErrProductionOwnerConnection
		}

		if len(origins) == 0 {
			return nil, ErrProductionCORS
		}
		for _, origin := range origins {
			parsed, parseErr := url.ParseRequestURI(origin)
			if parseErr != nil || parsed.Scheme != "https" || parsed.Host == "" || strings.Contains(parsed.Host, "*") || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil {
				return nil, ErrProductionCORS
			}
		}
	} else {
		if jwtSecret == "" && jwksURL == "" {
			return nil, ErrMissingJWTConfig
		}
		if lockURL == "" {
			lockURL = dbURL
		}
		if migrateURL == "" {
			migrateURL = dbURL
		}
	}

	avatarBucket := strings.TrimSpace(os.Getenv("SUPABASE_AVATAR_BUCKET"))
	if avatarBucket == "" {
		avatarBucket = "avatars"
	}

	usdaKey := strings.TrimSpace(os.Getenv("USDA_FDC_API_KEY"))
	usdaBaseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("USDA_FDC_BASE_URL")), "/")
	if usdaBaseURL == "" {
		usdaBaseURL = DefaultUSDAFDCBaseURL
	}
	offBaseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("OPEN_FOOD_FACTS_BASE_URL")), "/")
	if offBaseURL == "" {
		offBaseURL = DefaultOpenFoodFactsBaseURL
	}
	foodUserAgent := strings.TrimSpace(os.Getenv("FOOD_SOURCE_USER_AGENT"))
	if foodUserAgent == "" {
		foodUserAgent = DefaultFoodSourceUserAgent
	}

	anthropicKey := strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))
	anthropicBaseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("ANTHROPIC_BASE_URL")), "/")
	generationModel := strings.TrimSpace(os.Getenv("PROGRAM_GENERATION_MODEL"))
	if generationModel == "" {
		generationModel = DefaultProgramGenerationModel
	}
	generationLimit, err := positiveInt32Env("PROGRAM_GENERATION_DAILY_LIMIT", DefaultProgramGenerationDailyLimit)
	if err != nil {
		return nil, err
	}
	generationProvider := strings.ToLower(strings.TrimSpace(os.Getenv("PROGRAM_GENERATION_PROVIDER")))
	if generationProvider == "" {
		generationProvider = ProgramGenerationProviderRules
	}
	if generationProvider != ProgramGenerationProviderRules && generationProvider != ProgramGenerationProviderModel {
		return nil, errInvalidGenerationProvider
	}
	generationFallback := generationProvider == ProgramGenerationProviderModel && anthropicKey == ""
	if generationFallback {
		generationProvider = ProgramGenerationProviderRules
	}
	generationTimeout, err := positiveDurationEnv("PROGRAM_GENERATION_TIMEOUT", DefaultProgramGenerationTimeout)
	if err != nil {
		return nil, err
	}

	// The engine writes prep drafts unless Claude is asked for by name and a
	// key is set. A key alone turns nothing on: the same key may be there for
	// program generation.
	prepRequested := strings.ToLower(strings.TrimSpace(os.Getenv("PREP_DRAFT_PROVIDER")))
	if prepRequested != "" && prepRequested != PrepDraftProviderClaude && prepRequested != PrepDraftProviderEngine {
		return nil, errInvalidPrepDraftProvider
	}
	prepProvider := PrepDraftProviderEngine
	if anthropicKey != "" && prepRequested == PrepDraftProviderClaude {
		prepProvider = PrepDraftProviderClaude
	}
	prepFallback := prepRequested == PrepDraftProviderClaude && anthropicKey == ""
	prepModel := strings.TrimSpace(os.Getenv("PREP_DRAFT_MODEL"))
	if prepModel == "" {
		prepModel = DefaultPrepDraftModel
	}
	prepLimit, err := positiveInt32Env("PREP_DRAFT_DAILY_LIMIT", DefaultPrepDraftDailyLimit)
	if err != nil {
		return nil, err
	}
	prepTimeout, err := positiveDurationEnv("PREP_DRAFT_TIMEOUT", DefaultPrepDraftTimeout)
	if err != nil {
		return nil, err
	}

	maxConns, err := positiveInt32Env("DATABASE_MAX_CONNS", 10)
	if err != nil {
		return nil, err
	}
	// The app opens a screen with a burst of parallel requests (Today sends
	// nine). Keeping that many connections open means the burst never waits
	// on new cross-region connections, whose setup costs several round trips
	// each. Unset, the floor follows a lowered DATABASE_MAX_CONNS.
	minConns, err := nonNegativeInt32Env("DATABASE_MIN_CONNS", min(DefaultDatabaseMinConns, maxConns))
	if err != nil {
		return nil, err
	}
	if minConns > maxConns {
		return nil, fmt.Errorf("%w: DATABASE_MIN_CONNS must not exceed DATABASE_MAX_CONNS", ErrInvalidDatabasePool)
	}
	lockMaxConns, err := positiveInt32Env("DATABASE_LOCK_MAX_CONNS", 4)
	if err != nil {
		return nil, err
	}
	maxConnLifetime, err := positiveDurationEnv("DATABASE_MAX_CONN_LIFETIME", 30*time.Minute)
	if err != nil {
		return nil, err
	}
	maxConnIdleTime, err := positiveDurationEnv("DATABASE_MAX_CONN_IDLE_TIME", 5*time.Minute)
	if err != nil {
		return nil, err
	}
	healthCheckPeriod, err := positiveDurationEnv("DATABASE_HEALTH_CHECK_PERIOD", time.Minute)
	if err != nil {
		return nil, err
	}

	return &Config{
		Port:                              port,
		DatabaseURL:                       dbURL,
		DatabaseLockURL:                   lockURL,
		DatabaseMigrateURL:                migrateURL,
		MigrateOnStart:                    !isReleaseEnvironment,
		SupabaseJWTSecret:                 jwtSecret,
		SupabaseJWKSURL:                   jwksURL,
		SupabaseJWTIssuer:                 issuer,
		SupabaseJWTAudience:               audience,
		SupabaseURL:                       supabaseURL,
		SupabaseServiceRoleKey:            serviceRoleKey,
		SupabaseAvatarBucket:              avatarBucket,
		USDAFDCAPIKey:                     usdaKey,
		USDAFDCBaseURL:                    usdaBaseURL,
		OpenFoodFactsBaseURL:              offBaseURL,
		FoodSourceUserAgent:               foodUserAgent,
		AnthropicAPIKey:                   anthropicKey,
		ProgramGenerationProvider:         generationProvider,
		ProgramGenerationProviderFallback: generationFallback,
		AnthropicBaseURL:                  anthropicBaseURL,
		ProgramGenerationModel:            generationModel,
		ProgramGenerationDailyLimit:       int(generationLimit),
		ProgramGenerationTimeout:          generationTimeout,
		PrepDraftProvider:                 prepProvider,
		PrepDraftProviderFallback:         prepFallback,
		PrepDraftModel:                    prepModel,
		PrepDraftDailyLimit:               int(prepLimit),
		PrepDraftTimeout:                  prepTimeout,
		AllowedOrigins:                    origins,
		AllowedUserIDs:                    allowedUserIDs,
		Environment:                       env,
		LogLevel:                          logLevel,
		DatabaseMaxConns:                  maxConns,
		DatabaseMinConns:                  minConns,
		DatabaseLockMaxConns:              lockMaxConns,
		DatabaseMaxConnLifetime:           maxConnLifetime,
		DatabaseMaxConnIdleTime:           maxConnIdleTime,
		DatabaseHealthCheckPeriod:         healthCheckPeriod,
	}, nil
}

var errInvalidGenerationProvider = errors.New("PROGRAM_GENERATION_PROVIDER must be \"rules\" or \"model\"")

var errInvalidPrepDraftProvider = errors.New("PREP_DRAFT_PROVIDER must be \"claude\" or \"engine\"")

// PrepDraftUsesClaude reports whether the Anthropic adapter writes prep drafts.
func (c *Config) PrepDraftUsesClaude() bool {
	return c.PrepDraftProvider == PrepDraftProviderClaude
}

// ProgramGenerationUsesModel reports whether the Anthropic adapter serves drafts.
func (c *Config) ProgramGenerationUsesModel() bool {
	return c.ProgramGenerationProvider == ProgramGenerationProviderModel
}

func canonicalHTTPSBaseURL(raw string) (string, error) {
	canonical := strings.TrimRight(strings.TrimSpace(raw), "/")
	parsed, err := url.ParseRequestURI(canonical)
	if err != nil ||
		parsed.Scheme != "https" ||
		parsed.Host == "" ||
		parsed.Path != "" ||
		parsed.RawQuery != "" ||
		parsed.Fragment != "" ||
		parsed.User != nil {
		return "", ErrProductionAdmin
	}
	return canonical, nil
}

func validateProductionLockURL(raw string) error {
	if !isSessionCapablePostgresURL(raw) {
		return ErrProductionDatabaseLock
	}
	return nil
}

// validateProductionMigrateURL requires an explicit owner connection for
// migrations. golang-migrate serializes runs with a session-level advisory
// lock, so the Supavisor transaction-mode endpoint is rejected like the lock
// URL.
// MigrateConfig is the configuration for the cmd/migrate job. It holds only
// the owner connection, so the job needs none of the server's secrets.
type MigrateConfig struct {
	Environment        string
	LogLevel           string
	DatabaseMigrateURL string
}

// LoadMigrate reads the configuration for the cmd/migrate job. Staging and
// production require an explicit DATABASE_MIGRATE_URL that is session-capable
// and uses TLS; development and test fall back to DATABASE_URL.
func LoadMigrate() (*MigrateConfig, error) {
	env := strings.ToLower(strings.TrimSpace(os.Getenv("ENVIRONMENT")))
	switch env {
	case "development", "test", "staging", "production":
	default:
		return nil, ErrInvalidEnvironment
	}

	logLevel := os.Getenv("LOG_LEVEL")
	if logLevel == "" {
		logLevel = "info"
	}

	migrateURL := strings.TrimSpace(os.Getenv("DATABASE_MIGRATE_URL"))
	if env == "staging" || env == "production" {
		if migrateURL == "" {
			return nil, ErrMissingMigrateURL
		}
		if err := validateProductionMigrateURL(migrateURL); err != nil {
			return nil, err
		}
		if err := validateProductionDatabaseTLS(migrateURL); err != nil {
			return nil, err
		}
	} else if migrateURL == "" {
		migrateURL = strings.TrimSpace(os.Getenv("DATABASE_URL"))
		if migrateURL == "" {
			return nil, ErrMissingMigrateURL
		}
	}

	return &MigrateConfig{
		Environment:        env,
		LogLevel:           logLevel,
		DatabaseMigrateURL: migrateURL,
	}, nil
}

func validateProductionMigrateURL(raw string) error {
	if !isSessionCapablePostgresURL(raw) {
		return ErrProductionDatabaseMigrate
	}
	return nil
}

func isSessionCapablePostgresURL(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	parsed, err := url.ParseRequestURI(raw)
	if err != nil ||
		(parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") ||
		parsed.Host == "" ||
		parsed.Port() == "6543" {
		return false
	}
	return true
}

// connectsAsOwner reports whether the request connection uses the schema
// owner. Supavisor usernames carry a ".<project-ref>" suffix, so the role name
// is the part before the first dot. A URL without a username is not judged
// here; pgx would fall back to PGUSER, which this package cannot see.
func connectsAsOwner(requestURL, migrateURL string) bool {
	requestRole := urlRole(requestURL)
	if requestRole == "" {
		return false
	}
	return requestRole == urlRole(migrateURL) || requestRole == "postgres" || requestRole == "supabase_admin"
}

func urlRole(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.User == nil {
		return ""
	}
	role, _, _ := strings.Cut(parsed.User.Username(), ".")
	return role
}

// validateProductionDatabaseTLS rejects release database URLs that would let
// pgx negotiate down to plaintext. pgx defaults to sslmode=prefer, which
// silently falls back to an unencrypted connection when TLS fails, so the
// credentials and every row would cross the network in the clear.
func validateProductionDatabaseTLS(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ErrProductionDatabaseTLS
	}
	switch parsed.Query().Get("sslmode") {
	case "require", "verify-ca", "verify-full":
		return nil
	default:
		return ErrProductionDatabaseTLS
	}
}

// DefaultDatabaseMinConns is the connection floor when DATABASE_MIN_CONNS is
// unset: one connection per request of the app's largest burst.
const DefaultDatabaseMinConns int32 = 10

func positiveInt32Env(name string, fallback int32) (int32, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseInt(value, 10, 32)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%w: %s must be a positive integer", ErrInvalidDatabasePool, name)
	}
	return int32(parsed), nil
}

func nonNegativeInt32Env(name string, fallback int32) (int32, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseInt(value, 10, 32)
	if err != nil || parsed < 0 {
		return 0, fmt.Errorf("%w: %s must be a non-negative integer", ErrInvalidDatabasePool, name)
	}
	return int32(parsed), nil
}

func positiveDurationEnv(name string, fallback time.Duration) (time.Duration, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%w: %s must be a positive duration", ErrInvalidDatabasePool, name)
	}
	return parsed, nil
}

// IsReleaseEnvironment reports whether the process serves staging or
// production, where TLS termination and HTTPS-only clients are guaranteed.
func (c *Config) IsReleaseEnvironment() bool {
	return c.Environment == "staging" || c.Environment == "production"
}

// parseAllowedUserIDs reads ALLOWED_USER_IDS. Blank entries are ignored; any
// other entry that is not a UUID stops startup so a typo cannot silently lock
// the owner out or open the deployment.
func parseAllowedUserIDs(raw string) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	for entry := range strings.SplitSeq(raw, ",") {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		id, err := uuid.Parse(trimmed)
		if err != nil || id == uuid.Nil {
			return nil, ErrInvalidAllowedUserIDs
		}
		ids = append(ids, id)
	}
	return ids, nil
}
