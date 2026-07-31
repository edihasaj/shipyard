package delivery

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const AgentEvidenceSchemaVersion = "shipyard.agent-evidence.v1"

type AgentEvidence struct {
	SchemaVersion string       `json:"schema_version"`
	Revision      string       `json:"revision"`
	Gates         []GateResult `json:"gates"`
	Artifacts     []string     `json:"artifacts"`
}

type EvidenceRequirements struct {
	Required        bool
	RequireEndToEnd bool
	RequireImage    bool
}

func LoadAgentEvidence(path string, revision *string, requirements EvidenceRequirements) (*AgentEvidence, error) {
	payload, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) && !requirements.Required {
			return nil, nil
		}
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("required agent evidence contract was not written: %s", path)
		}
		return nil, fmt.Errorf("read agent evidence contract: %w", err)
	}
	var evidence AgentEvidence
	if err := json.Unmarshal(payload, &evidence); err != nil {
		return nil, fmt.Errorf("parse agent evidence contract: %w", err)
	}
	if evidence.SchemaVersion != AgentEvidenceSchemaVersion {
		return nil, fmt.Errorf("agent evidence schema = %q, want %q", evidence.SchemaVersion, AgentEvidenceSchemaVersion)
	}
	if revision == nil || evidence.Revision != *revision {
		want := "unresolved"
		if revision != nil {
			want = *revision
		}
		return nil, fmt.Errorf("agent evidence revision = %q, candidate revision = %q", evidence.Revision, want)
	}
	if len(evidence.Gates) == 0 {
		return nil, fmt.Errorf("agent evidence reported no gates")
	}
	passed := 0
	endToEnd := 0
	for i, gate := range evidence.Gates {
		if strings.TrimSpace(gate.Name) == "" || strings.TrimSpace(gate.EvidenceID) == "" {
			return nil, fmt.Errorf("agent evidence gate %d needs name and evidence_id", i)
		}
		switch gate.Status {
		case "passed":
			passed++
			if gate.EndToEnd {
				endToEnd++
			}
		case "failed":
			return nil, fmt.Errorf("agent evidence gate %q failed", gate.Name)
		case "skipped":
		default:
			return nil, fmt.Errorf("agent evidence gate %q has invalid status %q", gate.Name, gate.Status)
		}
	}
	if passed == 0 {
		return nil, fmt.Errorf("agent evidence has no passing gate")
	}
	if requirements.RequireEndToEnd && endToEnd == 0 {
		return nil, fmt.Errorf("agent evidence has no passing end-to-end gate")
	}
	resolvedArtifacts := make([]string, 0, len(evidence.Artifacts))
	hasImage := false
	for _, artifact := range evidence.Artifacts {
		resolved := artifact
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(filepath.Dir(path), resolved)
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("agent evidence artifact is missing or not a file: %s", artifact)
		}
		resolved, err = filepath.Abs(resolved)
		if err != nil {
			return nil, fmt.Errorf("resolve agent evidence artifact %s: %w", artifact, err)
		}
		resolvedArtifacts = append(resolvedArtifacts, resolved)
		switch strings.ToLower(filepath.Ext(resolved)) {
		case ".png", ".jpg", ".jpeg", ".webp":
			hasImage = true
		}
	}
	if requirements.Required && len(resolvedArtifacts) == 0 {
		return nil, fmt.Errorf("agent evidence reported no artifacts")
	}
	if requirements.RequireImage && !hasImage {
		return nil, fmt.Errorf("agent evidence has no screenshot artifact")
	}
	evidence.Artifacts = resolvedArtifacts
	return &evidence, nil
}
