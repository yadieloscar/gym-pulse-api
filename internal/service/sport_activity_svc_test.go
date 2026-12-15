package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

type sportActivityRepo struct {
	activities []model.SportActivity
	created    *model.SportActivity
	timezone   string
	key        string
	hash       string
	outcome    model.SportActivityCreateOutcome
	err        error
	linked     *linkCall
	sessions   []model.HealthSession
	deletedOn  string
}

func (r *sportActivityRepo) List(context.Context, uuid.UUID, string, string) ([]model.SportActivity, error) {
	return r.activities, r.err
}
func (r *sportActivityRepo) Get(context.Context, uuid.UUID, uuid.UUID) (*model.SportActivity, error) {
	if r.err != nil {
		return nil, r.err
	}
	return &r.activities[0], nil
}
func (r *sportActivityRepo) Create(_ context.Context, _ uuid.UUID, activity *model.SportActivity, timezone, key, hash string) (*model.SportActivity, model.SportActivityCreateOutcome, error) {
	r.created, r.timezone, r.key, r.hash = activity, timezone, key, hash
	if r.err != nil {
		return nil, model.SportActivityCreated, r.err
	}
	result := *activity
	result.ID = uuid.New()
	return &result, r.outcome, nil
}

func (r *sportActivityRepo) Link(_ context.Context, _ uuid.UUID, activityID uuid.UUID, req model.LinkSportActivityRequest, hash string) (*model.SportSessionLinkResult, bool, error) {
	r.linked = &linkCall{activityID: activityID, link: req, hash: hash}
	if r.err != nil {
		return nil, false, r.err
	}
	return &model.SportSessionLinkResult{SportActivity: model.SportActivity{ID: activityID}}, false, nil
}

func (r *sportActivityRepo) Unlink(_ context.Context, _ uuid.UUID, activityID uuid.UUID, req model.UnlinkSportActivityRequest, localToday, timezone, hash string) (*model.SportSessionLinkResult, bool, error) {
	r.linked = &linkCall{activityID: activityID, unlink: req, localToday: localToday, timezone: timezone, hash: hash}
	if r.err != nil {
		return nil, false, r.err
	}
	return &model.SportSessionLinkResult{SportActivity: model.SportActivity{ID: activityID}}, false, nil
}

func (r *sportActivityRepo) SetHealthSessions(_ context.Context, _ uuid.UUID, activityID uuid.UUID, sessions []model.HealthSession) (*model.SportActivity, error) {
	r.sessions = sessions
	if r.err != nil {
		return nil, r.err
	}
	return &model.SportActivity{ID: activityID, HealthSessions: sessions}, nil
}

func (r *sportActivityRepo) Delete(_ context.Context, _, _ uuid.UUID, localToday, timezone string) error {
	r.deletedOn, r.timezone = localToday, timezone
	return r.err
}

type linkCall struct {
	activityID uuid.UUID
	link       model.LinkSportActivityRequest
	unlink     model.UnlinkSportActivityRequest
	localToday string
	timezone   string
	hash       string
}

type sportProfileRepo struct {
	profile *model.TrainingProfile
	err     error
}

func (r sportProfileRepo) Get(context.Context, uuid.UUID) (*model.TrainingProfile, error) {
	return r.profile, r.err
}
func (sportProfileRepo) Put(context.Context, uuid.UUID, *model.TrainingProfile, int64) error {
	return nil
}

func newSportServiceForTest(repo *sportActivityRepo, timezone string) *sportActivityService {
	svc := &sportActivityService{activities: repo, profiles: sportProfileRepo{profile: &model.TrainingProfile{Timezone: timezone}}}
	svc.now = func() time.Time { return time.Date(2026, 8, 3, 1, 30, 0, 0, time.UTC) }
	return svc
}

