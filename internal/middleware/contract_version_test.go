package middleware

import (
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestContractVersionMiddleware(t *testing.T) {
	statuses := []int{http.StatusOK, http.StatusUnprocessableEntity, http.StatusInternalServerError}
	for _, status := range statuses {
		handler := ContractVersionMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil))
		if got := rec.Header().Get(ContractVersionHeader); got != ContractVersion {
			t.Errorf("status %d: %s = %q, want %q", status, ContractVersionHeader, got, ContractVersion)
		}
	}
}

// The header is only useful while it tells the truth. docs/CONTRACTS.md names
// the version it describes and every version a change was made in; the
// constant must equal both the declared version and the newest one named.
func TestContractVersionMatchesTheContractDocument(t *testing.T) {
	doc, err := os.ReadFile("../../docs/CONTRACTS.md")
	if err != nil {
		t.Fatalf("reading the contract document: %v", err)
	}
	declared := regexp.MustCompile(`(?m)^Contract version: \*\*(\d+\.\d+\.\d+)\*\*`).FindSubmatch(doc)
	if declared == nil {
		t.Fatal(`docs/CONTRACTS.md has no "Contract version: **x.y.z**" line`)
	}
	if got := string(declared[1]); got != ContractVersion {
		t.Errorf("docs/CONTRACTS.md declares contract %s, the server sends %s", got, ContractVersion)
	}
	newest := ContractVersion
	for _, match := range regexp.MustCompile(`(?i)contract (\d+\.\d+\.\d+)`).FindAllSubmatch(doc, -1) {
		if newerVersion(string(match[1]), newest) {
			newest = string(match[1])
		}
	}
	if newest != ContractVersion {
		t.Errorf("docs/CONTRACTS.md names contract %s, newer than the %s the server sends", newest, ContractVersion)
	}
}

// newerVersion reports whether a is a later x.y.z than b.
func newerVersion(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range as {
		x, _ := strconv.Atoi(as[i])
		y, _ := strconv.Atoi(bs[i])
		if x != y {
			return x > y
		}
	}
	return false
}
