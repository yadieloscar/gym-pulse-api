package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
	"github.com/gym-pulse/gym-pulse-api/internal/nutritionplan"
)

func testPrepBrief() PrepDraftBrief {
	return PrepDraftBrief{
		Days: 5,
		Meals: []PrepDraftBriefMeal{
			{Section: "lunch", EnergyKcal: 636, ProteinG: 45, CarbsG: 60, FatG: 24},
			{Section: "dinner", EnergyKcal: 636, ProteinG: 45, CarbsG: 60, FatG: 24},
		},
		PreferredProteins: []string{"chicken_breast"},
		PreferredCarbs:    []string{"white_rice", "potatoes"},
		Exclusions:        []string{"nuts"},
		Request:           "spicy, nothing with fish",
		Variant:           2,
	}
}

const goodPrepJSON = `{"reason":"Two bowls that reheat well.","meals":[{"section":"lunch","name":"Chicken and rice bowl","note":"Grill for 12 minutes.","foods":[{"id":"chicken_breast","grams":150},{"id":"white_rice","grams":250}]}]}`

// The brief is the provider boundary: it can hold what to build and the
// athlete's request in words, and nothing about who the athlete is.
func TestPrepDraftBriefHoldsNothingAboutTheAthlete(t *testing.T) {
	allowed := map[string]bool{"Days": true, "Meals": true, "PreferredProteins": true, "PreferredCarbs": true, "Exclusions": true, "Request": true, "Variant": true}
	brief := reflect.TypeOf(PrepDraftBrief{})
	for i := range brief.NumField() {
		if !allowed[brief.Field(i).Name] {
			t.Errorf("PrepDraftBrief gained the field %s: decide whether it may leave the service, then list it here", brief.Field(i).Name)
		}
	}
	meal := reflect.TypeOf(PrepDraftBriefMeal{})
	want := []string{"Section", "EnergyKcal", "ProteinG", "CarbsG", "FatG"}
	got := []string{}
	for i := range meal.NumField() {
		got = append(got, meal.Field(i).Name)
	}
	if !slices.Equal(got, want) {
		t.Errorf("PrepDraftBriefMeal fields = %v, want %v", got, want)
	}
}