func TestSportActivityServiceCreateNormalizesAndUsesProfileCivilDate(t *testing.T) {
	repo := &sportActivityRepo{}
	svc := newSportServiceForTest(repo, "America/Los_Angeles")
	notes := "  Pickup game  "
	got, _, err := svc.Create(context.Background(), uuid.New(), model.CreateSportActivityRequest{
		SportID: " basketball ", SportName: " Basketball ", DurationMinutes: 60,
		Notes: &notes, OperationKey: " sport-op ",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || repo.created.Date != "2026-08-02" {
		t.Fatalf("date=%v want athlete-local 2026-08-02", repo.created)
	}
	if repo.created.SportID != "basketball" || repo.created.SportName != "Basketball" || *repo.created.Notes != "Pickup game" {
		t.Fatalf("request not normalized: %+v", repo.created)
	}
	if repo.timezone != "America/Los_Angeles" || repo.key != "sport-op" || repo.hash == "" {
		t.Fatalf("persistence metadata missing: timezone=%q key=%q hash=%q", repo.timezone, repo.key, repo.hash)
	}
}

func TestSportActivityServiceCreateValidation(t *testing.T) {
	longNotes := strings.Repeat("x", 2001)
	tests := []struct {
		name  string
		req   model.CreateSportActivityRequest
		field string
	}{
		{"future date", model.CreateSportActivityRequest{Date: "2026-08-04", SportID: "tennis", SportName: "Tennis", DurationMinutes: 30, OperationKey: "op"}, "date"},
		{"bad date", model.CreateSportActivityRequest{Date: "08/02/2026", SportID: "tennis", SportName: "Tennis", DurationMinutes: 30, OperationKey: "op"}, "date"},
		{"bad id", model.CreateSportActivityRequest{Date: "2026-08-02", SportID: "Tennis!", SportName: "Tennis", DurationMinutes: 30, OperationKey: "op"}, "sport_id"},
		{"other without custom", model.CreateSportActivityRequest{Date: "2026-08-02", SportID: "other", SportName: "Other", DurationMinutes: 30, OperationKey: "op"}, "sport_name"},
		{"duration", model.CreateSportActivityRequest{Date: "2026-08-02", SportID: "tennis", SportName: "Tennis", DurationMinutes: 0, OperationKey: "op"}, "duration_minutes"},
		{"notes", model.CreateSportActivityRequest{Date: "2026-08-02", SportID: "tennis", SportName: "Tennis", DurationMinutes: 30, Notes: &longNotes, OperationKey: "op"}, "notes"},
		{"operation", model.CreateSportActivityRequest{Date: "2026-08-02", SportID: "tennis", SportName: "Tennis", DurationMinutes: 30}, "operation_key"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, _, err := newSportServiceForTest(&sportActivityRepo{}, "UTC").Create(context.Background(), uuid.New(), test.req)
			var validation *model.ValidationError
			if !errors.As(err, &validation) || validation.Field != test.field {
				t.Fatalf("error=%v want validation field %s", err, test.field)
			}
		})
	}
}

func TestSportActivityServiceRejectsInvalidSavedTimezoneAndRange(t *testing.T) {
	_, _, err := newSportServiceForTest(&sportActivityRepo{}, "Mars/Olympus").Create(context.Background(), uuid.New(), model.CreateSportActivityRequest{})
	var validation *model.ValidationError
	if !errors.As(err, &validation) || validation.Field != "timezone" {
		t.Fatalf("error=%v want timezone validation", err)
	}

	svc := newSportServiceForTest(&sportActivityRepo{}, "UTC")
	for _, dates := range [][2]string{{"bad", "2026-08-02"}, {"2026-08-03", "2026-08-02"}, {"2025-01-01", "2026-08-02"}} {
		if _, err := svc.List(context.Background(), uuid.New(), dates[0], dates[1]); err == nil {
			t.Fatalf("range %v unexpectedly accepted", dates)
		}
	}
}

func TestSportActivityServicePassesThroughRepositories(t *testing.T) {
	want := []model.SportActivity{{ID: uuid.New(), Date: "2026-08-02"}}
	repo := &sportActivityRepo{activities: want}
	svc := newSportServiceForTest(repo, "UTC")
	got, err := svc.List(context.Background(), uuid.New(), "2026-08-01", "2026-08-02")
	if err != nil || len(got) != 1 || got[0].ID != want[0].ID {
		t.Fatalf("list=%+v error=%v", got, err)
	}
	activity, err := svc.Get(context.Background(), uuid.New(), want[0].ID)
	if err != nil || activity.ID != want[0].ID {
		t.Fatalf("get=%+v error=%v", activity, err)
	}

	repo.err = errors.New("database unavailable")
	if _, err := svc.List(context.Background(), uuid.New(), "2026-08-01", "2026-08-02"); err == nil {
		t.Fatal("list error not returned")
	}
	if _, err := svc.Get(context.Background(), uuid.New(), want[0].ID); err == nil {
		t.Fatal("get error not returned")
	}
	if _, _, err := svc.Create(context.Background(), uuid.New(), model.CreateSportActivityRequest{Date: "2026-08-02", SportID: "tennis", SportName: "Tennis", DurationMinutes: 30, OperationKey: "op"}); err == nil {
		t.Fatal("create error not returned")
	}
}

func TestSportActivityServiceReturnsProfileError(t *testing.T) {
	want := errors.New("profile unavailable")
	svc := NewSportActivityService(&sportActivityRepo{}, sportProfileRepo{err: want})
	_, _, err := svc.Create(context.Background(), uuid.New(), model.CreateSportActivityRequest{})
	if !errors.Is(err, want) {
		t.Fatalf("error=%v want profile error", err)
	}
}

func TestSportActivityServiceCreateDefaultsSourceToManual(t *testing.T) {
	repo := &sportActivityRepo{}
	_, outcome, err := newSportServiceForTest(repo, "UTC").Create(context.Background(), uuid.New(), model.CreateSportActivityRequest{
		Date: "2026-08-02", SportID: "tennis", SportName: "Tennis", DurationMinutes: 30, OperationKey: "op",
	})
	if err != nil || outcome != model.SportActivityCreated {
		t.Fatalf("outcome=%v error=%v", outcome, err)
	}
	if repo.created.Source != model.ActivitySourceManual || repo.created.ExternalID != nil {
		t.Fatalf("manual default not applied: %+v", repo.created)
	}
}

func TestSportActivityServiceCreateCarriesImportFields(t *testing.T) {
	repo := &sportActivityRepo{outcome: model.SportActivityExisting}
	external := "  9B3C2E1A-6F0D-4A51-9C7E-2B1F0D8E4A77  "
	_, outcome, err := newSportServiceForTest(repo, "America/New_York").Create(context.Background(), uuid.New(), model.CreateSportActivityRequest{
		Date: "2026-07-30", SportID: "running", SportName: "Running", DurationMinutes: 42, OperationKey: "hk:9B3C",
		Source: model.ActivitySourceAppleHealth, ExternalID: &external,
		DistanceMeters: intPtr(8120), EnergyKcal: intPtr(512), AvgHeartRateBPM: intPtr(151),
	})
	if err != nil {
		t.Fatal(err)
	}
	if outcome != model.SportActivityExisting {
		t.Fatalf("outcome=%v want the DAO outcome passed through", outcome)
	}
	got := repo.created
	if got.Source != model.ActivitySourceAppleHealth || got.ExternalID == nil || *got.ExternalID != "9B3C2E1A-6F0D-4A51-9C7E-2B1F0D8E4A77" {
		t.Fatalf("import identity not carried or trimmed: %+v", got)
	}
	if got.DistanceMeters == nil || *got.DistanceMeters != 8120 || got.EnergyKcal == nil || *got.EnergyKcal != 512 || got.AvgHeartRateBPM == nil || *got.AvgHeartRateBPM != 151 {
		t.Fatalf("measurements not carried: %+v", got)
	}
	if got.Date != "2026-07-30" {
		t.Fatalf("past import date must be accepted as given: %s", got.Date)
	}
}

func TestSportActivityServiceCreateImportValidation(t *testing.T) {
	base := func() model.CreateSportActivityRequest {
		return model.CreateSportActivityRequest{Date: "2026-08-02", SportID: "running", SportName: "Running", DurationMinutes: 42, OperationKey: "op"}
	}
	tests := []struct {
		name  string
		edit  func(*model.CreateSportActivityRequest)
		field string
	}{
		{"manual with identity", func(r *model.CreateSportActivityRequest) { r.ExternalID = strPtr("abc") }, "external_id"},
		{"imported without identity", func(r *model.CreateSportActivityRequest) { r.Source = model.ActivitySourceAppleHealth }, "external_id"},
		{"imported blank identity", func(r *model.CreateSportActivityRequest) {
			r.Source = model.ActivitySourceAppleHealth
			r.ExternalID = strPtr("   ")
		}, "external_id"},
		{"identity too long", func(r *model.CreateSportActivityRequest) {
			r.Source = model.ActivitySourceAppleHealth
			r.ExternalID = strPtr(strings.Repeat("x", 129))
		}, "external_id"},
		{"unknown source", func(r *model.CreateSportActivityRequest) { r.Source = "garmin"; r.ExternalID = strPtr("abc") }, "source"},
		{"distance zero", func(r *model.CreateSportActivityRequest) { r.DistanceMeters = intPtr(0) }, "distance_meters"},
		{"distance too far", func(r *model.CreateSportActivityRequest) { r.DistanceMeters = intPtr(1000001) }, "distance_meters"},
		{"energy zero", func(r *model.CreateSportActivityRequest) { r.EnergyKcal = intPtr(0) }, "energy_kcal"},
		{"energy too high", func(r *model.CreateSportActivityRequest) { r.EnergyKcal = intPtr(20001) }, "energy_kcal"},
		{"heart rate low", func(r *model.CreateSportActivityRequest) { r.AvgHeartRateBPM = intPtr(29) }, "avg_heart_rate_bpm"},
		{"heart rate high", func(r *model.CreateSportActivityRequest) { r.AvgHeartRateBPM = intPtr(251) }, "avg_heart_rate_bpm"},
		{"future import date", func(r *model.CreateSportActivityRequest) {
			r.Date = "2026-08-04"
			r.Source = model.ActivitySourceAppleHealth
			r.ExternalID = strPtr("abc")
		}, "date"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := base()
			test.edit(&req)
			repo := &sportActivityRepo{}
			_, _, err := newSportServiceForTest(repo, "UTC").Create(context.Background(), uuid.New(), req)
			var validation *model.ValidationError
			if !errors.As(err, &validation) || validation.Field != test.field {
				t.Fatalf("error=%v want validation field %s", err, test.field)
			}
			if repo.created != nil {
				t.Fatal("invalid request must not reach the repository")
			}
		})
	}

	// Boundary values are accepted and absent measurements stay absent.
	repo := &sportActivityRepo{}
	req := base()
	req.Source = model.ActivitySourceAppleHealth
	req.ExternalID = strPtr(strings.Repeat("x", 128))
	req.DistanceMeters, req.EnergyKcal, req.AvgHeartRateBPM = intPtr(1000000), intPtr(20000), intPtr(250)
	if _, _, err := newSportServiceForTest(repo, "UTC").Create(context.Background(), uuid.New(), req); err != nil {
		t.Fatalf("upper bounds rejected: %v", err)
	}
	repo = &sportActivityRepo{}
	if _, _, err := newSportServiceForTest(repo, "UTC").Create(context.Background(), uuid.New(), base()); err != nil {
		t.Fatal(err)
	}
	if repo.created.DistanceMeters != nil || repo.created.EnergyKcal != nil || repo.created.AvgHeartRateBPM != nil {
		t.Fatalf("absent measurements must stay nil: %+v", repo.created)
	}
}

