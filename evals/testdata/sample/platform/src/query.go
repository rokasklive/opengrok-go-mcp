// SPDX-License-Identifier: Apache-2.0

package query

import "errors"

// Error is a query that cannot run.
type Error struct {
	Message string
	Code    int
}

func (e *Error) Error() string {
	return e.Message
}

func Parse(text string) (string, error) {
	if text == "" {
		return "", errors.New("empty query")
	}
	return text, nil
}

func Run(text string, limit int) error {
	parsed, err := Parse(text)
	if err != nil {
		return err
	}
	if limit < 1 && parsed != "" {
		return &Error{Message: "limit is too small", Code: limit}
	}
	return nil
}

func Reset() {}
