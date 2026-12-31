package config

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// setEnv sets an env var for the test and restores it after.
func setEnv(t *testing.T, key, val string) {
	t.Helper()
	t.Setenv(key, val)
}

// clearAll unsets all relevant env vars.
func clearAll(t *testing.T) {
	t.Helper()
	for _, k := range []string{"DATABASE_URL", "DATABASE_LOCK_URL", "DATABASE_MIGRATE_URL", "ALLOW_OWNER_DATABASE_URL", "SUPABASE_JWT_SECRET", "PORT", "ENVIRONMENT", "LOG_LEVEL", "ALLOWED_ORIGINS", "SUPABASE_JWKS_URL", "SUPABASE_JWT_ISSUER", "SUPABASE_JWT_AUDIENCE", "SUPABASE_URL", "SUPABASE_SERVICE_ROLE_KEY", "SUPABASE_AVATAR_BUCKET", "DATABASE_MAX_CONNS", "DATABASE_MIN_CONNS", "DATABASE_LOCK_MAX_CONNS", "DATABASE_MAX_CONN_LIFETIME", "DATABASE_MAX_CONN_IDLE_TIME", "DATABASE_HEALTH_CHECK_PERIOD", "ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "PROGRAM_GENERATION_PROVIDER", "PROGRAM_GENERATION_MODEL", "PROGRAM_GENERATION_DAILY_LIMIT", "PROGRAM_GENERATION_TIMEOUT", "PREP_DRAFT_PROVIDER", "PREP_DRAFT_MODEL", "PREP_DRAFT_DAILY_LIMIT", "PREP_DRAFT_TIMEOUT", "ALLOWED_USER_IDS"} {
		t.Setenv(k, "")
	}
}

func setValidReleaseEnv(t *testing.T, environment string) {
	t.Helper()
	setEnv(t, "DATABASE_URL", "postgres://app.example.com:6543/postgres?sslmode=require")
	setEnv(t, "DATABASE_LOCK_URL", "postgres://app.example.com:5432/postgres?sslmode=require")
	setEnv(t, "DATABASE_MIGRATE_URL", "postgres://owner.example.com:5432/postgres?sslmode=require")
	setEnv(t, "ENVIRONMENT", environment)
	setEnv(t, "ALLOWED_ORIGINS", "https://app.example.com")
	setEnv(t, "SUPABASE_URL", "https://project.supabase.co")
	setEnv(t, "SUPABASE_SERVICE_ROLE_KEY", "server-only-key")
	setEnv(t, "SUPABASE_JWT_AUDIENCE", "authenticated")
}

func setValidDevelopmentEnv(t *testing.T) {
	t.Helper()
	setEnv(t, "DATABASE_URL", "postgres://x")
	setEnv(t, "SUPABASE_JWT_SECRET", "secret")
	setEnv(t, "ENVIRONMENT", "development")
}

func TestLoad_MissingDatabaseURL(t *testing.T) {
	clearAll(t)
	setEnv(t, "ENVIRONMENT", "development")
	_, err := Load()
	if !errors.Is(err, ErrMissingDatabaseURL) {
		t.Errorf("expected ErrMissingDatabaseURL, got %v", err)
	}
}

func TestLoad_MissingJWTSecret(t *testing.T) {
	clearAll(t)
	setEnv(t, "DATABASE_URL", "postgres://x")
	setEnv(t, "ENVIRONMENT", "development")
	_, err := Load()
	if !errors.Is(err, ErrMissingJWTConfig) {
		t.Errorf("expected ErrMissingJWTConfig, got %v", err)
	}
}

func TestLoad_RequiresExplicitEnvironment(t *testing.T) {
	for _, value := range []string{"", " \t "} {
		t.Run("value="+value, func(t *testing.T) {
			clearAll(t)
			setEnv(t, "DATABASE_URL", "postgres://x")
			setEnv(t, "SUPABASE_JWT_SECRET", "secret")
			setEnv(t, "ENVIRONMENT", value)

			if _, err := Load(); !errors.Is(err, ErrInvalidEnvironment) {
				t.Fatalf("expected ErrInvalidEnvironment for %q, got %v", value, err)
			}
		})
	}
}

func TestLoad_Defaults(t *testing.T) {
	clearAll(t)
	setValidDevelopmentEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "8080" {
		t.Errorf("expected default port 8080, got %q", cfg.Port)
	}
	if cfg.Environment != "development" {
		t.Errorf("expected explicit development env, got %q", cfg.Environment)
	}
	if cfg.LogLevel != "info" {
		t.Errorf("expected default log level, got %q", cfg.LogLevel)
	}
	if len(cfg.AllowedOrigins) != 0 {
		t.Errorf("expected no origins, got %v", cfg.AllowedOrigins)
	}
	if cfg.SupabaseJWKSURL != "" {
		t.Errorf("expected empty JWKS URL")
	}
	if cfg.DatabaseMaxConns != 10 || cfg.DatabaseMinConns != 10 {
		t.Errorf("unexpected database pool defaults: max=%d min=%d", cfg.DatabaseMaxConns, cfg.DatabaseMinConns)
	}
	if cfg.DatabaseLockURL != cfg.DatabaseURL {
		t.Errorf("development lock URL = %q, want DATABASE_URL %q", cfg.DatabaseLockURL, cfg.DatabaseURL)
	}
	if cfg.DatabaseLockMaxConns != 4 {
		t.Errorf("unexpected database lock pool default: max=%d", cfg.DatabaseLockMaxConns)
	}
	if cfg.DatabaseMaxConnLifetime != 30*time.Minute || cfg.DatabaseMaxConnIdleTime != 5*time.Minute || cfg.DatabaseHealthCheckPeriod != time.Minute {
		t.Errorf("unexpected database duration defaults: lifetime=%s idle=%s health=%s", cfg.DatabaseMaxConnLifetime, cfg.DatabaseMaxConnIdleTime, cfg.DatabaseHealthCheckPeriod)
	}
}