func TestSportActivityServiceCreateCarriesScheduledWorkoutLink(t *testing.T) {
	repo := &sportActivityRepo{}
	svc := newSportServiceForTest(repo, "UTC")
	sessionID := uuid.New()
	base := model.CreateSportActivityRequest{SportID: "cycling", SportName: "Cycling", DurationMinutes: 95, OperationKey: "ride-op"}
	linked := base
	linked.ScheduledWorkoutID = &sessionID
	if _, _, err := svc.Create(context.Background(), uuid.New(), linked); err != nil {
		t.Fatal(err)
	}
	if repo.created.ScheduledWorkoutID == nil || *repo.created.ScheduledWorkoutID != sessionID {
		t.Fatalf("link must reach the DAO: %+v", repo.created)
	}
	linkedHash := repo.hash
	if _, _, err := svc.Create(context.Background(), uuid.New(), base); err != nil {
		t.Fatal(err)
	}
	if repo.created.ScheduledWorkoutID != nil {
		t.Fatal("an unlinked request must not invent a link")
	}
	if repo.hash == linkedHash {
		t.Fatal("the operation hash must include scheduled_workout_id so a changed link under the same key conflicts")
	}
	repo.err = &model.SportSessionConflictError{Message: "sport session is already completed", Status: model.WorkoutStatusCompleted}
	_, _, err := svc.Create(context.Background(), uuid.New(), linked)
	var conflict *model.SportSessionConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("DAO conflict must pass through unchanged: %v", err)
	}
}

