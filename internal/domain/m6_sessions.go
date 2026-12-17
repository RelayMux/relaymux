package domain

import "time"

// SessionView is the owner-safe projection of an active cookie session.
// It intentionally omits token hashes and CSRF secrets.
type SessionView struct {
	ID        string    `json:"id"`
	IPAddr    string    `json:"ip_addr"`
	UserAgent string    `json:"user_agent"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	IsCurrent bool      `json:"is_current"`
}