func TestLoad_DevelopmentAcceptsJWKSWithoutLegacySecret(t *testing.T) {
	clearAll(t)
	setEnv(t, "DATABASE_URL", "postgres://x")
	setEnv(t, "ENVIRONMENT", "development")
	setEnv(t, "SUPABASE_JWKS_URL", "https://project.example/auth/v1/.well-known/jwks.json")
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}
}

func TestLoad_Overrides(t *testing.T) {
	clearAll(t)
	setValidReleaseEnv(t, "production")
	setEnv(t, "PORT", "9090")
	setEnv(t, "LOG_LEVEL", "debug")
	setEnv(t, "ALLOWED_ORIGINS", "https://a.com, https://b.com ,, https://c.com")
	setEnv(t, "SUPABASE_JWKS_URL", "https://project.supabase.co/auth/v1/.well-known/jwks.json")
	setEnv(t, "SUPABASE_JWT_ISSUER", "https://project.supabase.co/auth/v1")
	setEnv(t, "DATABASE_MAX_CONNS", "24")
	setEnv(t, "DATABASE_MIN_CONNS", "3")
	setEnv(t, "DATABASE_LOCK_MAX_CONNS", "6")
	setEnv(t, "DATABASE_MAX_CONN_LIFETIME", "45m")
	setEnv(t, "DATABASE_MAX_CONN_IDLE_TIME", "7m")
	setEnv(t, "DATABASE_HEALTH_CHECK_PERIOD", "30s")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "9090" {
		t.Errorf("port: %q", cfg.Port)
	}
	if cfg.Environment != "production" {
		t.Errorf("env: %q", cfg.Environment)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("log level: %q", cfg.LogLevel)
	}
	if cfg.SupabaseJWKSURL != "https://project.supabase.co/auth/v1/.well-known/jwks.json" {
		t.Errorf("jwks: %q", cfg.SupabaseJWKSURL)
	}
	if cfg.SupabaseJWTIssuer != "https://project.supabase.co/auth/v1" {
		t.Errorf("issuer: %q", cfg.SupabaseJWTIssuer)
	}
	if cfg.DatabaseLockURL != "postgres://app.example.com:5432/postgres?sslmode=require" {
		t.Errorf("lock URL: %q", cfg.DatabaseLockURL)
	}
	if cfg.DatabaseMigrateURL != "postgres://owner.example.com:5432/postgres?sslmode=require" {
		t.Errorf("migrate URL: %q", cfg.DatabaseMigrateURL)
	}
	if len(cfg.AllowedOrigins) != 3 {
		t.Fatalf("expected 3 origins, got %v", cfg.AllowedOrigins)
	}
	if cfg.AllowedOrigins[0] != "https://a.com" || cfg.AllowedOrigins[2] != "https://c.com" {
		t.Errorf("origins not trimmed: %v", cfg.AllowedOrigins)
	}
	if cfg.DatabaseMaxConns != 24 || cfg.DatabaseMinConns != 3 {
		t.Errorf("database pool overrides: max=%d min=%d", cfg.DatabaseMaxConns, cfg.DatabaseMinConns)
	}
	if cfg.DatabaseLockMaxConns != 6 {
		t.Errorf("database lock pool override: max=%d", cfg.DatabaseLockMaxConns)
	}
	if cfg.DatabaseMaxConnLifetime != 45*time.Minute || cfg.DatabaseMaxConnIdleTime != 7*time.Minute || cfg.DatabaseHealthCheckPeriod != 30*time.Second {
		t.Errorf("database duration overrides: lifetime=%s idle=%s health=%s", cfg.DatabaseMaxConnLifetime, cfg.DatabaseMaxConnIdleTime, cfg.DatabaseHealthCheckPeriod)
	}
}

func TestLoad_ProductionDerivesAsymmetricClaimValidation(t *testing.T) {
	clearAll(t)
	setValidReleaseEnv(t, "production")
	setEnv(t, "SUPABASE_JWT_SECRET", "legacy-secret")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SupabaseJWTIssuer != "https://project.supabase.co/auth/v1" {
		t.Fatalf("derived issuer = %q", cfg.SupabaseJWTIssuer)
	}
	if cfg.SupabaseJWKSURL != "https://project.supabase.co/auth/v1/.well-known/jwks.json" {
		t.Fatalf("derived JWKS URL = %q", cfg.SupabaseJWKSURL)
	}
}

