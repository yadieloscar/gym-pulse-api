// Package middleware provides HTTP middleware for the gym-pulse API.
package middleware

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type contextKey string

// UserIDKey is the context key for the authenticated user's ID.
const UserIDKey contextKey = "user_id"

var (
	errUnexpectedSignMethod = errors.New("unexpected signing method")
	errJWKSStatus           = errors.New("unexpected JWKS status code")
	errJWKSKeyNotFound      = errors.New("key not found in JWKS")
	errJWKSUnavailable      = errors.New("JWKS unavailable")
	errMissingKidHeader     = errors.New("missing kid header in token")
	errUnexpectedSigningAlg = errors.New("unexpected signing method alg")
)

type JWKSKey struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
	N   string `json:"n"`
	E   string `json:"e"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
}

type JWKS struct {
	Keys []JWKSKey `json:"keys"`
}

type cachedKey struct {
	key any
	alg string
}

type AuthConfig struct {
	JWTSecret  string
	JWKSURL    string
	Issuer     string
	Audience   string
	HTTPClient *http.Client
}

type keyCache struct {
	keys        map[string]cachedKey
	missing     map[string]time.Time
	lastFetch   time.Time
	lastAttempt time.Time
	// refreshErr is the outcome of the latest refresh attempt; nil after a
	// successful one.
	refreshErr error
	client     *http.Client
	now        func() time.Time
	mutex      sync.RWMutex
}

const (
	// Clock skew tolerated between the token issuer and this server when
	// checking exp, nbf, and iat. A phone or host a few seconds off must not
	// get a 401 and a forced sign-out.
	jwtClockSkewLeeway = 30 * time.Second
	// Supabase's JWKS edge cache is ten minutes. Do not retain keys longer
	// locally or a revoked signing key can remain trusted after Supabase has
	// stopped advertising it.
	jwksCacheTTL = 10 * time.Minute
	// How long a key already held stays trusted while the issuer's key set
	// cannot be read. An issuer outage must not sign every athlete out, but a
	// key the issuer has withdrawn must not stay trusted for long either; one
	// hour is the default lifetime of a Supabase access token.
	jwksStaleGrace      = time.Hour
	jwksRefreshCooldown = time.Minute
	jwksHTTPTimeout     = 5 * time.Second
	jwksMaxBodyBytes    = 1 << 20
)

func (c *keyCache) getPublicKey(ctx context.Context, jwksURL string, kid string) (cachedKey, error) {
	// Try read lock first
	c.mutex.RLock()
	key, ok := c.keys[kid]
	now := c.now()
	isFresh := now.Sub(c.lastFetch) < jwksCacheTTL
	missingUntil := c.missing[kid]
	c.mutex.RUnlock()

	if ok && isFresh {
		return validateCachedAlgorithm(key, kid)
	}
	if !missingUntil.IsZero() && now.Before(missingUntil) {
		return cachedKey{}, fmt.Errorf("%w: %s", errJWKSKeyNotFound, kid)
	}

	// Write lock for fetch
	c.mutex.Lock()
	defer c.mutex.Unlock()

	// Double check cache
	now = c.now()
	if key, ok = c.keys[kid]; ok && now.Sub(c.lastFetch) < jwksCacheTTL {
		return validateCachedAlgorithm(key, kid)
	}
	if until := c.missing[kid]; !until.IsZero() && now.Before(until) {
		return cachedKey{}, fmt.Errorf("%w: %s", errJWKSKeyNotFound, kid)
	}
	inCooldown := !c.lastAttempt.IsZero() && now.Sub(c.lastAttempt) < jwksRefreshCooldown
	if !inCooldown {
		c.lastAttempt = now
		c.refreshErr = c.refresh(ctx, jwksURL, now)
	}

	if c.refreshErr != nil {
		// The key set could not be read, so nothing is known about this kid.
		// Answering "key not found" would be a 401, and the app signs the
		// athlete out on a 401. Keep trusting a key we already hold for a
		// bounded time, and otherwise report the outage as an outage.
		if key, ok = c.keys[kid]; ok && now.Sub(c.lastFetch) < jwksStaleGrace {
			return validateCachedAlgorithm(key, kid)
		}
		return cachedKey{}, fmt.Errorf("%w: %w", errJWKSUnavailable, c.refreshErr)
	}

	key, ok = c.keys[kid]
	if !ok {
		c.missing[kid] = c.lastAttempt.Add(jwksRefreshCooldown)
		return cachedKey{}, fmt.Errorf("%w: %s", errJWKSKeyNotFound, kid)
	}
	return validateCachedAlgorithm(key, kid)
}

// refresh replaces the cached key set with the one the issuer serves now. The
// caller holds the write lock. On any failure the cache is left as it was.
func (c *keyCache) refresh(ctx context.Context, jwksURL string, now time.Time) error {
	// The refresh serves every request, not just this caller's: a client that
	// disconnects must not fail it and start the cooldown for everyone else.
	// Keep the caller's values, drop its cancellation, and bound the fetch.
	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jwksHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return fmt.Errorf("building JWKS request: %w", err)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("fetching JWKS: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: %d", errJWKSStatus, resp.StatusCode)
	}

	var jwks JWKS
	if err := json.NewDecoder(io.LimitReader(resp.Body, jwksMaxBodyBytes)).Decode(&jwks); err != nil {
		return fmt.Errorf("decoding JWKS: %w", err)
	}

	newKeys := make(map[string]cachedKey)
	for _, k := range jwks.Keys {
		var pubKey any
		switch k.Kty {
		case "EC":
			if k.Alg != "ES256" || k.Crv != "P-256" {
				continue
			}
			xVal, err := decodeCoordinate(k.X)
			if err != nil {
				continue
			}
			yVal, err := decodeCoordinate(k.Y)
			if err != nil {
				continue
			}
			encoded := make([]byte, 65)
			encoded[0] = 4
			xVal.FillBytes(encoded[1:33])
			yVal.FillBytes(encoded[33:])
			parsed, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), encoded)
			if err != nil {
				continue
			}
			pubKey = parsed
		case "RSA":
			if k.Alg != "RS256" {
				continue
			}
			nBytes, err := decodeCoordinateBytes(k.N)
			if err != nil {
				continue
			}
			eBytes, err := decodeCoordinateBytes(k.E)
			if err != nil {
				continue
			}
			var eVal int
			if len(eBytes) < 4 {
				padded := make([]byte, 4)
				copy(padded[4-len(eBytes):], eBytes)
				eVal = int(binary.BigEndian.Uint32(padded))
			} else {
				eVal = int(binary.BigEndian.Uint32(eBytes))
			}
			if eVal < 3 || len(nBytes) == 0 {
				continue
			}
			pubKey = &rsa.PublicKey{
				N: new(big.Int).SetBytes(nBytes),
				E: eVal,
			}
		default:
			continue
		}
		if k.Kid == "" {
			continue
		}
		newKeys[k.Kid] = cachedKey{key: pubKey, alg: k.Alg}
	}

	c.keys = newKeys
	c.lastFetch = now
	c.missing = make(map[string]time.Time)
	return nil
}

func validateCachedAlgorithm(key cachedKey, kid string) (cachedKey, error) {
	if key.key == nil || key.alg == "" {
		return cachedKey{}, fmt.Errorf("%w: %s", errJWKSKeyNotFound, kid)
	}
	return key, nil
}

func decodeCoordinate(s string) (*big.Int, error) {
	data, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	return new(big.Int).SetBytes(data), nil
}

func decodeCoordinateBytes(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}

// AuthMiddleware validates the Bearer JWT and injects the user ID into the request context.
func AuthMiddleware(jwtSecret string, jwksURL string) func(http.Handler) http.Handler {
	return AuthMiddlewareWithConfig(AuthConfig{JWTSecret: jwtSecret, JWKSURL: jwksURL})
}

func AuthMiddlewareWithConfig(cfg AuthConfig) func(http.Handler) http.Handler {
	baseClient := cfg.HTTPClient
	if baseClient == nil {
		baseClient = http.DefaultClient
	}
	clone := *baseClient
	client := &clone
	if client.Timeout == 0 {
		client.Timeout = jwksHTTPTimeout
	}
	jwksCache := &keyCache{keys: make(map[string]cachedKey), missing: make(map[string]time.Time), client: client, now: time.Now}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				writeAuthError(w, "missing authorization header", false)
				return
			}

			tokenStr := strings.TrimPrefix(authHeader, "Bearer ")
			if tokenStr == authHeader {
				writeAuthError(w, "invalid authorization format", false)
				return
			}

			// jwt.Parse's keyFunc signature doesn't accept context, so we
			// rely on the captured r.Context() below. contextcheck can't
			// see through the closure — silence the false positive.
			options := []jwt.ParserOption{jwt.WithExpirationRequired(), jwt.WithLeeway(jwtClockSkewLeeway)}
			if cfg.Issuer != "" {
				options = append(options, jwt.WithIssuer(cfg.Issuer))
			}
			if cfg.Audience != "" {
				options = append(options, jwt.WithAudience(cfg.Audience))
			}
			token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (any, error) { //nolint:contextcheck
				// 1. Asymmetric JWKS validation if configured
				if cfg.JWKSURL != "" {
					kid, ok := t.Header["kid"].(string)
					if !ok || kid == "" {
						return nil, errMissingKidHeader
					}

					alg, _ := t.Header["alg"].(string)
					if alg != "RS256" && alg != "ES256" {
						return nil, fmt.Errorf("%w: %v", errUnexpectedSigningAlg, t.Header["alg"])
					}
					cached, err := jwksCache.getPublicKey(r.Context(), cfg.JWKSURL, kid)
					if err != nil {
						return nil, err
					}
					key := cached
					if key.alg != alg {
						return nil, fmt.Errorf("%w: token %s, key %s", errUnexpectedSigningAlg, alg, key.alg)
					}
					if (alg == "RS256" && t.Method != jwt.SigningMethodRS256) || (alg == "ES256" && t.Method != jwt.SigningMethodES256) {
						return nil, fmt.Errorf("%w: %s", errUnexpectedSigningAlg, alg)
					}
					return key.key, nil
				}

				// 2. Symmetric HMAC validation fallback
				if t.Method != jwt.SigningMethodHS256 {
					return nil, fmt.Errorf("%w: %v", errUnexpectedSignMethod, t.Header["alg"])
				}
				return []byte(cfg.JWTSecret), nil
			}, options...)
			if errors.Is(err, errJWKSUnavailable) {
				// The token was not judged: the issuer's keys could not be
				// read. A 401 here would make the app sign the athlete out.
				slog.WarnContext(r.Context(), "signing keys unavailable; request not authenticated", "error", err)
				writeActiveUserError(w, http.StatusServiceUnavailable, "authentication service temporarily unavailable", "AUTHENTICATION_UNAVAILABLE")
				return
			}
			if err != nil || !token.Valid {
				writeAuthError(w, "invalid or expired token", true)
				return
			}

			claims, ok := token.Claims.(jwt.MapClaims)
			if !ok {
				writeAuthError(w, "invalid token claims", true)
				return
			}

			userID, ok := claims["sub"].(string)
			if !ok || userID == "" {
				writeAuthError(w, "missing user id in token", true)
				return
			}
			if _, err := uuid.Parse(userID); err != nil {
				writeAuthError(w, "invalid user id in token", true)
				return
			}

			ctx := context.WithValue(r.Context(), UserIDKey, userID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// MustGetUserID extracts the authenticated user's UUID from the context.
// Panics if the value is absent — only call from handlers inside the AuthMiddleware group.
func MustGetUserID(ctx context.Context) uuid.UUID {
	userIDStr, _ := ctx.Value(UserIDKey).(string)
	id, err := uuid.Parse(userIDStr)
	if err != nil {
		panic("MustGetUserID called outside authenticated route: " + err.Error())
	}
	return id
}

// authErrorCode is the stable 401 code for every authentication failure, as
// documented in docs/CONTRACTS.md. Clients branch on it, never on the message.
const authErrorCode = "AUTHENTICATION_REQUIRED"

// writeAuthError answers a failed bearer check per RFC 6750. A request that
// carried no usable credentials gets a bare challenge; one that presented a
// token that failed validation gets error="invalid_token" so clients can tell
// "sign in" apart from "refresh or re-authenticate".
func writeAuthError(w http.ResponseWriter, message string, tokenPresented bool) {
	challenge := `Bearer realm="gym-pulse"`
	if tokenPresented {
		challenge += `, error="invalid_token"`
	}
	w.Header().Set("WWW-Authenticate", challenge)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	if err := json.NewEncoder(w).Encode(map[string]string{"error": message, "code": authErrorCode}); err != nil {
		http.Error(w, message, http.StatusUnauthorized)
	}
}
