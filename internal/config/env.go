// Package config loads required runtime settings from environment variables.
// Secrets are never hardcoded: every service fails fast at startup if a
// required variable is missing.
package config

import (
	"log"
	"os"
)

// Required returns the value of the environment variable key, or exits the
// process with a clear message if it is unset or empty.
func Required(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("required environment variable %s is not set", key)
	}
	return v
}
