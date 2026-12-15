package cmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

var errComposeProbeTimeout = errors.New("Compose version discovery timed out")

// A cold container CLI/plugin can exceed three seconds on a busy desktop/WSL
// host. Keep discovery bounded separately from the longer service-readiness
// deadline.
func checkComposeVersion(ctx context.Context, probe func(context.Context) ([]byte, error)) error {
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := probe(probeCtx)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return fmt.Errorf("Compose version check cancelled: %w", ctx.Err())
	}
	if errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%w; run the detected compose provider version command to diagnose the CLI/plugin: %w", errComposeProbeTimeout, probeCtx.Err())
	}
	if errors.Is(probeCtx.Err(), context.Canceled) {
		return fmt.Errorf("Compose version check cancelled: %w", probeCtx.Err())
	}
	details := strings.TrimSpace(string(out))
	if details == "" {
		details = err.Error()
	}
	return fmt.Errorf("a Compose v2-compatible provider is required. Got: %s. Install Docker Compose v2, podman-compose (Podman), or the nerdctl compose plugin.", details)
}
