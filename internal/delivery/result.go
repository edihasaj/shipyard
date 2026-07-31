// Package delivery writes Shipyard's machine-readable execution boundary.
// The agent subprocess may change; these records remain stable adapter output
// for Oktapod to ingest.
package delivery

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const SchemaVersion = "delivery.v1"

type ProviderIdentity struct {
	ProviderID string `json:"provider_id"`
	Harness    string `json:"harness"`
	Transport  string `json:"transport"`
	Backend    string `json:"backend"`
	Profile    string `json:"profile"`
	Funding    string `json:"funding"`
}

type RepositoryRef struct {
	Repository string  `json:"repository"`
	RemoteURL  *string `json:"remote_url"`
	Worktree   *string `json:"worktree"`
	Revision   *string `json:"revision"`
}

type Target struct {
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Environment string `json:"environment"`
}

type Actor struct {
	ActorID string `json:"actor_id"`
	Role    string `json:"role"`
}

type Provenance struct {
	Source    string `json:"source"`
	SourceRef string `json:"source_ref"`
}

type PolicyDecision struct {
	DecisionID *string `json:"decision_id"`
	Outcome    string  `json:"outcome"`
}

type GateResult struct {
	Name       string   `json:"name"`
	Status     string   `json:"status"`
	EvidenceID string   `json:"evidence_id"`
	Kind       string   `json:"kind,omitempty"`
	EndToEnd   bool     `json:"end_to_end,omitempty"`
	Command    string   `json:"command,omitempty"`
	Assertions []string `json:"assertions,omitempty"`
}

type ExecutionResult struct {
	SchemaVersion   string           `json:"schema_version"`
	RecordType      string           `json:"record_type"`
	TraceID         string           `json:"trace_id"`
	IdempotencyKey  string           `json:"idempotency_key"`
	MissionID       string           `json:"mission_id"`
	WorkPackageID   *string          `json:"work_package_id"`
	AttemptID       string           `json:"attempt_id"`
	Provider        ProviderIdentity `json:"provider"`
	Repository      RepositoryRef    `json:"repository"`
	BaseRevision    *string          `json:"base_revision"`
	RepositoryDirty bool             `json:"repository_dirty"`
	Status          string           `json:"status"`
	FailureClass    *string          `json:"failure_class"`
	FailureDetail   *string          `json:"failure_detail"`
	ExitCode        *int             `json:"exit_code"`
	StartedAt       string           `json:"started_at"`
	EndedAt         string           `json:"ended_at"`
	EventsPath      string           `json:"events_path"`
	GatesReported   bool             `json:"gates_reported"`
	Gates           []GateResult     `json:"gates"`
	Artifacts       []string         `json:"artifacts"`
}

type ExecutionEvent struct {
	SchemaVersion   string           `json:"schema_version"`
	RecordType      string           `json:"record_type"`
	RecordID        string           `json:"record_id"`
	RecordedAt      string           `json:"recorded_at"`
	TraceID         string           `json:"trace_id"`
	IdempotencyKey  string           `json:"idempotency_key"`
	TenantID        string           `json:"tenant_id"`
	MissionID       string           `json:"mission_id"`
	WorkPackageID   *string          `json:"work_package_id"`
	AttemptID       string           `json:"attempt_id"`
	Repository      RepositoryRef    `json:"repository"`
	Target          Target           `json:"target"`
	Actor           Actor            `json:"actor"`
	Provenance      Provenance       `json:"provenance"`
	Policy          PolicyDecision   `json:"policy"`
	Sequence        int              `json:"sequence"`
	EventType       string           `json:"event_type"`
	Provider        ProviderIdentity `json:"provider"`
	ProviderEventID *string          `json:"provider_event_id"`
	Payload         map[string]any   `json:"payload"`
}

type RunPaths struct {
	Dir          string
	ResultPath   string
	EventsPath   string
	EvidencePath string
}

func NewID(prefix string) (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate %s id: %w", prefix, err)
	}
	return prefix + "_" + hex.EncodeToString(raw[:]), nil
}

func ResolveRunPaths(home, attemptID, resultOverride, eventsOverride, evidenceOverride string) RunPaths {
	dir := filepath.Join(home, "runs", attemptID)
	resultPath := resultOverride
	if resultPath == "" {
		resultPath = filepath.Join(dir, "result.json")
	}
	eventsPath := eventsOverride
	if eventsPath == "" {
		eventsPath = filepath.Join(dir, "events.jsonl")
	}
	evidencePath := evidenceOverride
	if evidencePath == "" {
		evidencePath = filepath.Join(dir, "agent-evidence.json")
	}
	return RunPaths{
		Dir:          dir,
		ResultPath:   resultPath,
		EventsPath:   eventsPath,
		EvidencePath: evidencePath,
	}
}

func AppendEvent(path string, event ExecutionEvent) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	line, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

func WriteResult(path string, result ExecutionResult) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".result-*.json")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(payload, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

func GitRevision(repoPath string) *string {
	cmd := exec.Command("git", "-C", repoPath, "rev-parse", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	revision := strings.TrimSpace(string(out))
	if len(revision) != 40 && len(revision) != 64 {
		return nil
	}
	return &revision
}

func GitRemoteURL(repoPath string) *string {
	cmd := exec.Command("git", "-C", repoPath, "remote", "get-url", "origin")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	value := strings.TrimSpace(string(out))
	if value == "" {
		return nil
	}
	return &value
}

func GitDirty(repoPath string) (bool, error) {
	cmd := exec.Command("git", "-C", repoPath, "status", "--porcelain")
	out, err := cmd.Output()
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(string(out)) != "", nil
}

func Failure(err error) (status string, class *string, detail *string, exitCode *int) {
	if err == nil {
		return "succeeded", nil, nil, intPointer(0)
	}
	message := err.Error()
	detail = &message
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code := exitErr.ExitCode()
		failureClass := "tool"
		return "failed", &failureClass, detail, &code
	}
	var execErr *exec.Error
	if errors.As(err, &execErr) {
		failureClass := "infrastructure"
		return "failed", &failureClass, detail, nil
	}
	failureClass := "infrastructure"
	return "failed", &failureClass, detail, nil
}

func Timestamp(now time.Time) string {
	return now.UTC().Format(time.RFC3339Nano)
}

func intPointer(value int) *int { return &value }
