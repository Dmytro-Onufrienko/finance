// Package auth implements password hashing, server-side sessions,
// login rate limiting and the RequireAuth middleware.
package security

import (
	"net"
	"net/http"
)

// ClientIP returns the host part of r.RemoteAddr. Behind a trusted proxy the
// server's realIP middleware has already replaced RemoteAddr with the client IP.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
