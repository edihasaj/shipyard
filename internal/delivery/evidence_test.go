package delivery

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeEvidenceFixture(t *testing.T, path, revision string, gates []GateResult, artifacts []string) {
	t.Helper()
	payload, err := json.Marshal(AgentEvidence{
		SchemaVersion: AgentEvidenceSchemaVersion,
		Revision:      revision,
		Gates:         gates,
		Artifacts:     artifacts,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAgentEvidenceRequiresExactRevisionE2EAndScreenshot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent-evidence.json")
	image := filepath.Join(dir, "teams.png")
	if err := os.WriteFile(image, []byte("proof"), 0o600); err != nil {
		t.Fatal(err)
	}
	revision := strings.Repeat("a", 40)
	writeEvidenceFixture(t, path, revision, []GateResult{{
		Name:       "teams-live",
		Status:     "passed",
		EvidenceID: "teams.png",
		Kind:       "teams",
		EndToEnd:   true,
		Command:    "vmlab gui win-prl",
		Assertions: []string{"reply visible"},
	}}, []string{"teams.png"})

	evidence, err := LoadAgentEvidence(path, &revision, EvidenceRequirements{Required: true, RequireEndToEnd: true, RequireImage: true})
	if err != nil {
		t.Fatal(err)
	}
	if !evidence.Gates[0].EndToEnd || evidence.Artifacts[0] != image {
		t.Fatalf("unexpected evidence: %#v", evidence)
	}
}

func TestLoadAgentEvidenceFailsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-evidence.json")
	revision := strings.Repeat("b", 40)
	if _, err := LoadAgentEvidence(path, &revision, EvidenceRequirements{Required: true}); err == nil || !strings.Contains(err.Error(), "was not written") {
		t.Fatalf("missing contract error = %v", err)
	}

	writeEvidenceFixture(t, path, strings.Repeat("c", 40), []GateResult{{Name: "unit", Status: "passed", EvidenceID: "unit.log"}}, nil)
	if _, err := LoadAgentEvidence(path, &revision, EvidenceRequirements{Required: true}); err == nil || !strings.Contains(err.Error(), "candidate revision") {
		t.Fatalf("revision error = %v", err)
	}
}

func TestLoadAgentEvidenceRejectsFailedOrNonE2EGates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent-evidence.json")
	revision := strings.Repeat("d", 40)
	log := filepath.Join(dir, "unit.log")
	if err := os.WriteFile(log, []byte("pass"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeEvidenceFixture(t, path, revision, []GateResult{{Name: "unit", Status: "passed", EvidenceID: "unit.log"}}, []string{log})
	if _, err := LoadAgentEvidence(path, &revision, EvidenceRequirements{Required: true, RequireEndToEnd: true}); err == nil || !strings.Contains(err.Error(), "end-to-end") {
		t.Fatalf("end-to-end error = %v", err)
	}

	writeEvidenceFixture(t, path, revision, []GateResult{{Name: "unit", Status: "failed", EvidenceID: "unit.log"}}, []string{log})
	if _, err := LoadAgentEvidence(path, &revision, EvidenceRequirements{Required: true}); err == nil || !strings.Contains(err.Error(), "failed") {
		t.Fatalf("failed gate error = %v", err)
	}
}