func TestBuildPrepDraftRequestSendsOnlyTheBrief(t *testing.T) {
	params := buildPrepDraftRequest("claude-test", testPrepBrief())
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	// Exactly these parts are sent: no user id, no metadata, no tools.
	keys := []string{}
	for key := range body {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if want := []string{"fallbacks", "max_tokens", "messages", "model", "output_config", "system"}; !slices.Equal(keys, want) {
		t.Fatalf("request keys = %v, want %v", keys, want)
	}
	if body["model"] != "claude-test" || body["max_tokens"] != float64(16000) || body["fallbacks"] != "default" {
		t.Errorf("model %v, max_tokens %v, fallbacks %v", body["model"], body["max_tokens"], body["fallbacks"])
	}
	if len(params.Betas) != 1 || params.Betas[0] != "server-side-fallback-2026-07-01" {
		t.Errorf("betas = %v", params.Betas)
	}
	config, _ := body["output_config"].(map[string]any)
	if config["effort"] != "medium" {
		t.Errorf("effort = %v", config["effort"])
	}
	format, _ := config["format"].(map[string]any)
	if format["type"] != "json_schema" || format["schema"] == nil {
		t.Errorf("format = %v", format)
	}

	system, _ := body["system"].([]any)
	if len(system) != 1 {
		t.Fatalf("system has %d blocks", len(system))
	}
	block, _ := system[0].(map[string]any)
	cache, _ := block["cache_control"].(map[string]any)
	if cache["type"] != "ephemeral" {
		t.Errorf("the system block is not marked for caching: %v", block["cache_control"])
	}
	text, _ := block["text"].(string)
	for _, f := range nutritionplan.Pantry() {
		if !strings.Contains(text, "\n"+f.ID+" | ") {
			t.Errorf("the pantry table lacks %s", f.ID)
		}
	}
	// Nothing that varies by request is in the cached part.
	for _, varying := range []string{"spicy", "lunch:", "Days to prep"} {
		if strings.Contains(text, varying) {
			t.Errorf("the system block holds request text %q", varying)
		}
	}

	messages, _ := body["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("%d messages", len(messages))
	}
	message, _ := messages[0].(map[string]any)
	content, _ := message["content"].([]any)
	first, _ := content[0].(map[string]any)
	user, _ := first["text"].(string)
	if message["role"] != "user" || len(content) != 1 {
		t.Fatalf("message = %v", message)
	}
	for _, want := range []string{
		"Days to prep for: 5",
		"- lunch: 636 kcal, 45 g protein, 60 g carbohydrate, 24 g fat",
		"- dinner: 636 kcal, 45 g protein, 60 g carbohydrate, 24 g fat",
		"Preferred protein foods: chicken_breast",
		"Preferred carbohydrate foods: white_rice, potatoes",
		"Never use a food tagged: nuts",
		"This is alternative number 3",
		"The athlete's request, in their words: spicy, nothing with fish",
	} {
		if !strings.Contains(user, want) {
			t.Errorf("the user turn lacks %q:\n%s", want, user)
		}
	}

	// Without the optional parts, their lines are absent.
	plain := buildPrepDraftRequest("claude-test", PrepDraftBrief{Days: 2, Meals: []PrepDraftBriefMeal{{Section: "snacks", EnergyKcal: 300, ProteinG: 20}}})
	plainRaw, _ := json.Marshal(plain.Messages)
	for _, absent := range []string{"Preferred", "Never use", "alternative number", "request, in their words"} {
		if strings.Contains(string(plainRaw), absent) {
			t.Errorf("a plain brief still says %q", absent)
		}
	}
}

// The cached prefix must be the same bytes on every request, whatever the
// athlete asked for.
func TestPrepDraftSystemAndSchemaAreStable(t *testing.T) {
	first, second := prepDraftSystem(), prepDraftSystem()
	if first != second {
		t.Fatal("the system text changes between calls")
	}
	a, _ := json.Marshal(buildPrepDraftRequest("m", testPrepBrief()).OutputConfig)
	b, _ := json.Marshal(buildPrepDraftRequest("m", PrepDraftBrief{Days: 1, Meals: []PrepDraftBriefMeal{{Section: "breakfast"}}}).OutputConfig)
	if !bytes.Equal(a, b) {
		t.Error("the schema depends on the request")
	}
	lines := strings.Split(strings.TrimSpace(strings.SplitN(prepDraftSystem(), "tags):\n", 2)[1]), "\n")
	ids := []string{}
	for _, line := range lines {
		ids = append(ids, strings.SplitN(line, " | ", 2)[0])
	}
	if !slices.IsSorted(ids) || len(ids) != len(nutritionplan.Pantry()) {
		t.Errorf("pantry table ids = %v", ids)
	}

	schema := prepDraftSchema()
	raw, _ := json.Marshal(schema)
	// Only keywords structured output supports: no lengths, counts, or ranges.
	for _, unsupported := range []string{"maxLength", "minLength", "maxItems", "minItems", "minimum", "maximum", "nullable", "pattern"} {
		if strings.Contains(string(raw), `"`+unsupported+`"`) {
			t.Errorf("the schema uses %s", unsupported)
		}
	}
	if strings.Count(string(raw), `"additionalProperties":false`) != 3 {
		t.Errorf("every object must refuse extra fields: %s", raw)
	}
	meals, _ := schema["properties"].(map[string]any)["meals"].(map[string]any)
	meal, _ := meals["items"].(map[string]any)
	foods, _ := meal["properties"].(map[string]any)["foods"].(map[string]any)
	food, _ := foods["items"].(map[string]any)
	enum, _ := food["properties"].(map[string]any)["id"].(map[string]any)["enum"].([]string)
	if len(enum) != len(nutritionplan.Pantry()) || !slices.Contains(enum, "chicken_breast") {
		t.Errorf("food ids in the schema = %v", enum)
	}
	sections, _ := meal["properties"].(map[string]any)["section"].(map[string]any)["enum"].([]string)
	if !slices.Equal(sections, nutritionplan.PrepSections) {
		t.Errorf("headings in the schema = %v", sections)
	}
	// The rules name the same limits the service enforces.
	for _, want := range []string{"at most 60 characters", "at most 600 characters", "at most 300 characters"} {
		if !strings.Contains(prepDraftRules, want) {
			t.Errorf("the rules lack %q", want)
		}
	}
	if model.MaxSavedMealNameLength != 60 || model.MaxPrepNoteLength != 600 || model.MaxPrepDraftReasonLength != 300 {
		t.Error("a limit changed; change the rules text with it")
	}
}

func TestAnthropicPrepDraftWriterParsesAProposal(t *testing.T) {
	server, recorded := newProviderFixture(t, 200, func(w http.ResponseWriter) {
		_, _ = w.Write([]byte(messagesResponse(goodPrepJSON, "end_turn")))
	})
	writer := NewAnthropicPrepDraftWriter("test-key", server.URL, "claude-test", 5*time.Second)
	proposal, err := writer.Write(context.Background(), testPrepBrief())
	if err != nil {
		t.Fatal(err)
	}
	if proposal.Reason != "Two bowls that reheat well." || len(proposal.Meals) != 1 || proposal.Meals[0].Section != "lunch" || proposal.Meals[0].Name != "Chicken and rice bowl" {
		t.Errorf("proposal = %+v", proposal)
	}
	if foods := proposal.Meals[0].Foods; len(foods) != 2 || foods[0] != (PrepDraftProposedFood{ID: "chicken_breast", Grams: 150}) {
		t.Errorf("foods = %+v", proposal.Meals[0].Foods)
	}
	if recorded.headers.Get("X-Api-Key") != "test-key" {
		t.Error("the key was not sent as the API key header")
	}
	if beta := recorded.headers.Get("Anthropic-Beta"); !strings.Contains(beta, "server-side-fallback-2026-07-01") {
		t.Errorf("anthropic-beta = %q", beta)
	}
	if recorded.body["model"] != "claude-test" || recorded.body["fallbacks"] != "default" || recorded.body["stream"] != nil {
		t.Errorf("sent model %v, fallbacks %v, stream %v", recorded.body["model"], recorded.body["fallbacks"], recorded.body["stream"])
	}
	if !strings.Contains(recorded.raw, "spicy, nothing with fish") {
		t.Error("the athlete's request did not reach the provider")
	}
}

func TestAnthropicPrepDraftWriterTreatsEveryFailureAsUnavailable(t *testing.T) {
	const words = "spicy, nothing with fish"
	write := func(body string) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) { _, _ = w.Write([]byte(body)) }
	}
	status := func(code int, body string) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(body))
		}
	}
	cases := map[string]func(http.ResponseWriter){
		"a refusal":                     write(messagesResponse("", "refusal")),
		"an answer cut off":             write(messagesResponse(goodPrepJSON[:40], "max_tokens")),
		"an answer the schema lost":     write(messagesResponse("", "schema_enforcement_failed")),
		"a paused turn":                 write(messagesResponse("", "pause_turn")),
		"a stop reason not known here":  write(messagesResponse(goodPrepJSON, "something_new "+words)),
		"an answer that is not JSON":    write(messagesResponse("Here is your draft: "+words, "end_turn")),
		"an empty answer":               write(messagesResponse("", "end_turn")),
		"a 400 that echoes the request": status(400, `{"type":"error","error":{"type":"invalid_request_error","message":"bad request: `+words+`"}}`),
		"a 429":                         status(429, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`),
		"a 500":                         status(500, `{"type":"error","error":{"type":"api_error","message":"boom"}}`),
		"a 529":                         status(529, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`),
	}
	for name, respond := range cases {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			defer slog.SetDefault(previous)

			server, _ := newProviderFixture(t, 200, respond)
			writer := NewAnthropicPrepDraftWriter("test-key", server.URL, "claude-test", 5*time.Second)
			proposal, err := writer.Write(context.Background(), testPrepBrief())
			if proposal != nil || !errors.Is(err, ErrPrepDraftUnavailable) {
				t.Fatalf("proposal %v, error %v", proposal, err)
			}
			// Neither the error nor the log carries the athlete's words, the answer, or the key.
			for _, secret := range []string{words, "fish", "test-key", "Here is your draft"} {
				if strings.Contains(err.Error(), secret) || strings.Contains(logs.String(), secret) {
					t.Errorf("%q leaked: error %q, logs %s", secret, err, logs.String())
				}
			}
			if logs.Len() == 0 {
				t.Error("a failure was not logged at all")
			}
		})
	}
}