func TestLoad_ProductionNormalizesCriticalValues(t *testing.T) {
	clearAll(t)
	setValidReleaseEnv(t, "production")
	setEnv(t, "SUPABASE_URL", " https://project.supabase.co/ ")
	setEnv(t, "SUPABASE_SERVICE_ROLE_KEY", " server-only-key ")
	setEnv(t, "SUPABASE_JWT_ISSUER", " https://project.supabase.co/auth/v1/ ")
	setEnv(t, "SUPABASE_JWKS_URL", " https://project.supabase.co/auth/v1/.well-known/jwks.json/ ")
	setEnv(t, "SUPABASE_JWT_AUDIENCE", " authenticated ")
	setEnv(t, "DATABASE_LOCK_URL", " postgres://app.example.com:5432/postgres?sslmode=require ")
	setEnv(t, "SUPABASE_AVATAR_BUCKET", " avatars ")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SupabaseURL != "https://project.supabase.co" ||
		cfg.SupabaseServiceRoleKey != "server-only-key" ||
		cfg.SupabaseJWTIssuer != "https://project.supabase.co/auth/v1" ||
		cfg.SupabaseJWKSURL != "https://project.supabase.co/auth/v1/.well-known/jwks.json" ||
		cfg.SupabaseJWTAudience != "authenticated" ||
		cfg.DatabaseLockURL != "postgres://app.example.com:5432/postgres?sslmode=require" ||
		cfg.SupabaseAvatarBucket != "avatars" {
		t.Fatalf("release values were not normalized: %+v", cfg)
	}
}

func TestLoad_ProductionRejectsWhitespaceOnlyCriticalValues(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  string
		want error
	}{
		{name: "Supabase URL", key: "SUPABASE_URL", want: ErrProductionAdmin},
		{name: "service role", key: "SUPABASE_SERVICE_ROLE_KEY", want: ErrProductionAdmin},
		{name: "audience", key: "SUPABASE_JWT_AUDIENCE", want: ErrProductionAuth},
		{name: "lock URL", key: "DATABASE_LOCK_URL", want: ErrProductionDatabaseLock},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearAll(t)
			setValidReleaseEnv(t, "production")
			setEnv(t, tc.key, " \t ")

			if _, err := Load(); !errors.Is(err, tc.want) {
				t.Fatalf("expected %v for whitespace-only %s, got %v", tc.want, tc.key, err)
			}
		})
	}
}

func TestLoad_NormalizesKnownEnvironmentAndRejectsTypos(t *testing.T) {
	clearAll(t)
	setEnv(t, "DATABASE_URL", "postgres://x")
	setEnv(t, "SUPABASE_JWT_SECRET", "secret")
	setEnv(t, "ENVIRONMENT", " TeSt ")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Environment != "test" {
		t.Fatalf("environment = %q, want test", cfg.Environment)
	}

	setEnv(t, "ENVIRONMENT", "prodution")
	if _, err := Load(); !errors.Is(err, ErrInvalidEnvironment) {
		t.Fatalf("expected ErrInvalidEnvironment, got %v", err)
	}
}

func TestLoad_StagingUsesProductionSecurityRequirements(t *testing.T) {
	clearAll(t)
	setValidReleaseEnv(t, "staging")
	setEnv(t, "SUPABASE_JWT_AUDIENCE", "")

	if _, err := Load(); !errors.Is(err, ErrProductionAuth) {
		t.Fatalf("expected staging to enforce release auth configuration, got %v", err)
	}
}

func TestLoad_ProductionRequiresSupabaseAdminConfiguration(t *testing.T) {
	clearAll(t)
	setEnv(t, "DATABASE_URL", "postgres://x")
	setEnv(t, "ENVIRONMENT", "production")
	setEnv(t, "SUPABASE_JWT_AUDIENCE", "authenticated")

	if _, err := Load(); !errors.Is(err, ErrProductionAdmin) {
		t.Fatalf("expected ErrProductionAdmin, got %v", err)
	}

	setEnv(t, "SUPABASE_URL", "http://project.example.com")
	setEnv(t, "SUPABASE_SERVICE_ROLE_KEY", "server-only-key")
	if _, err := Load(); !errors.Is(err, ErrProductionAdmin) {
		t.Fatalf("expected ErrProductionAdmin for insecure URL, got %v", err)
	}
}