func TestSportActivityServicePerceivedEffortBounds(t *testing.T) {
	for _, tc := range []struct {
		effort  int
		wantErr bool
	}{{1, false}, {10, false}, {0, true}, {11, true}} {
		repo := &sportActivityRepo{}
		svc := newSportServiceForTest(repo, "UTC")
		effort := tc.effort
		_, _, err := svc.Create(context.Background(), uuid.New(), model.CreateSportActivityRequest{
			SportID: "cycling", SportName: "Cycling", DurationMinutes: 60, OperationKey: "op", PerceivedEffort: &effort,
		})
		var ve *model.ValidationError
		if tc.wantErr {
			if !errors.As(err, &ve) || ve.Field != "perceived_effort" {
				t.Fatalf("effort %d: want 422 perceived_effort, got %v", tc.effort, err)
			}
			continue
		}
		if err != nil || repo.created.PerceivedEffort == nil || *repo.created.PerceivedEffort != tc.effort {
			t.Fatalf("effort %d must reach the DAO: %+v err=%v", tc.effort, repo.created, err)
		}
	}
}

func TestSportActivityServiceLinkAndUnlinkValidateAndPassThrough(t *testing.T) {
	repo := &sportActivityRepo{}
	svc := newSportServiceForTest(repo, "America/Los_Angeles")
	activityID, sessionID := uuid.New(), uuid.New()

	for _, tc := range []struct {
		name  string
		req   model.LinkSportActivityRequest
		field string
	}{
		{"missing session", model.LinkSportActivityRequest{ExpectedRevision: 1, OperationKey: "k"}, "scheduled_workout_id"},
		{"missing key", model.LinkSportActivityRequest{ScheduledWorkoutID: sessionID, ExpectedRevision: 1}, "operation_key"},
		{"missing revision", model.LinkSportActivityRequest{ScheduledWorkoutID: sessionID, OperationKey: "k"}, "expected_revision"},
	} {
		_, err := svc.Link(context.Background(), uuid.New(), activityID, tc.req)
		var ve *model.ValidationError
		if !errors.As(err, &ve) || ve.Field != tc.field {
			t.Fatalf("%s: want 422 %s, got %v", tc.name, tc.field, err)
		}
	}
	if _, err := svc.Link(context.Background(), uuid.New(), activityID, model.LinkSportActivityRequest{ScheduledWorkoutID: sessionID, ExpectedRevision: 3, OperationKey: " link-1 "}); err != nil {
		t.Fatal(err)
	}
	if repo.linked.activityID != activityID || repo.linked.link.OperationKey != "link-1" || repo.linked.hash == "" {
		t.Fatalf("link must reach the DAO normalized: %+v", repo.linked)
	}
	linkHash := repo.linked.hash

	if _, err := svc.Unlink(context.Background(), uuid.New(), activityID, model.UnlinkSportActivityRequest{ExpectedRevision: 4, OperationKey: "unlink-1"}); err != nil {
		t.Fatal(err)
	}
	// newSportServiceForTest pins now to 2026-08-03 01:30 UTC, which is 2026-08-02 in Los Angeles.
	if repo.linked.localToday != "2026-08-02" || repo.linked.timezone != "America/Los_Angeles" || repo.linked.hash == linkHash {
		t.Fatalf("unlink must carry the athlete-local today and its own hash: %+v", repo.linked)
	}
	_, err := svc.Unlink(context.Background(), uuid.New(), activityID, model.UnlinkSportActivityRequest{OperationKey: "unlink-2"})
	var ve *model.ValidationError
	if !errors.As(err, &ve) || ve.Field != "expected_revision" {
		t.Fatalf("unlink without a revision must be 422: %v", err)
	}
}

