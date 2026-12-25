// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

func TestStartupGateDoesNotHoldACallTooLong(t *testing.T) {
	release := make(chan struct{})
	gate := &startupGate{
		connect: func() (config.Config, error) { <-release; return config.Config{}, nil },
		apply:   func(config.Config) {},
		maxWait: 10 * time.Millisecond,
	}
	if err := gate.wait(context.Background()); !IsCode(err, CodeUnreachable) {
		t.Fatalf("wait() = %v, want %s while OpenGrok hangs", err, CodeUnreachable)
	}
	close(release)
	gate.maxWait = time.Minute
	if err := gate.wait(context.Background()); err != nil {
		t.Fatalf("wait() = %v, want nil once connected", err)
	}
}
