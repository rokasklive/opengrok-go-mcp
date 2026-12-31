// SPDX-License-Identifier: Apache-2.0

// Package login has the web page where the user enters the login for OpenGrok,
// and the storage for logins that the user wants to keep.
package login

import (
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/zalando/go-keyring"
)

const (
	personalService = "opengrok-go-mcp"
	// Logins for HTTP mode are apart, because everyone who can reach that
	// server uses them. A personal login must not end up there unnoticed.
	sharedService = "opengrok-go-mcp HTTP mode"

	storeTimeout = 3 * time.Second
)

var errStoreSlow = errors.New("the credential store of this computer did not answer; it may be waiting for its own password")

// Store keeps the login for one OpenGrok in the credential store of the system:
// Keychain, Windows Credential Manager or Secret Service. There is no fallback
// to a file.
type Store struct {
	service, account string

	mu      sync.Mutex
	pending chan loaded // a Load that has not been answered yet
	failed  error       // why the store cannot be used
}

type loaded struct {
	header string
	err    error
}

// NewStore returns the store for the login of an OpenGrok with these addresses.
// The login is sent to both, so it belongs to the pair.
func NewStore(apiAddress, webAddress string, shared bool) *Store {
	store := &Store{service: personalService, account: normalize(webAddress)}
	if shared {
		store.service = sharedService
	}
	if api := normalize(apiAddress); api != store.account+"/api/v1" {
		store.account = api + " " + store.account
	}
	return store
}

func normalize(address string) string {
	parsed, err := url.Parse(strings.TrimRight(address, "/"))
	if err != nil {
		return address
	}
	parsed.Scheme, parsed.Host = strings.ToLower(parsed.Scheme), strings.ToLower(parsed.Host)
	if port := map[string]string{"http": ":80", "https": ":443"}[parsed.Scheme]; port != "" {
		parsed.Host = strings.TrimSuffix(parsed.Host, port)
	}
	return parsed.String()
}

// Load returns the saved Authorization header, or "" if there is none. After an
// error other than a slow answer it does not ask the store again, because each
// attempt can open a password window.
func (s *Store) Load() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed != nil {
		return "", s.failed
	}
	if s.pending == nil {
		pending := make(chan loaded, 1)
		s.pending = pending
		go func() {
			header, err := keyring.Get(s.service, s.account)
			pending <- loaded{header, err}
		}()
	}
	select {
	case result := <-s.pending:
		s.pending = nil
		if errors.Is(result.err, keyring.ErrNotFound) {
			return "", nil
		}
		s.failed = result.err
		return result.header, result.err
	case <-time.After(storeTimeout):
		return "", errStoreSlow
	}
}

// Save replaces the saved login.
func (s *Store) Save(header string) error {
	return keyring.Set(s.service, s.account, header)
}

// Delete removes the saved login and reports whether there was one.
func (s *Store) Delete() (bool, error) {
	err := keyring.Delete(s.service, s.account)
	if errors.Is(err, keyring.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}