// A bare status with no body at all is unavailable too.
func TestAnthropicPrepDraftWriterTreatsABareStatusAsUnavailable(t *testing.T) {
	for _, status := range []int{401, 403, 404, 503} {
		server, _ := newProviderFixture(t, status, nil)
		writer := NewAnthropicPrepDraftWriter("test-key", server.URL, "claude-test", 5*time.Second)
		if proposal, err := writer.Write(context.Background(), testPrepBrief()); proposal != nil || !errors.Is(err, ErrPrepDraftUnavailable) {
			t.Errorf("status %d: proposal %v, error %v", status, proposal, err)
		}
	}
}

func TestAnthropicPrepDraftWriterLogsOnlyStatusAndTokenCounts(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(previous)

	server, _ := newProviderFixture(t, 200, func(w http.ResponseWriter) {
		_, _ = w.Write([]byte(messagesResponse(goodPrepJSON, "end_turn")))
	})
	writer := NewAnthropicPrepDraftWriter("test-key", server.URL, "claude-test", 5*time.Second)
	if _, err := writer.Write(context.Background(), testPrepBrief()); err != nil {
		t.Fatal(err)
	}
	var line map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &line); err != nil {
		t.Fatalf("one log line was expected: %v\n%s", err, logs.String())
	}
	keys := []string{}
	for key := range line {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	want := []string{"cache_creation_input_tokens", "cache_read_input_tokens", "input_tokens", "level", "model", "msg", "output_tokens", "stop_reason", "time"}
	if !slices.Equal(keys, want) {
		t.Errorf("logged keys = %v, want %v", keys, want)
	}
	if line["input_tokens"] != float64(1200) || line["output_tokens"] != float64(300) || line["stop_reason"] != "end_turn" {
		t.Errorf("logged %v", line)
	}
	for _, secret := range []string{"spicy", "Chicken and rice bowl", "test-key", "reheat"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("%q was logged", secret)
		}
	}
}

