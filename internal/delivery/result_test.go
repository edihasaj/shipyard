package delivery

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestWritesDurableEventAndAtomicResult(t *testing.T) {
	root := t.TempDir()
	paths := ResolveRunPaths(root, "attempt_1", "", "", "")
	provider := ProviderIdentity{
		ProviderID: "codex:headless:default",
		Harness:    "codex",
		Transport:  "headless",
		Backend:    "openai-subscription",
		Profile:    "default",
		Funding:    "subscription",
	}
	event := ExecutionEvent{
		SchemaVersion:  SchemaVersion,
		RecordType:     "execution_event",
		RecordID:       "shipyard:attempt_1:event:1",
		RecordedAt:     Timestamp(time.Unix(0, 0)),
		TraceID:        "trace_1",
		IdempotencyKey: "shipyard:attempt_1:event:1",
		TenantID:       "local",
		MissionID:      "mission_1",
		AttemptID:      "attempt_1",
		Repository:     RepositoryRef{Repository: "probeport"},
		Target:         Target{Kind: "cli", Name: "probeport", Environment: "shipyard"},
		Actor:          Actor{ActorID: "shipyard", Role: "system"},
		Provenance:     Provenance{Source: "shipyard", SourceRef: "attempt_1"},
		Policy:         PolicyDecision{Outcome: "not_applicable"},
		Sequence:       1,
		EventType:      "attempt.started",
		Provider:       provider,
		Payload:        map[string]any{"cwd": "/work"},
	}
	if err := AppendEvent(paths.EventsPath, event); err != nil {
		t.Fatal(err)
	}
	result := ExecutionResult{
		SchemaVersion:  SchemaVersion,
		RecordType:     "execution_result",
		TraceID:        "trace_1",
		IdempotencyKey: "shipyard:attempt_1",
		MissionID:      "mission_1",
		AttemptID:      "attempt_1",
		Provider:       provider,
		Repository:     RepositoryRef{Repository: "probeport"},
		Status:         "succeeded",
		ExitCode:       intPointer(0),
		StartedAt:      Timestamp(time.Unix(0, 0)),
		EndedAt:        Timestamp(time.Unix(1, 0)),
		EventsPath:     paths.EventsPath,
		GatesReported:  false,
		Gates:          []GateResult{},
		Artifacts:      []string{},
	}
	if err := WriteResult(paths.ResultPath, result); err != nil {
		t.Fatal(err)
	}

	var decoded ExecutionResult
	payload, err := os.ReadFile(paths.ResultPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Status != "succeeded" || decoded.GatesReported {
		t.Fatalf("unexpected result: %#v", decoded)
	}
	info, err := os.Stat(paths.ResultPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("result permissions = %v", info.Mode().Perm())
	}
}

func TestFailureClassificationDoesNotParseAgentProse(t *testing.T) {
	status, class, _, code := Failure(errors.New("quota exceeded maybe"))
	if status != "failed" || *class != "infrastructure" || code != nil {
		t.Fatalf("plain error classification = %s %v %v", status, class, code)
	}

	cmd := exec.Command("sh", "-c", "exit 17")
	err := cmd.Run()
	status, class, _, code = Failure(err)
	if status != "failed" || *class != "tool" || code == nil || *code != 17 {
		t.Fatalf("exit error classification = %s %v %v", status, class, code)
	}
}

func TestResolveRunPathsHonorsOverrides(t *testing.T) {
	root := t.TempDir()
	result := filepath.Join(root, "custom-result.json")
	events := filepath.Join(root, "custom-events.jsonl")
	evidence := filepath.Join(root, "custom-evidence.json")
	paths := ResolveRunPaths(root, "attempt_1", result, events, evidence)
	if paths.ResultPath != result || paths.EventsPath != events || paths.EvidencePath != evidence {
		t.Fatalf("paths = %#v", paths)
	}
}