func TestLoad_ProductionRequiresExplicitHTTPSOrigins(t *testing.T) {
	clearAll(t)
	setEnv(t, "DATABASE_URL", "postgres://x")
	setEnv(t, "ENVIRONMENT", "production")
	setEnv(t, "SUPABASE_JWT_AUDIENCE", "authenticated")
	setEnv(t, "DATABASE_URL", "postgres://project.example.com:6543/postgres?sslmode=require")
	setEnv(t, "SUPABASE_URL", "https://project.example.com")
	setEnv(t, "SUPABASE_SERVICE_ROLE_KEY", "server-only-key")
	setEnv(t, "DATABASE_LOCK_URL", "postgres://project.example.com:5432/postgres?sslmode=require")
	setEnv(t, "DATABASE_MIGRATE_URL", "postgres://owner.example.com:5432/postgres?sslmode=require")

	if _, err := Load(); !errors.Is(err, ErrProductionCORS) {
		t.Fatalf("expected ErrProductionCORS, got %v", err)
	}

	setEnv(t, "ALLOWED_ORIGINS", "http://app.example.com")
	if _, err := Load(); !errors.Is(err, ErrProductionCORS) {
		t.Fatalf("expected ErrProductionCORS for insecure origin, got %v", err)
	}

	for _, origin := range []string{
		"https://user@app.example.com",
		"https://app.example.com?redirect=other",
		"https://app.example.com/#fragment",
		"https://*.example.com",
		"https://app.example.com,https://*.vercel.app",
	} {
		setEnv(t, "ALLOWED_ORIGINS", origin)
		if _, err := Load(); !errors.Is(err, ErrProductionCORS) {
			t.Fatalf("expected ErrProductionCORS for malformed origin %q, got %v", origin, err)
		}
	}
}

func TestLoad_ProductionRejectsMismatchedSupabaseProjectIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, key, value string
	}{
		{
			name:  "issuer",
			key:   "SUPABASE_JWT_ISSUER",
			value: "https://other.supabase.co/auth/v1",
		},
		{
			name:  "JWKS",
			key:   "SUPABASE_JWKS_URL",
			value: "https://other.supabase.co/auth/v1/.well-known/jwks.json",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearAll(t)
			setValidReleaseEnv(t, "production")
			setEnv(t, tc.key, tc.value)

			if _, err := Load(); !errors.Is(err, ErrSupabaseProjectMismatch) {
				t.Fatalf("expected ErrSupabaseProjectMismatch, got %v", err)
			}
		})
	}
}

func TestLoad_ProductionRequiresSessionCapableLockURL(t *testing.T) {
	t.Run("explicit lock URL required", func(t *testing.T) {
		clearAll(t)
		setValidReleaseEnv(t, "production")
		setEnv(t, "DATABASE_LOCK_URL", "")

		if _, err := Load(); !errors.Is(err, ErrProductionDatabaseLock) {
			t.Fatalf("expected ErrProductionDatabaseLock, got %v", err)
		}
	})

	t.Run("Supavisor transaction port rejected", func(t *testing.T) {
		clearAll(t)
		setValidReleaseEnv(t, "production")
		setEnv(t, "DATABASE_LOCK_URL", "postgres://project.pooler.supabase.com:6543/postgres?sslmode=require")

		if _, err := Load(); !errors.Is(err, ErrProductionDatabaseLock) {
			t.Fatalf("expected ErrProductionDatabaseLock, got %v", err)
		}
	})

	t.Run("Supavisor session port accepted", func(t *testing.T) {
		clearAll(t)
		setValidReleaseEnv(t, "production")
		setEnv(t, "DATABASE_LOCK_URL", "postgres://project.pooler.supabase.com:5432/postgres?sslmode=require")

		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.DatabaseLockURL != "postgres://project.pooler.supabase.com:5432/postgres?sslmode=require" {
			t.Fatalf("lock URL = %q", cfg.DatabaseLockURL)
		}
	})
}

func TestLoad_ReleaseMigrateURLIsOptionalButValidated(t *testing.T) {
	for _, environment := range []string{"staging", "production"} {
		for _, blank := range []string{"", " "} {
			t.Run(environment+"/unset means the migrate job owns migrations", func(t *testing.T) {
				clearAll(t)
				setValidReleaseEnv(t, environment)
				setEnv(t, "DATABASE_MIGRATE_URL", blank)

				cfg, err := Load()
				if err != nil {
					t.Fatal(err)
				}
				if cfg.DatabaseMigrateURL != "" || cfg.MigrateOnStart {
					t.Fatalf("migrate URL = %q, MigrateOnStart = %t; want empty and false", cfg.DatabaseMigrateURL, cfg.MigrateOnStart)
				}
			})
		}
	}

	t.Run("Supavisor transaction port rejected", func(t *testing.T) {
		clearAll(t)
		setValidReleaseEnv(t, "production")
		setEnv(t, "DATABASE_MIGRATE_URL", "postgres://project.pooler.supabase.com:6543/postgres?sslmode=require")

		if _, err := Load(); !errors.Is(err, ErrProductionDatabaseMigrate) {
			t.Fatalf("expected ErrProductionDatabaseMigrate, got %v", err)
		}
	})

	t.Run("non-postgres scheme rejected", func(t *testing.T) {
		clearAll(t)
		setValidReleaseEnv(t, "production")
		setEnv(t, "DATABASE_MIGRATE_URL", "https://owner.example.com/postgres?sslmode=require")

		if _, err := Load(); !errors.Is(err, ErrProductionDatabaseMigrate) {
			t.Fatalf("expected ErrProductionDatabaseMigrate, got %v", err)
		}
	})

	t.Run("owner connection kept separate from the request URL", func(t *testing.T) {
		clearAll(t)
		setValidReleaseEnv(t, "production")

		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.DatabaseMigrateURL != "postgres://owner.example.com:5432/postgres?sslmode=require" {
			t.Fatalf("migrate URL = %q", cfg.DatabaseMigrateURL)
		}
		if cfg.DatabaseMigrateURL == cfg.DatabaseURL {
			t.Fatal("migrate URL must not be replaced by the request URL in release environments")
		}
		if cfg.MigrateOnStart {
			t.Fatal("release servers must not migrate at startup even when the owner URL is visible")
		}
	})
}

