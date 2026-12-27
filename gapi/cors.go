package gapi

import (
	"net/http"
	"strings"

	"github.com/rs/cors"
)

// ParseAllowedOrigins splits a comma-separated list such as
// "http://localhost:3000, https://app.example.com" into clean origins.
func ParseAllowedOrigins(value string) []string {
	var origins []string
	for _, origin := range strings.Split(value, ",") {
		if origin = strings.TrimSpace(origin); origin != "" {
			origins = append(origins, origin)
		}
	}
	return origins
}

// CORS lets browsers on the given origins call the HTTP gateway.
// With no origins it returns the handler untouched: browsers then only allow
// same-origin calls, which is the safe default. Requests that are not from a
// browser (curl, mobile apps, gRPC) are never affected by CORS.
func CORS(allowedOrigins []string, next http.Handler) http.Handler {
	if len(allowedOrigins) == 0 {
		return next
	}
	return cors.New(cors.Options{
		AllowedOrigins: allowedOrigins,
		AllowedMethods: []string{
			http.MethodGet, http.MethodPost, http.MethodPut,
			http.MethodPatch, http.MethodDelete, http.MethodOptions,
		},
		AllowedHeaders: []string{"Authorization", "Content-Type", "Accept"},
		// Tokens travel in the Authorization header, not cookies, so credentials stay off.
		AllowCredentials: false,
		MaxAge:           600, // browsers may cache the preflight answer for 10 minutes
	}).Handler(next)
}
