package dao

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestPrepDraftDAOReserveKeepsAtomicOrder(t *testing.T) {
	body, err := os.ReadFile("prep_draft_dao.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	start := strings.Index(source, "func (r *prepDraftDAO) Reserve(")
	if start < 0 {
		t.Fatal("Reserve not found")
	}
	markers := []string{
		"lockUserDomain(ctx, tx, prepDraftLockNamespace",
		"livePrepDraftCountQuery",
		"if used >= limit {",
		"INSERT INTO prep_draft_generations",
		"tx.Commit(ctx)",
	}
	last := -1
	for _, marker := range markers {
		position := strings.Index(source[start:], marker)
		if position < 0 {
			t.Fatalf("reservation missing %q", marker)
		}
		if position <= last {
			t.Fatalf("%q is out of transactional order", marker)
		}
		last = position
	}
	if strings.Count(source, "defer tx.Rollback(ctx)") != 1 {
		t.Fatal("early returns rely on one deferred rollback")
	}
}

func TestPrepDraftDAOCountPredicateAndOwnership(t *testing.T) {
	body, err := os.ReadFile("prep_draft_dao.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, invariant := range []string{
		"WHERE user_id=$1 AND local_date=$2",
		"(status = 'succeeded' OR (status = 'pending' AND created_at > now() - $3::interval))",
		"WHERE id=$1 AND status = 'pending'",
		"VALUES ($1, $2, $3, 'pending', $4)",
	} {
		if !strings.Contains(source, invariant) {
			t.Errorf("prep draft DAO missing %q", invariant)
		}
	}
	statements := regexp.MustCompile(`(?s)(SELECT|INSERT INTO|UPDATE)[^;]*?prep_draft_generations[^;]*?(WHERE|VALUES)[^`+"`"+`]*`).FindAllString(source, -1)
	if len(statements) < 3 {
		t.Fatalf("expected count, insert, and update statements, found %d", len(statements))
	}
	for _, statement := range statements {
		if !strings.Contains(statement, "user_id") && !strings.Contains(statement, "WHERE id=$1") {
			t.Errorf("statement not scoped: %s", statement)
		}
	}
	// The ledger holds a count and nothing a draft says.
	if regexp.MustCompile(`(?i)(UPDATE|INSERT INTO|DELETE FROM)\s+(saved_meals|prep_batches|food_entries|nutrition_days)`).MatchString(source) {
		t.Fatal("the ledger must not write meals, batches, or days")
	}
}

func TestAccountCleanupIncludesPrepDraftGenerations(t *testing.T) {
	body, err := os.ReadFile("account_dao.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "DELETE FROM prep_draft_generations WHERE user_id = $1") {
		t.Fatal("account cleanup does not delete owned prep draft generations")
	}
}

func TestPrepDraftDAOPendingWindowIsSeconds(t *testing.T) {
	dao, ok := NewPrepDraftDAO(nil, 55*time.Second).(*prepDraftDAO)
	if !ok || dao.pendingWindow != "55 seconds" {
		t.Fatalf("pending window not derived from the duration: %+v", dao)
	}
}

// The ledger table has no column that could hold a draft or a request.
func TestPrepDraftLedgerStoresNoDraftContent(t *testing.T) {
	body, err := os.ReadFile("../../migrations/065_create_prep_draft_generations.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	table := string(body)
	start, end := strings.Index(table, "CREATE TABLE"), strings.Index(table, ");")
	if start < 0 || end < start {
		t.Fatal("table definition not found")
	}
	columns := []string{}
	for _, line := range strings.Split(table[start:end], "\n")[1:] {
		fields := strings.Fields(line)
		if len(fields) > 1 && fields[0] != "CONSTRAINT" && fields[0] != "CHECK" && !strings.HasPrefix(fields[0], "--") {
			columns = append(columns, fields[0])
		}
	}
	want := "id user_id local_date status model created_at completed_at"
	if got := strings.Join(columns, " "); got != want {
		t.Fatalf("ledger columns = %q, want %q", got, want)
	}
}

func TestNumberedMealName(t *testing.T) {
	long := strings.Repeat("abcdefghij", 6)
	cases := []struct {
		name string
		n    int
		want string
	}{
		{"Chicken bowl", 1, "Chicken bowl"},
		{"Chicken bowl", 0, "Chicken bowl"},
		{"Chicken bowl", 2, "Chicken bowl 2"},
		{"Chicken bowl", 99, "Chicken bowl 99"},
		{long, 1, long},
		{long, 2, long[:58] + " 2"},
		{long, 10, long[:57] + " 10"},
		// The name is shortened by runes, and never left ending in a space.
		{strings.Repeat("é", 60), 3, strings.Repeat("é", 58) + " 3"},
		{strings.Repeat("a", 57) + " bc", 2, strings.Repeat("a", 57) + " 2"},
	}
	for _, c := range cases {
		got := numberedMealName(c.name, c.n)
		if got != c.want {
			t.Errorf("numberedMealName(%q, %d) = %q, want %q", c.name, c.n, got, c.want)
		}
		if len([]rune(got)) > 60 {
			t.Errorf("%q is longer than a saved meal's name may be", got)
		}
	}
}