func TestLoad_DevelopmentDefaultsMigrateURLToDatabaseURL(t *testing.T) {
	clearAll(t)
	setValidDevelopmentEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DatabaseMigrateURL != cfg.DatabaseURL {
		t.Fatalf("migrate URL = %q, want DATABASE_URL %q", cfg.DatabaseMigrateURL, cfg.DatabaseURL)
	}
	if !cfg.MigrateOnStart {
		t.Fatal("development must migrate at startup")
	}

	setEnv(t, "DATABASE_MIGRATE_URL", "postgres://owner")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DatabaseMigrateURL != "postgres://owner" {
		t.Fatalf("explicit development migrate URL = %q", cfg.DatabaseMigrateURL)
	}
}

func TestLoad_ProductionRequiresDatabaseTLS(t *testing.T) {
	for _, tc := range []struct {
		name, key, value string
	}{
		{"query URL without sslmode", "DATABASE_URL", "postgres://app.example.com:6543/postgres"},
		{"query URL sslmode=prefer", "DATABASE_URL", "postgres://app.example.com:6543/postgres?sslmode=prefer"},
		{"query URL sslmode=disable", "DATABASE_URL", "postgres://app.example.com:6543/postgres?sslmode=disable"},
		{"lock URL without sslmode", "DATABASE_LOCK_URL", "postgres://app.example.com:5432/postgres"},
		{"lock URL sslmode=allow", "DATABASE_LOCK_URL", "postgres://app.example.com:5432/postgres?sslmode=allow"},
		{"migrate URL without sslmode", "DATABASE_MIGRATE_URL", "postgres://owner.example.com:5432/postgres"},
		{"migrate URL sslmode=disable", "DATABASE_MIGRATE_URL", "postgres://owner.example.com:5432/postgres?sslmode=disable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearAll(t)
			setValidReleaseEnv(t, "production")
			setEnv(t, tc.key, tc.value)
			if _, err := Load(); !errors.Is(err, ErrProductionDatabaseTLS) {
				t.Fatalf("expected ErrProductionDatabaseTLS, got %v", err)
			}
		})
	}

	for _, mode := range []string{"require", "verify-ca", "verify-full"} {
		t.Run("accepts sslmode="+mode, func(t *testing.T) {
			clearAll(t)
			setValidReleaseEnv(t, "production")
			setEnv(t, "DATABASE_URL", "postgres://app.example.com:6543/postgres?sslmode="+mode)
			setEnv(t, "DATABASE_LOCK_URL", "postgres://app.example.com:5432/postgres?sslmode="+mode)
			setEnv(t, "DATABASE_MIGRATE_URL", "postgres://owner.example.com:5432/postgres?sslmode="+mode)
			if _, err := Load(); err != nil {
				t.Fatalf("sslmode=%s rejected: %v", mode, err)
			}
		})
	}

	t.Run("development does not require TLS", func(t *testing.T) {
		clearAll(t)
		setValidDevelopmentEnv(t)
		if _, err := Load(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestLoad_RejectsInvalidDatabasePool(t *testing.T) {
	for _, tc := range []struct {
		name  string
		key   string
		value string
	}{
		{name: "zero max", key: "DATABASE_MAX_CONNS", value: "0"},
		{name: "negative min", key: "DATABASE_MIN_CONNS", value: "-1"},
		{name: "zero lock max", key: "DATABASE_LOCK_MAX_CONNS", value: "0"},
		{name: "invalid lifetime", key: "DATABASE_MAX_CONN_LIFETIME", value: "later"},
		{name: "zero idle", key: "DATABASE_MAX_CONN_IDLE_TIME", value: "0s"},
		{name: "negative health", key: "DATABASE_HEALTH_CHECK_PERIOD", value: "-1s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearAll(t)
			setValidDevelopmentEnv(t)
			setEnv(t, tc.key, tc.value)

			if _, err := Load(); !errors.Is(err, ErrInvalidDatabasePool) {
				t.Fatalf("expected ErrInvalidDatabasePool, got %v", err)
			}
		})
	}

	t.Run("unset min follows a lowered max", func(t *testing.T) {
		clearAll(t)
		setValidDevelopmentEnv(t)
		setEnv(t, "DATABASE_MAX_CONNS", "4")

		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.DatabaseMinConns != 4 {
			t.Fatalf("DatabaseMinConns = %d, want 4", cfg.DatabaseMinConns)
		}
	})

	t.Run("min exceeds max", func(t *testing.T) {
		clearAll(t)
		setValidDevelopmentEnv(t)
		setEnv(t, "DATABASE_MAX_CONNS", "2")
		setEnv(t, "DATABASE_MIN_CONNS", "3")

		if _, err := Load(); !errors.Is(err, ErrInvalidDatabasePool) {
			t.Fatalf("expected ErrInvalidDatabasePool, got %v", err)
		}
	})
}

func TestReleaseArtifactsRequireExplicitProductionEnvironment(t *testing.T) {
	read := func(relativePath string) string {
		t.Helper()
		body, err := os.ReadFile(relativePath)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}

	if dockerfile := read("../../Dockerfile"); !strings.Contains(dockerfile, "ENV ENVIRONMENT=production") {
		t.Fatal("production image does not default ENVIRONMENT to production")
	}
	if runbook := read("../../docs/RELEASE_RUNBOOK.md"); !strings.Contains(runbook, "`ENVIRONMENT=production`") {
		t.Fatal("release runbook does not require the effective production environment")
	}
	if readme := read("../../README.md"); !strings.Contains(readme, "| `ENVIRONMENT` | Yes |") {
		t.Fatal("README does not mark ENVIRONMENT as required")
	}
	if example := read("../../.env.example"); !strings.Contains(example, "ENVIRONMENT=development") {
		t.Fatal(".env.example does not select an explicit local environment")
	}
}

func TestLoad_ProgramGenerationDefaultsAndOverrides(t *testing.T) {
	clearAll(t)
	setValidDevelopmentEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	// Spec 016 FR-001: the rules engine serves by default, with or without a key.
	if cfg.ProgramGenerationUsesModel() || cfg.ProgramGenerationProvider != ProgramGenerationProviderRules || cfg.ProgramGenerationProviderFallback {
		t.Fatalf("default provider must be rules without a fallback: %+v", cfg)
	}
	if cfg.ProgramGenerationModel != DefaultProgramGenerationModel || cfg.ProgramGenerationDailyLimit != DefaultProgramGenerationDailyLimit || cfg.ProgramGenerationTimeout != DefaultProgramGenerationTimeout || cfg.AnthropicBaseURL != "" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	setEnv(t, "ANTHROPIC_API_KEY", " sk-test ")
	setEnv(t, "ANTHROPIC_BASE_URL", "http://127.0.0.1:9999/")
	setEnv(t, "PROGRAM_GENERATION_MODEL", "claude-sonnet-5-5")
	setEnv(t, "PROGRAM_GENERATION_DAILY_LIMIT", "2")
	setEnv(t, "PROGRAM_GENERATION_TIMEOUT", "10s")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.ProgramGenerationUsesModel() || cfg.ProgramGenerationProvider != ProgramGenerationProviderRules {
		t.Fatalf("a key alone must not switch to the model provider: %+v", cfg)
	}
	setEnv(t, "PROGRAM_GENERATION_PROVIDER", "model")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.ProgramGenerationUsesModel() || cfg.AnthropicAPIKey != "sk-test" || cfg.AnthropicBaseURL != "http://127.0.0.1:9999" ||
		cfg.ProgramGenerationModel != "claude-sonnet-5-5" || cfg.ProgramGenerationDailyLimit != 2 || cfg.ProgramGenerationTimeout != 10*time.Second {
		t.Fatalf("overrides not applied: %+v", cfg)
	}

	setEnv(t, "PROGRAM_GENERATION_DAILY_LIMIT", "0")
	if _, err := Load(); err == nil {
		t.Fatal("a zero daily limit must fail to load")
	}
	setEnv(t, "PROGRAM_GENERATION_DAILY_LIMIT", "2")

	// "model" without a key falls back to rules and says so; an unknown value fails.
	setEnv(t, "ANTHROPIC_API_KEY", "")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.ProgramGenerationUsesModel() || !cfg.ProgramGenerationProviderFallback || cfg.ProgramGenerationProvider != ProgramGenerationProviderRules {
		t.Fatalf("model without a key must fall back to rules with a flag: %+v", cfg)
	}
	setEnv(t, "PROGRAM_GENERATION_PROVIDER", "oracle")
	if _, err := Load(); err == nil {
		t.Fatal("an unknown provider must fail to load")
	}
	setEnv(t, "PROGRAM_GENERATION_DAILY_LIMIT", "5")
	setEnv(t, "PROGRAM_GENERATION_TIMEOUT", "never")
	if _, err := Load(); err == nil {
		t.Fatal("an unparsable timeout must fail to load")
	}
}

func TestLoad_PrepDraftSettings(t *testing.T) {
	clearAll(t)
	setValidDevelopmentEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	// Without a key the engine writes every draft, and nothing is flagged.
	if cfg.PrepDraftUsesClaude() || cfg.PrepDraftProvider != PrepDraftProviderEngine || cfg.PrepDraftProviderFallback {
		t.Fatalf("no key must mean the engine without a fallback: %+v", cfg)
	}
	if cfg.PrepDraftModel != DefaultPrepDraftModel || cfg.PrepDraftDailyLimit != DefaultPrepDraftDailyLimit || cfg.PrepDraftTimeout != DefaultPrepDraftTimeout {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if DefaultPrepDraftModel != "claude-opus-5-6" || DefaultPrepDraftDailyLimit != 10 || DefaultPrepDraftTimeout != 30*time.Second {
		t.Fatal("the documented defaults changed")
	}

	// Asking for Claude without a key falls back to the engine and says so.
	setEnv(t, "PREP_DRAFT_PROVIDER", " Claude ")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.PrepDraftUsesClaude() || !cfg.PrepDraftProviderFallback {
		t.Fatalf("claude without a key must fall back with a flag: %+v", cfg)
	}

	// A key alone turns nothing on (spec 051 FR-028 as amended): the same key
	// may be there for program generation.
	setEnv(t, "PREP_DRAFT_PROVIDER", "")
	setEnv(t, "ANTHROPIC_API_KEY", "sk-test")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.PrepDraftUsesClaude() || cfg.PrepDraftProvider != PrepDraftProviderEngine || cfg.PrepDraftProviderFallback {
		t.Fatalf("a key alone must leave the engine writing, without a flag: %+v", cfg)
	}

	// Claude asked for by name, with a key, is the writer.
	setEnv(t, "PREP_DRAFT_PROVIDER", "claude")
	setEnv(t, "PREP_DRAFT_MODEL", " claude-sonnet-5-6 ")
	setEnv(t, "PREP_DRAFT_DAILY_LIMIT", "3")
	setEnv(t, "PREP_DRAFT_TIMEOUT", "12s")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.PrepDraftUsesClaude() || cfg.PrepDraftProviderFallback || cfg.PrepDraftModel != "claude-sonnet-5-6" || cfg.PrepDraftDailyLimit != 3 || cfg.PrepDraftTimeout != 12*time.Second {
		t.Fatalf("overrides not applied: %+v", cfg)
	}
	// Program generation keeps its own switch: a key alone does not move it.
	if cfg.ProgramGenerationUsesModel() {
		t.Fatalf("the prep setting changed program generation: %+v", cfg)
	}

	// "engine" forces the engine even with a key.
	setEnv(t, "PREP_DRAFT_PROVIDER", "engine")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.PrepDraftUsesClaude() || cfg.PrepDraftProviderFallback {
		t.Fatalf("engine must win over a key: %+v", cfg)
	}

	setEnv(t, "PREP_DRAFT_PROVIDER", "oracle")
	if _, err := Load(); err == nil {
		t.Fatal("an unknown provider must fail to load")
	}
	setEnv(t, "PREP_DRAFT_PROVIDER", "claude")
	setEnv(t, "PREP_DRAFT_DAILY_LIMIT", "0")
	if _, err := Load(); err == nil {
		t.Fatal("a zero daily limit must fail to load")
	}
	setEnv(t, "PREP_DRAFT_DAILY_LIMIT", "10")
	setEnv(t, "PREP_DRAFT_TIMEOUT", "soon")
	if _, err := Load(); err == nil {
		t.Fatal("an unparsable timeout must fail to load")
	}
}

func TestLoad_ReleaseEnvironmentsStartWithoutProviderKey(t *testing.T) {
	clearAll(t)
	setValidReleaseEnv(t, "production")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("production must start without a provider key: %v", err)
	}
	if cfg.ProgramGenerationUsesModel() || cfg.ProgramGenerationProvider != ProgramGenerationProviderRules {
		t.Fatalf("release environments serve drafts from the rules engine without a key: %+v", cfg)
	}
}

func TestLoad_ReleaseRejectsOwnerRequestConnection(t *testing.T) {
	tests := []struct {
		name       string
		requestURL string
		migrateURL string
		allow      string
		wantErr    bool
	}{
		{name: "runtime role", requestURL: "postgres://gym_pulse_api.ref:secret@pooler.example.com:6543/postgres?sslmode=require", migrateURL: "postgres://postgres.ref:secret@pooler.example.com:5432/postgres?sslmode=require"},
		{name: "same role as the migrator", requestURL: "postgres://owner:secret@db.example.com:5432/postgres?sslmode=require", migrateURL: "postgres://owner:other@db.example.com:5432/postgres?sslmode=require", wantErr: true},
		{name: "Supabase owner through the pooler", requestURL: "postgres://postgres.ref:secret@pooler.example.com:6543/postgres?sslmode=require", migrateURL: "postgres://postgres:secret@db.example.com:5432/postgres?sslmode=require", wantErr: true},
		{name: "supabase_admin", requestURL: "postgres://supabase_admin:secret@db.example.com:5432/postgres?sslmode=require", migrateURL: "postgres://owner:secret@db.example.com:5432/postgres?sslmode=require", wantErr: true},
		{name: "explicit bootstrap override", requestURL: "postgres://postgres:secret@db.example.com:5432/postgres?sslmode=require", migrateURL: "postgres://postgres:secret@db.example.com:5432/postgres?sslmode=require", allow: "true"},
		{name: "override needs the exact value", requestURL: "postgres://postgres:secret@db.example.com:5432/postgres?sslmode=require", migrateURL: "postgres://postgres:secret@db.example.com:5432/postgres?sslmode=require", allow: "yes", wantErr: true},
		{name: "runtime role without a migrate URL", requestURL: "postgres://gym_pulse_api.ref:secret@pooler.example.com:6543/postgres?sslmode=require"},
		{name: "Supabase owner without a migrate URL", requestURL: "postgres://postgres.ref:secret@pooler.example.com:6543/postgres?sslmode=require", wantErr: true},
		{name: "supabase_admin without a migrate URL", requestURL: "postgres://supabase_admin:secret@db.example.com:5432/postgres?sslmode=require", wantErr: true},
	}
	for _, environment := range []string{"staging", "production"} {
		for _, tt := range tests {
			t.Run(environment+"/"+tt.name, func(t *testing.T) {
				clearAll(t)
				setValidReleaseEnv(t, environment)
				setEnv(t, "DATABASE_URL", tt.requestURL)
				setEnv(t, "DATABASE_MIGRATE_URL", tt.migrateURL)
				setEnv(t, "ALLOW_OWNER_DATABASE_URL", tt.allow)

				_, err := Load()
				if tt.wantErr != errors.Is(err, ErrProductionOwnerConnection) {
					t.Fatalf("Load() error = %v, want ErrProductionOwnerConnection: %t", err, tt.wantErr)
				}
				if !tt.wantErr && err != nil {
					t.Fatalf("Load() error = %v", err)
				}
			})
		}
	}
}

func TestLoad_DevelopmentAllowsOwnerRequestConnection(t *testing.T) {
	clearAll(t)
	setEnv(t, "ENVIRONMENT", "development")
	setEnv(t, "SUPABASE_JWT_SECRET", "local-secret")
	setEnv(t, "DATABASE_URL", "postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable")

	if _, err := Load(); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
}

func TestLoad_AllowedUserIDs(t *testing.T) {
	first := "11111111-1111-4111-8111-111111111111"
	second := "22222222-2222-4222-8222-222222222222"

	t.Run("unset allows everyone", func(t *testing.T) {
		clearAll(t)
		setValidDevelopmentEnv(t)
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.AllowedUserIDs) != 0 {
			t.Fatalf("AllowedUserIDs = %v, want empty", cfg.AllowedUserIDs)
		}
	})

	t.Run("parses a trimmed list and skips blanks", func(t *testing.T) {
		clearAll(t)
		setValidDevelopmentEnv(t)
		setEnv(t, "ALLOWED_USER_IDS", " "+first+" ,, "+second+",")
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.AllowedUserIDs) != 2 || cfg.AllowedUserIDs[0].String() != first || cfg.AllowedUserIDs[1].String() != second {
			t.Fatalf("AllowedUserIDs = %v, want [%s %s]", cfg.AllowedUserIDs, first, second)
		}
	})

	for _, bad := range []string{"not-a-uuid", first + ",owner@example.com", "00000000-0000-0000-0000-000000000000"} {
		t.Run("rejects "+bad, func(t *testing.T) {
			clearAll(t)
			setValidDevelopmentEnv(t)
			setEnv(t, "ALLOWED_USER_IDS", bad)
			if _, err := Load(); !errors.Is(err, ErrInvalidAllowedUserIDs) {
				t.Fatalf("Load() error = %v, want ErrInvalidAllowedUserIDs", err)
			}
		})
	}
}