func TestAnthropicPrepDraftWriterHonoursTheDeadline(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); server.Close() })
	writer := NewAnthropicPrepDraftWriter("k", server.URL, "m", 5*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := writer.Write(ctx, testPrepBrief())
	if !errors.Is(err, ErrPrepDraftUnavailable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a timeout must be unavailable and say it timed out, got %v", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("deadline not honoured: %v", elapsed)
	}
	// A provider that cannot be reached at all is unavailable too.
	server2 := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := server2.URL
	server2.Close()
	if _, err := NewAnthropicPrepDraftWriter("k", url, "m", time.Second).Write(context.Background(), testPrepBrief()); !errors.Is(err, ErrPrepDraftUnavailable) {
		t.Fatalf("an unreachable provider: %v", err)
	}
}

func TestStopReasonLabel(t *testing.T) {
	for id, want := range map[string]string{"claude-opus-5-6": "claude-opus-5-6", "claude-3.5": "claude-3.5", "": "other", "Claude Opus": "other", strings.Repeat("a", 65): "other", "x\ny": "other"} {
		if got := modelLabel(id); got != want {
			t.Errorf("modelLabel(%q) = %q", id, got)
		}
	}
	for stop, want := range map[string]string{"end_turn": "end_turn", "refusal": "refusal", "max_tokens": "max_tokens", "schema_enforcement_failed": "schema_enforcement_failed", "anything else": "other", "": "other"} {
		if got := stopReasonLabel(stop); got != want {
			t.Errorf("stopReasonLabel(%q) = %q", stop, got)
		}
	}
}