func appleSession(id string) model.HealthSession {
	return model.HealthSession{Source: model.ActivitySourceAppleHealth, ExternalID: id}
}

func volleyballLog() model.CreateSportActivityRequest {
	return model.CreateSportActivityRequest{Date: "2026-08-01", SportID: "volleyball", SportName: "Volleyball", DurationMinutes: 92, OperationKey: "log"}
}

func TestSportActivityServiceCreateWithHealthSessions(t *testing.T) {
	repo := &sportActivityRepo{}
	svc := newSportServiceForTest(repo, "America/Los_Angeles")
	startedAt := "2026-08-01T18:30:00.5-07:00"
	req := volleyballLog()
	req.StartedAt = &startedAt
	req.HealthSessions = []model.HealthSession{appleSession(" ring "), appleSession("watch"), appleSession("ring")}
	if _, _, err := svc.Create(context.Background(), uuid.New(), req); err != nil {
		t.Fatal(err)
	}
	want := []model.HealthSession{appleSession("ring"), appleSession("watch")}
	if !slices.Equal(repo.created.HealthSessions, want) {
		t.Errorf("sessions=%v want trimmed, unique, ordered %v", repo.created.HealthSessions, want)
	}
	if wantAt := time.Date(2026, 8, 2, 1, 30, 0, 500_000_000, time.UTC); repo.created.StartedAt == nil || !repo.created.StartedAt.Equal(wantAt) {
		t.Errorf("started_at=%v want %v", repo.created.StartedAt, wantAt)
	}

	first := repo.hash
	req.HealthSessions = []model.HealthSession{appleSession("watch"), appleSession("ring")}
	if _, _, err := svc.Create(context.Background(), uuid.New(), req); err != nil {
		t.Fatal(err)
	}
	if repo.hash != first {
		t.Error("the same sessions in another order must hash the same")
	}
}

