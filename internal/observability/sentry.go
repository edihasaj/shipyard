// Package observability wires optional error/crash reporting into shipyard.
//
// It is errors-only: no tracing, no profiling, no PII. Reporting is a strict
// opt-in — with SENTRY_DSN unset every entry point is a no-op, so the default
// build sends nothing. The DSN is a backend secret and is never hardcoded.
package observability

import (
	"os"
	"time"

	"github.com/getsentry/sentry-go"
)

// flushTimeout bounds how long a shutdown/error flush blocks before giving up.
const flushTimeout = 2 * time.Second

// Init configures Sentry from the environment and returns a flush func to defer
// in main. When SENTRY_DSN is unset it configures nothing and returns a no-op,
// so shipyard reports errors only when explicitly opted in.
//
//	SENTRY_DSN   enables reporting (backend secret; unset = disabled).
//	ENVIRONMENT  tags events (e.g. production/staging); optional.
func Init(release string) func() {
	dsn := os.Getenv("SENTRY_DSN")
	if dsn == "" {
		return func() {}
	}

	err := sentry.Init(sentry.ClientOptions{
		Dsn: dsn,
		// Errors-only: no performance tracing, no profiling.
		TracesSampleRate: 0.0,
		// Never attach request/user PII.
		SendDefaultPII: false,
		Environment:    os.Getenv("ENVIRONMENT"),
		Release:        release,
	})
	if err != nil {
		// A misconfigured DSN must never break the CLI; degrade to no-op.
		return func() {}
	}
	return func() { sentry.Flush(flushTimeout) }
}

// CaptureError reports a non-fatal error (e.g. a command that returned an error
// before exit). No-op when Sentry was not initialized.
func CaptureError(err error) {
	if err == nil {
		return
	}
	sentry.CaptureException(err)
}

// Recover reports an in-flight panic to Sentry and then re-panics so the CLI
// still crashes as it normally would. Defer it in main:
//
//	defer observability.Recover()
//
// No-op (aside from the re-panic) when Sentry was not initialized.
func Recover() {
	if r := recover(); r != nil {
		sentry.CurrentHub().Recover(r)
		sentry.Flush(flushTimeout)
		panic(r)
	}
}
