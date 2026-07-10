// Command shipyard points an agent at a repo + task and runs an end-to-end
// task pipeline: resolve task -> branch -> implement -> gate -> review ->
// PR-ready. The pipeline logic lives in an installable skill (SKILL.md); this
// binary is the launcher + config layer around it.
package main

import (
	"fmt"
	"os"

	"github.com/edihasaj/shipyard/internal/cli"
	"github.com/edihasaj/shipyard/internal/observability"
)

// version is overridden at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	// Optional, errors-only crash reporting. No-op unless SENTRY_DSN is set.
	flush := observability.Init(version)
	defer flush()
	defer observability.Recover() // report a panic, then re-panic to crash.

	if err := cli.Execute(version); err != nil {
		observability.CaptureError(err)
		flush() // os.Exit skips deferred flush; drain the queue first.
		fmt.Fprintln(os.Stderr, "shipyard:", err)
		os.Exit(1)
	}
}
