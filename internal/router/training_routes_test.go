package router

import (
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/gym-pulse/gym-pulse-api/internal/config"
)

func TestTrainingRoutesRegistered(t *testing.T) {
	r := New(&config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	routes, ok := r.(chi.Routes)
	if !ok {
		t.Fatal("router does not expose chi routes")
	}
	found := map[string]bool{}
	if err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		found[method+" "+route] = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{
		"GET /api/v1/training-profile", "PUT /api/v1/training-profile",
		"GET /api/v1/starter-programs", "POST /api/v1/programs/from-starter", "POST /api/v1/programs/adopt-legacy",
		"GET /api/v1/weeks-off", "PUT /api/v1/weeks-off/{week_start}", "DELETE /api/v1/weeks-off/{week_start}",
		"GET /api/v1/weekly-changes", "POST /api/v1/weekly-changes", "POST /api/v1/weekly-changes/{id}/undo",
		"GET /api/v1/exercise-notes", "PUT /api/v1/exercise-notes",
		"GET /api/v1/programs/{id}/recap",
		"POST /api/v1/schedule/materialize", "PUT /api/v1/scheduled-workouts/{id}/sets/{set_id}",
		"POST /api/v1/scheduled-workouts/{id}/complete", "POST /api/v1/scheduled-workouts/{id}/skip", "POST /api/v1/scheduled-workouts/{id}/unskip", "POST /api/v1/scheduled-workouts/{id}/move", "DELETE /api/v1/programs/{id}/", "GET /api/v1/participation",
		"POST /api/v1/plan-transitions/preview", "POST /api/v1/plan-transitions/apply",
		"POST /api/v1/schedule/recover", "PATCH /api/v1/scheduled-workouts/{id}/sets/{set_id}/target",
		"GET /api/v1/sport-activities/", "POST /api/v1/sport-activities/", "GET /api/v1/sport-activities/{id}",
		"POST /api/v1/sport-activities/{id}/link", "POST /api/v1/sport-activities/{id}/unlink",
		"GET /api/v1/nutrition/days", "PUT /api/v1/nutrition/days/{date}", "GET /api/v1/nutrition/target", "PUT /api/v1/nutrition/target",
		"GET /api/v1/nutrition/foods/search", "GET /api/v1/nutrition/foods/barcode/{code}", "GET /api/v1/nutrition/foods/recent",
		"POST /api/v1/nutrition/foods", "PUT /api/v1/nutrition/foods/{id}", "DELETE /api/v1/nutrition/foods/{id}",
		"GET /api/v1/nutrition/days/{date}/entries", "POST /api/v1/nutrition/days/{date}/entries",
		"PUT /api/v1/nutrition/entries/{id}", "DELETE /api/v1/nutrition/entries/{id}", "PUT /api/v1/nutrition/entries/{id}/section",
		"GET /api/v1/nutrition/meals", "POST /api/v1/nutrition/meals", "PUT /api/v1/nutrition/meals/{id}", "DELETE /api/v1/nutrition/meals/{id}",
		"POST /api/v1/nutrition/days/{date}/meal-logs",
		"GET /api/v1/nutrition/prep", "POST /api/v1/nutrition/prep/batches", "PUT /api/v1/nutrition/prep/batches/{id}", "DELETE /api/v1/nutrition/prep/batches/{id}",
		"POST /api/v1/nutrition/days/{date}/prep-logs",
		"POST /api/v1/nutrition/prep/drafts", "POST /api/v1/nutrition/prep/drafts/accept",
		"GET /api/v1/nutrition/calculator/options", "POST /api/v1/nutrition/calculate", "PUT /api/v1/nutrition/profile", "GET /api/v1/nutrition/plan",
		"GET /api/v1/training-blocks/", "POST /api/v1/training-blocks/", "GET /api/v1/training-blocks/{block_id}/",
		"POST /api/v1/training-blocks/{block_id}/exposures", "POST /api/v1/training-blocks/{block_id}/exposures/{exposure_id}/next-morning",
		"POST /api/v1/training-blocks/{block_id}/transitions",
		"GET /api/v1/program-generation", "POST /api/v1/program-generation",
		"GET /api/v1/export", "GET /api/v1/export/workout-sets",
		"GET /api/v1/mobility-sessions/", "POST /api/v1/mobility-sessions/", "GET /api/v1/mobility-sessions/{id}", "DELETE /api/v1/mobility-sessions/{id}",
		"GET /api/v1/knee-kit/days", "PUT /api/v1/knee-kit/days/{date}",
		"GET /api/v1/stretching/library", "PUT /api/v1/stretching/library",
	} {
		if !found[route] {
			t.Errorf("missing route %s", route)
		}
	}
}

func TestProgramGenerationPostIsRateLimitedPerUser(t *testing.T) {
	body, err := os.ReadFile("router.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `r.With(middleware.RateLimitPerUser(middleware.ProgramGenerationLimit)).Post("/program-generation"`) {
		t.Fatal("POST /program-generation must carry the per-user generation limit")
	}
}

func TestPrepDraftPostIsRateLimitedPerUser(t *testing.T) {
	body, err := os.ReadFile("router.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `r.With(middleware.RateLimitPerUser(middleware.PrepDraftLimit)).Post("/prep/drafts", prepHandler.Draft)`) {
		t.Fatal("POST /nutrition/prep/drafts must carry the per-user draft limit")
	}
}

func TestExportRoutesAreRateLimitedPerUser(t *testing.T) {
	body, err := os.ReadFile("router.go")
	if err != nil {
		t.Fatal(err)
	}
	want := "r.Use(middleware.RateLimitPerUser(middleware.ExportLimit))\n\t\t\t\t\tr.Get(\"/export\", exportHandler.Export)\n\t\t\t\t\tr.Get(\"/export/workout-sets\", exportHandler.WorkoutSets)"
	if !strings.Contains(string(body), want) {
		t.Fatal("export routes must share the per-user export limit")
	}
}
