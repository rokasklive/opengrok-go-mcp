// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

const (
	indexTimeTTL     = time.Minute
	indexTimeTimeout = 2 * time.Second
)

// indexTime returns when OpenGrok last updated its index, or "" if it does not
// say. The answer is kept for a minute, a failure too.
func (s *Service) indexTime(ctx context.Context) string {
	s.indexTimeMu.Lock()
	defer s.indexTimeMu.Unlock()
	if !s.indexTimeChecked.IsZero() && time.Since(s.indexTimeChecked) < indexTimeTTL {
		return s.indexTimeValue
	}

	request, cancel := context.WithTimeout(opengrok.BackgroundRead(ctx), indexTimeTimeout)
	defer cancel()
	indexed, err := s.backend.IndexTime(request)
	if ctx.Err() != nil {
		return "" // the caller gave up, which says nothing about OpenGrok
	}
	s.indexTimeValue = ""
	if err == nil && indexed.Unix() > 0 { // 1970 means never
		s.indexTimeValue = indexed.UTC().Format(time.RFC3339)
	}
	s.indexTimeChecked = time.Now()
	return s.indexTimeValue
}
