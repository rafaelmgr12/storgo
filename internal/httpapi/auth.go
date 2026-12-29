package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/rafaelmgr12/storgo/internal/apitoken"
)

type anonymousKey struct{}

// anonymous reports whether RequireToken let r pass without a valid token.
func anonymous(r *http.Request) bool {
	return r.Context().Value(anonymousKey{}) != nil
}

// RequireToken returns middleware that answers 401 unless a request carries
// the token in the file at path. It reads the file each time, so a new token
// applies at once. /health and /ready stay open, but without private details.
func RequireToken(path string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			want, err := apitoken.Read(path)
			if err == nil && hasToken(r, want) {
				next.ServeHTTP(w, r)
				return
			}
			switch {
			case r.URL.Path == "/health" || r.URL.Path == "/ready":
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), anonymousKey{}, true)))
			case err != nil:
				failure(w, http.StatusServiceUnavailable, "API token unavailable")
			default:
				w.Header().Set("WWW-Authenticate", "Bearer")
				failure(w, http.StatusUnauthorized, "unauthorized")
			}
		})
	}
}

func hasToken(r *http.Request, want string) bool {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return false
	}
	scheme, got, _ := strings.Cut(values[0], " ")
	a, b := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
	return strings.EqualFold(scheme, "Bearer") && subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

// CheckLoopback returns an error unless only this computer can reach addr. Pass
// the address of an open listener, because a name can resolve to any address.
func CheckLoopback(addr net.Addr) error {
	if tcp, ok := addr.(*net.TCPAddr); ok && tcp.IP.IsLoopback() {
		return nil
	}
	return errors.New("HTTP address is not loopback")
}