func TestScreenDraftText(t *testing.T) {
	keep := map[string]string{
		"Grill the chicken for 12 minutes at 400 F. Keeps 4 days.": "Grill the chicken for 12 minutes at 400 F. Keeps 4 days.",
		"  Cook 200 g of rice \n\n in 2 cups of water.\t":          "Cook 200 g of rice in 2 cups of water.",
		"Use 93% lean beef and 1 tbsp of oil.":                     "Use 93% lean beef and 1 tbsp of oil.",
		"Bake\x00 at 180\u00b0C for 25 min\u200b.":                 "Bake at 180\u00b0C for 25 min.",
		"High in protein and easy to reheat.":                      "High in protein and easy to reheat.",
		"Use the fat left in the pan. Add 2 potatoes per portion.": "Use the fat left in the pan. Add 2 potatoes per portion.",
	}
	for in, want := range keep {
		got := screenDraftText(in, 600)
		if got == nil || *got != want {
			t.Errorf("screenDraftText(%q) = %v, want %q", in, got, want)
		}
	}
	drop := []string{
		"", "   \n ", "\x00\x01",
		"About 450 kcal a portion.", "Roughly 450 calories each.", "Each has 500 Cal.", "That is 1,900 kJ.",
		"Gives you 35 g of protein.", "With 40g carbs per bowl.", "Only 12 grams fat.", "Has 60 g carbohydrate.", "8 g fiber per bowl.",
		"Protein: 35 g per bowl.", "Carbs 40g, fat 12g.", "Calories: 600", "Protein is 45 grams here.",
		"This covers 30% of your calories.", "About 25% of the daily target.", "40 % protein.",
		"See https://example.com for more.", "Recipe at www.example.com.",
	}
	for _, in := range drop {
		if got := screenDraftText(in, 600); got != nil {
			t.Errorf("screenDraftText(%q) = %q, want nothing", in, *got)
		}
	}
	// Past the limit, text ends on the last full sentence that fits.
	long := "Cook the rice first. Then grill the chicken until done. " + strings.Repeat("Keep going and going. ", 40)
	got := screenDraftText(long, 60)
	if got == nil || *got != "Cook the rice first. Then grill the chicken until done." {
		t.Errorf("cut text = %v", got)
	}
	// No sentence fits: it ends on a whole word. No space at all: nothing.
	if got := screenDraftText(strings.Repeat("word ", 30), 22); got == nil || *got != "word word word word" {
		t.Errorf("cut on a word = %v", got)
	}
	if got := screenDraftText(strings.Repeat("x", 100), 20); got != nil {
		t.Errorf("one unbroken word = %q", *got)
	}
	if cutAtSentence("short", 20) != "short" {
		t.Error("text within the limit was cut")
	}

	if name, ok := screenDraftName("  Chicken,  rice,\nand avocado bowl "); !ok || name != "Chicken, rice, and avocado bowl" {
		t.Errorf("name = %q, %v", name, ok)
	}
	for _, bad := range []string{"", strings.Repeat("Long name ", 7), "Bowl with 40 g of protein", "Chicken bowl (600 kcal)"} {
		if name, ok := screenDraftName(bad); ok {
			t.Errorf("screenDraftName(%q) = %q", bad, name)
		}
	}
}
