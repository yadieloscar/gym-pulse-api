# Tasks: Swap or skip an exercise during a workout

**Feature ID**: `gympulse-in-workout-exercise-changes` | **Spec**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md)

- [X] T001 `SwapScheduledExerciseRequest` model.
- [X] T002 DAO: swap, skip, shared begin and finish, order shifting.
- [X] T003 Service methods with validation and sport refusal.
- [X] T004 Handlers and routes.
- [X] T005 Integration tests: unstarted swap, started swap, skip, refusals, replay, finished workout.
- [X] T006 Service and handler unit tests.
- [X] T007 `docs/CONTRACTS.md` (contract 1.14.0) and regenerated swagger.
- [X] T008 Fix: a ticked-then-unticked set is open for swap and skip; integration test `TestAnUntickedSetIsOpenForSkipAndSwap`.
- [X] T009 A1: `RemoveScheduledSet` (DAO, shared `lockWorkoutForChange`), service, handler, route; unit and integration tests; `docs/CONTRACTS.md` (contract 1.21.0) and regenerated swagger.
