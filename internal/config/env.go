// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// envReader reads settings from environment variables. It records the ones it
// applied and describes the invalid ones, without repeating their values: a
// login pasted into the wrong variable must not reach the log or the agent.
type envReader struct {
	applied []string
	invalid []string
}

// text returns the value of name. A blank value counts as not set.
func (e *envReader) text(target *string, name string) bool {
	value := os.Getenv(name)
	if strings.TrimSpace(value) == "" {
		return false
	}
	*target = value
	e.applied = append(e.applied, name)
	return true
}

func (e *envReader) boolean(target *bool, name string) bool {
	return parseEnv(e, target, name, "true or false", strconv.ParseBool)
}

func (e *envReader) number(target *int, name string, minimum int) {
	parseEnv(e, target, name, fmt.Sprintf("a whole number, %d or more", minimum), func(value string) (int, error) {
		parsed, err := strconv.Atoi(value)
		if err == nil && parsed < minimum {
			err = errors.New("too small")
		}
		return parsed, err
	})
}

func (e *envReader) duration(target *time.Duration, name string) {
	parseEnv(e, target, name, "a time above zero with a unit, such as 200ms or 5m", func(value string) (time.Duration, error) {
		parsed, err := time.ParseDuration(value)
		if err == nil && parsed <= 0 {
			err = errors.New("too small")
		}
		return parsed, err
	})
}

// parseEnv reports whether name is set, even if its value is invalid.
func parseEnv[T any](e *envReader, target *T, name, form string, parse func(string) (T, error)) bool {
	var value string
	if !e.text(&value, name) {
		return false
	}
	parsed, err := parse(strings.TrimSpace(value))
	if err != nil {
		e.applied = e.applied[:len(e.applied)-1]
		e.invalid = append(e.invalid, name+" must be "+form)
		return true
	}
	*target = parsed
	return true
}