// TestSportActivityServiceCreateHashUnchangedWithoutNewFields pins the hash of
// a request stored before contract 1.26.0, so a retried import still replays.
func TestSportActivityServiceCreateHashUnchangedWithoutNewFields(t *testing.T) {
	repo := &sportActivityRepo{}
	svc := newSportServiceForTest(repo, "UTC")
	req := volleyballLog()
	req.HealthSessions = []model.HealthSession{}
	if _, _, err := svc.Create(context.Background(), uuid.New(), req); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(`{"date":"2026-08-01","sport_id":"volleyball","sport_name":"Volleyball","duration_minutes":92,"operation_key":"log","source":"manual"}`))
	if want := hex.EncodeToString(digest[:]); repo.hash != want {
		t.Errorf("hash=%s want %s", repo.hash, want)
	}
}

func TestSportActivityServiceRejectsInvalidHealthSessions(t *testing.T) {
	external := "hk-1"
	tests := []struct {
		name  string
		edit  func(*model.CreateSportActivityRequest)
		field string
	}{
		{name: "six sessions", field: "health_sessions", edit: func(r *model.CreateSportActivityRequest) {
			for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
				r.HealthSessions = append(r.HealthSessions, appleSession(id))
			}
		}},
		{name: "blank identity", field: "health_sessions", edit: func(r *model.CreateSportActivityRequest) {
			r.HealthSessions = []model.HealthSession{appleSession("  ")}
		}},
		{name: "long identity", field: "health_sessions", edit: func(r *model.CreateSportActivityRequest) {
			r.HealthSessions = []model.HealthSession{appleSession(strings.Repeat("x", 129))}
		}},
		{name: "manual source", field: "health_sessions", edit: func(r *model.CreateSportActivityRequest) {
			r.HealthSessions = []model.HealthSession{{Source: model.ActivitySourceManual, ExternalID: "x"}}
		}},
		{name: "sessions on an import", field: "health_sessions", edit: func(r *model.CreateSportActivityRequest) {
			r.Source, r.ExternalID = model.ActivitySourceAppleHealth, &external
			r.HealthSessions = []model.HealthSession{appleSession("x")}
		}},
		{name: "start without an offset", field: "started_at", edit: func(r *model.CreateSportActivityRequest) {
			value := "2026-08-01T18:30:00"
			r.StartedAt = &value
		}},
		{name: "start in the future", field: "started_at", edit: func(r *model.CreateSportActivityRequest) {
			value := "2026-08-03T01:30:01Z"
			r.StartedAt = &value
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repo := &sportActivityRepo{}
			req := volleyballLog()
			test.edit(&req)
			_, _, err := newSportServiceForTest(repo, "UTC").Create(context.Background(), uuid.New(), req)
			var validation *model.ValidationError
			if !errors.As(err, &validation) || validation.Field != test.field {
				t.Fatalf("error=%v want a validation error on %s", err, test.field)
			}
			if repo.created != nil {
				t.Error("nothing may be written")
			}
		})
	}
}

