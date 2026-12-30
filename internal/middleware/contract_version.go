package middleware

import "net/http"

const (
	// ContractVersion is the version of docs/CONTRACTS.md this server
	// implements. Raise it in the change that raises the contract.
	ContractVersion = "1.30.0"

	// ContractVersionHeader carries ContractVersion on every response.
	ContractVersionHeader = "X-GymPulse-Contract"
)

// ContractVersionMiddleware tells the client which contract this server
// implements. A client uses it to decide whether a request shape the server
// would otherwise refuse is safe to send; a response without the header
// comes from a server older than contract 1.30.0.
func ContractVersionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(ContractVersionHeader, ContractVersion)
		next.ServeHTTP(w, r)
	})
}