func TestLoadMigrate(t *testing.T) {
	const ownerURL = "postgres://postgres:secret@db.example.com:5432/postgres?sslmode=require"
	tests := []struct {
		name        string
		environment string
		databaseURL string
		migrateURL  string
		wantURL     string
		wantErr     error
	}{
		{name: "release uses the explicit owner URL", environment: "production", migrateURL: ownerURL, wantURL: ownerURL},
		{name: "release ignores DATABASE_URL", environment: "staging", databaseURL: ownerURL, wantErr: ErrMissingMigrateURL},
		{name: "release rejects the transaction pooler", environment: "production", migrateURL: "postgres://postgres:secret@pooler.example.com:6543/postgres?sslmode=require", wantErr: ErrProductionDatabaseMigrate},
		{name: "release rejects plaintext", environment: "production", migrateURL: "postgres://postgres:secret@db.example.com:5432/postgres", wantErr: ErrProductionDatabaseTLS},
		{name: "development falls back to DATABASE_URL", environment: "development", databaseURL: "postgres://gympulse@localhost/gympulse", wantURL: "postgres://gympulse@localhost/gympulse"},
		{name: "test prefers the explicit migrate URL", environment: "test", databaseURL: "postgres://gym_pulse_api@localhost/gympulse", migrateURL: "postgres://gympulse@localhost/gympulse", wantURL: "postgres://gympulse@localhost/gympulse"},
		{name: "development needs some URL", environment: "development", wantErr: ErrMissingMigrateURL},
		{name: "environment is required", environment: "", migrateURL: ownerURL, wantErr: ErrInvalidEnvironment},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearAll(t)
			setEnv(t, "ENVIRONMENT", tt.environment)
			setEnv(t, "DATABASE_URL", tt.databaseURL)
			setEnv(t, "DATABASE_MIGRATE_URL", tt.migrateURL)

			cfg, err := LoadMigrate()
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("LoadMigrate() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadMigrate() error = %v", err)
			}
			if cfg.DatabaseMigrateURL != tt.wantURL {
				t.Fatalf("DatabaseMigrateURL = %q, want %q", cfg.DatabaseMigrateURL, tt.wantURL)
			}
		})
	}
}