func TestSportActivityServiceSetHealthSessions(t *testing.T) {
	repo := &sportActivityRepo{}
	svc := newSportServiceForTest(repo, "UTC")
	id := uuid.New()
	var validation *model.ValidationError
	for name, sessions := range map[string][]model.HealthSession{"missing": nil, "blank": {appleSession("")}} {
		if _, err := svc.SetHealthSessions(context.Background(), uuid.New(), id, model.SetHealthSessionsRequest{HealthSessions: sessions}); !errors.As(err, &validation) {
			t.Errorf("%s: error=%v want validation", name, err)
		}
	}
	if _, err := svc.SetHealthSessions(context.Background(), uuid.New(), id, model.SetHealthSessionsRequest{HealthSessions: []model.HealthSession{appleSession(" a ")}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(repo.sessions, []model.HealthSession{appleSession("a")}) {
		t.Errorf("sessions=%v", repo.sessions)
	}
	if _, err := svc.SetHealthSessions(context.Background(), uuid.New(), id, model.SetHealthSessionsRequest{HealthSessions: []model.HealthSession{}}); err != nil || len(repo.sessions) != 0 {
		t.Errorf("an empty list must detach every session: sessions=%v error=%v", repo.sessions, err)
	}
}

func TestSportActivityServiceDeleteUsesProfileCivilDate(t *testing.T) {
	repo := &sportActivityRepo{}
	if err := newSportServiceForTest(repo, "America/Los_Angeles").Delete(context.Background(), uuid.New(), uuid.New()); err != nil {
		t.Fatal(err)
	}
	if repo.deletedOn != "2026-08-02" || repo.timezone != "America/Los_Angeles" {
		t.Errorf("today=%s timezone=%s", repo.deletedOn, repo.timezone)
	}
	if err := newSportServiceForTest(repo, "Not/AZone").Delete(context.Background(), uuid.New(), uuid.New()); err == nil {
		t.Error("an invalid saved timezone must be refused")
	}
	svc := &sportActivityService{activities: repo, profiles: sportProfileRepo{err: errors.New("down")}, now: time.Now}
	if err := svc.Delete(context.Background(), uuid.New(), uuid.New()); err == nil {
		t.Error("a profile failure must be returned")
	}
}
