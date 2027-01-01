package middleware

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
)

// AccountActiveFunc reports whether an account may still use the API.
// A missing account is reported as inactive, not as an error.
type AccountActiveFunc func(ctx context.Context, userID string) (bool, error)

// AccountActiveFromDB looks the account up in the users table.
func AccountActiveFromDB(db *sql.DB) AccountActiveFunc {
	return func(ctx context.Context, userID string) (bool, error) {
		var active bool
		err := db.QueryRowContext(ctx, `SELECT is_active FROM users WHERE id = $1`, userID).Scan(&active)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return active, err
	}
}

// ClientDisconnected records a client-closed request for the access log.
// Only the request context can establish cancellation; a database error alone cannot.
func ClientDisconnected(w http.ResponseWriter, r *http.Request) bool {
	if r.Context().Err() != context.Canceled {
		return false
	}
	w.WriteHeader(499)
	return true
}

// RequireActiveAccount must run after Authenticate. Tokens stay valid until
// they expire, so without this check an account an administrator deactivates
// kept working for up to a day.
func RequireActiveAccount(isActive AccountActiveFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			active, err := isActive(r.Context(), GetUserID(r))
			if err != nil {
				if ClientDisconnected(w, r) {
					return
				}
				respondErr(w, http.StatusInternalServerError, "unable to verify account status")
				return
			}
			if !active {
				// The apps sign out on "invalid or expired token".
				respondErr(w, http.StatusUnauthorized, "invalid or expired token: this account is deactivated")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
