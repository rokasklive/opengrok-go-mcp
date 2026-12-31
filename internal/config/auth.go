// SPDX-License-Identifier: Apache-2.0

package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
)

var (
	errAuthTokenEmpty        = errors.New(`OPENGROK_MCP_API_TOKEN is empty after trimming whitespace`)
	errAuthTokenScheme       = errors.New(`OPENGROK_MCP_API_TOKEN must be "Bearer <token>" or "Basic <user>:<password>"`)
	errAuthTokenMissingValue = errors.New(`OPENGROK_MCP_API_TOKEN must include credentials after the scheme`)
	errLegacyBasicAuthEnv    = errors.New(`OPENGROK_MCP_BASIC_AUTH_TOKEN is no longer supported; set OPENGROK_MCP_API_TOKEN to "Basic <user>:<password>" instead`)
)

// ParseAuthToken normalizes OPENGROK_MCP_API_TOKEN into a full Authorization header value.
// The input must be "Bearer <token>", "Basic <user>:<password>" or "Basic <base64 of that>".
// Errors never include token text.
func ParseAuthToken(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errAuthTokenEmpty
	}

	idx := strings.IndexByte(raw, ' ')
	if idx < 0 {
		switch strings.ToLower(raw) {
		case "bearer", "basic":
			return "", errAuthTokenMissingValue
		default:
			return "", errAuthTokenScheme
		}
	}

	scheme := strings.TrimSpace(raw[:idx])
	credential := strings.TrimSpace(raw[idx+1:])
	if credential == "" {
		return "", errAuthTokenMissingValue
	}

	switch strings.ToLower(scheme) {
	case "bearer":
		return "Bearer " + credential, nil
	case "basic":
		// Base64 never contains a colon, so this is a login that still has to be encoded.
		if strings.Contains(credential, ":") {
			credential = base64.StdEncoding.EncodeToString([]byte(credential))
		}
		return "Basic " + credential, nil
	default:
		return "", errAuthTokenScheme
	}
}

// rejectURLLogin refuses a login in either OpenGrok URL. Those URLs are copied
// into citations and logs, so a password there reaches the agent.
// It looks for "@" instead of parsed user info because a password with a
// reserved character makes url.Parse fail or read the login as a path.
func rejectURLLogin(c *Config) error {
	if err := rejectLogin("OPENGROK_MCP_BASE_URL (--base-url)", c.OpenGrokAPIBaseURL); err != nil {
		return err
	}
	return rejectLogin("OPENGROK_MCP_WEB_BASE_URL (--web-base-url)", c.OpenGrokWebBaseURL)
}

func rejectLogin(name, address string) error {
	if !strings.Contains(address, "@") {
		return nil
	}
	return fmt.Errorf(
		`%s must not contain "@". Move a login to the variable OPENGROK_MCP_API_TOKEN, as "Basic <user>:<password>" and without percent-encoding; `+
			`it is sent to both the API and the web address. Write an "@" in a path as %%40`,
		name,
	)
}

func applyAuthFromEnv(cfg *Config) error {
	if _, ok := osLookupNonEmpty("OPENGROK_MCP_BASIC_AUTH_TOKEN"); ok {
		return errLegacyBasicAuthEnv
	}
	if value, ok := osLookupNonEmpty("OPENGROK_MCP_API_TOKEN"); ok {
		header, err := ParseAuthToken(value)
		if err != nil {
			return err
		}
		cfg.OpenGrokAuthHeader = header
		cfg.AppliedEnv = append(cfg.AppliedEnv, "OPENGROK_MCP_API_TOKEN")
	}
	return nil
}

func osLookupNonEmpty(key string) (string, bool) {
	value, ok := os.LookupEnv(key)
	if !ok {
		return "", false
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false
	}
	return value, true
}
