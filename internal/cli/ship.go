package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/edihasaj/shipyard/internal/agent"
	"github.com/edihasaj/shipyard/internal/config"
	"github.com/edihasaj/shipyard/internal/delivery"
	"github.com/spf13/cobra"
)

var (
	flagHeadless     bool
	flagPrint        bool
	flagAgent        string
	flagAgentProfile string
	flagTraceID      string
	flagMissionID    string
	flagWorkPackage  string
	flagAttemptID    string
	flagResultJSON   string
	flagEventsJSONL  string
	flagEvidenceJSON string
	flagBackend      string
	flagModelProfile string
	flagFunding      string
	flagRequireGates bool
	flagRequireE2E   bool
)

func runShip(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return cmd.Help()
	}

	all, err := config.LoadAll()
	if err != nil {
		return err
	}

	// A pasted URL as the first token may resolve the repo by itself.
	var repoKey, task string
	first := args[0]
	if config.IsURL(first) {
		if key, ok := config.InferFromURL(first, all); ok {
			repoKey = key
			task = first
			args = args[1:]
		} else {
			return fmt.Errorf("could not infer a configured repo from URL: %s\nuse: shipyard <repo> %s", first, first)
		}
	} else {
		repoKey = first
		args = args[1:]
		if len(args) > 0 {
			task = args[0]
			args = args[1:]
		}
	}
	notes := strings.Join(args, " ")

	cfg, err := config.Load(repoKey)
	if err != nil {
		keys, _ := config.List()
		return fmt.Errorf("%w\nconfigured repos: %s", err, strings.Join(keys, ", "))
	}

	repoPath := cfg.ResolvedPath()
	if st, err := os.Stat(repoPath); err != nil || !st.IsDir() {
		return fmt.Errorf("repo path missing or not a dir: %s", repoPath)
	}
	worktreePath := ""
	runPath := repoPath
	if cfg.Worktree.Enabled {
		p, err := createWorktree(cfg, repoKey, task)
		if err != nil {
			return err
		}
		worktreePath = p
		runPath = p
	}

	agentBin := flagAgent
	if agentBin == "" {
		agentBin = envOr("SHIPYARD_AGENT", "claude")
	}

	// Pick the invocation profile: explicit flag/env wins, else infer from the
	// agent binary name (falling back to a generic positional-prompt profile).
	prof := agent.ProfileFor(agentBin)
	if name := flagAgentProfile; name == "" {
		name = os.Getenv("SHIPYARD_AGENT_PROFILE")
		if name != "" {
			flagAgentProfile = name
		}
	}
	if flagAgentProfile != "" {
		p, ok := agent.ProfileByName(flagAgentProfile)
		if !ok {
			fmt.Fprintf(os.Stderr, "shipyard: unknown agent profile %q; using %q (known: %s)\n",
				flagAgentProfile, p.Name, strings.Join(agent.Names(), ", "))
		}
		prof = p
	}

	traceID, err := resolveDeliveryID(flagTraceID, "trace")
	if err != nil {
		return err
	}
	attemptID, err := resolveDeliveryID(flagAttemptID, "attempt")
	if err != nil {
		return err
	}
	missionID := flagMissionID
	if missionID == "" {
		missionID = "mission_standalone_" + attemptID
	}
	provider, err := providerIdentity(prof.Name)
	if err != nil {
		return err
	}
	paths := delivery.ResolveRunPaths(config.Home(), attemptID, flagResultJSON, flagEventsJSONL, flagEvidenceJSON)

	if worktreePath != "" {
		notes = strings.TrimSpace(notes + " " + "SHIPYARD_WORKTREE_PATH=" + shellish(worktreePath))
	}
	taskArgs := strings.Join(strings.Fields(repoKey+" "+task+" "+notes), " ")
	taskArgs = strings.TrimSpace(taskArgs + " SHIPYARD_TRACE_ID=" + traceID + " SHIPYARD_ATTEMPT_ID=" + attemptID + " SHIPYARD_EVIDENCE_PATH=" + shellish(paths.EvidencePath))
	if flagRequireGates || flagRequireE2E {
		taskArgs += " SHIPYARD_REQUIRE_GATES=true"
	}
	if flagRequireE2E {
		taskArgs += " SHIPYARD_REQUIRE_E2E=true"
	}
	prompt := prof.Prompt(taskArgs)
	print := flagHeadless || flagPrint

	fmt.Fprintf(os.Stderr, "▶ shipyard: %s  task=%s  agent=%s/%s  (%s)\n",
		repoKey, orNone(task), filepath.Base(agentBin), prof.Name, runPath)
	if worktreePath != "" {
		fmt.Fprintf(os.Stderr, "▶ worktree: %s\n", worktreePath)
	}

	cmdArgs := prof.Argv(prompt, print)

	c := exec.Command(agentBin, cmdArgs...)
	c.Dir = runPath
	c.Env = append(os.Environ(),
		"SHIPYARD_TRACE_ID="+traceID,
		"SHIPYARD_MISSION_ID="+missionID,
		"SHIPYARD_ATTEMPT_ID="+attemptID,
		"SHIPYARD_RESULT_PATH="+paths.ResultPath,
		"SHIPYARD_EVENTS_PATH="+paths.EventsPath,
		"SHIPYARD_EVIDENCE_PATH="+paths.EvidencePath,
	)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	baseRevision := delivery.GitRevision(runPath)
	if baseRevision == nil {
		return fmt.Errorf("repo does not resolve to an exact Git revision: %s", runPath)
	}
	var worktree *string
	if worktreePath != "" {
		worktree = &worktreePath
	}
	var workPackage *string
	if flagWorkPackage != "" {
		workPackage = &flagWorkPackage
	}
	remoteURL := delivery.GitRemoteURL(runPath)
	eventTarget := delivery.Target{Kind: "cli", Name: repoKey, Environment: "shipyard"}
	eventActor := delivery.Actor{ActorID: "shipyard", Role: "system"}
	eventPolicy := delivery.PolicyDecision{Outcome: "not_applicable"}
	startedAt := time.Now()
	if err := delivery.AppendEvent(paths.EventsPath, delivery.ExecutionEvent{
		SchemaVersion:  delivery.SchemaVersion,
		RecordType:     "execution_event",
		RecordID:       "shipyard:" + attemptID + ":event:1",
		RecordedAt:     delivery.Timestamp(startedAt),
		TraceID:        traceID,
		IdempotencyKey: "shipyard:" + attemptID + ":event:1",
		TenantID:       "local",
		MissionID:      missionID,
		WorkPackageID:  workPackage,
		AttemptID:      attemptID,
		Repository: delivery.RepositoryRef{
			Repository: repoKey,
			RemoteURL:  remoteURL,
			Worktree:   worktree,
			Revision:   baseRevision,
		},
		Target:     eventTarget,
		Actor:      eventActor,
		Provenance: delivery.Provenance{Source: "shipyard", SourceRef: attemptID},
		Policy:     eventPolicy,
		Sequence:   1,
		EventType:  "attempt.started",
		Provider:   provider,
		Payload: map[string]any{
			"cwd":        runPath,
			"repository": repoKey,
		},
	}); err != nil {
		return fmt.Errorf("write attempt start event: %w", err)
	}
	runErr := c.Run()
	endedAt := time.Now()
	status, failureClass, failureDetail, exitCode := delivery.Failure(runErr)
	revision := delivery.GitRevision(runPath)
	if revision == nil && runErr == nil {
		status = "failed"
		failure := "infrastructure"
		detail := "agent exited successfully but the candidate Git revision could not be resolved"
		failureClass = &failure
		failureDetail = &detail
		exitCode = nil
		runErr = errors.New(detail)
	}
	repositoryDirty, dirtyErr := delivery.GitDirty(runPath)
	if dirtyErr != nil && runErr == nil {
		status = "failed"
		failure := "infrastructure"
		detail := "agent exited successfully but repository status could not be inspected: " + dirtyErr.Error()
		failureClass = &failure
		failureDetail = &detail
		exitCode = nil
		runErr = errors.New(detail)
	}
	if repositoryDirty && runErr == nil {
		status = "failed"
		failure := "gate"
		detail := "agent exited successfully but left uncommitted repository changes outside the candidate revision"
		failureClass = &failure
		failureDetail = &detail
		exitCode = nil
		runErr = errors.New(detail)
	}
	agentEvidence, evidenceErr := delivery.LoadAgentEvidence(paths.EvidencePath, revision, delivery.EvidenceRequirements{
		Required:        flagRequireGates || flagRequireE2E,
		RequireEndToEnd: flagRequireE2E,
		RequireImage:    flagRequireE2E,
	})
	if evidenceErr != nil && runErr == nil {
		status = "failed"
		failure := "gate"
		detail := evidenceErr.Error()
		failureClass = &failure
		failureDetail = &detail
		exitCode = nil
		runErr = errors.New(detail)
	}
	eventType := "attempt.completed"
	if runErr != nil {
		eventType = "attempt.failed"
	}
	if err := delivery.AppendEvent(paths.EventsPath, delivery.ExecutionEvent{
		SchemaVersion:  delivery.SchemaVersion,
		RecordType:     "execution_event",
		RecordID:       "shipyard:" + attemptID + ":event:2",
		RecordedAt:     delivery.Timestamp(endedAt),
		TraceID:        traceID,
		IdempotencyKey: "shipyard:" + attemptID + ":event:2",
		TenantID:       "local",
		MissionID:      missionID,
		WorkPackageID:  workPackage,
		AttemptID:      attemptID,
		Repository: delivery.RepositoryRef{
			Repository: repoKey,
			RemoteURL:  remoteURL,
			Worktree:   worktree,
			Revision:   revision,
		},
		Target:     eventTarget,
		Actor:      eventActor,
		Provenance: delivery.Provenance{Source: "shipyard", SourceRef: attemptID},
		Policy:     eventPolicy,
		Sequence:   2,
		EventType:  eventType,
		Provider:   provider,
		Payload: map[string]any{
			"status":        status,
			"exit_code":     exitCode,
			"failure_class": failureClass,
			"revision":      revision,
		},
	}); err != nil {
		return fmt.Errorf("write attempt terminal event: %w", err)
	}
	gatesReported := agentEvidence != nil
	gates := []delivery.GateResult{}
	artifacts := []string{}
	if agentEvidence != nil {
		gates = agentEvidence.Gates
		artifacts = agentEvidence.Artifacts
	}
	result := delivery.ExecutionResult{
		SchemaVersion:  delivery.SchemaVersion,
		RecordType:     "execution_result",
		TraceID:        traceID,
		IdempotencyKey: "shipyard:" + attemptID,
		MissionID:      missionID,
		WorkPackageID:  workPackage,
		AttemptID:      attemptID,
		Provider:       provider,
		Repository: delivery.RepositoryRef{
			Repository: repoKey,
			RemoteURL:  remoteURL,
			Worktree:   worktree,
			Revision:   revision,
		},
		BaseRevision:    baseRevision,
		RepositoryDirty: repositoryDirty,
		Status:          status,
		FailureClass:    failureClass,
		FailureDetail:   failureDetail,
		ExitCode:        exitCode,
		StartedAt:       delivery.Timestamp(startedAt),
		EndedAt:         delivery.Timestamp(endedAt),
		EventsPath:      paths.EventsPath,
		GatesReported:   gatesReported,
		Gates:           gates,
		Artifacts:       artifacts,
	}
	if err := delivery.WriteResult(paths.ResultPath, result); err != nil {
		return fmt.Errorf("write attempt result: %w", err)
	}
	fmt.Fprintf(os.Stderr, "▶ result: %s\n", paths.ResultPath)
	return runErr
}

func init() {
	// flags are registered on the root via PersistentFlags in Execute's tree;
	// kept here next to the command they serve.
}

// bindShipFlags is called from root to attach run flags.
func bindShipFlags(cmd *cobra.Command) {
	cmd.Flags().BoolVarP(&flagPrint, "print", "p", false, "headless/print mode (non-interactive)")
	cmd.Flags().BoolVar(&flagHeadless, "headless", false, "alias for --print")
	cmd.Flags().StringVar(&flagAgent, "agent", "", "agent binary to invoke (default: $SHIPYARD_AGENT or 'claude')")
	cmd.Flags().StringVar(&flagAgentProfile, "agent-profile", "", "invocation profile: claude|codex|copilot|lokai|opencode|generic (default: inferred from --agent; or $SHIPYARD_AGENT_PROFILE)")
	cmd.Flags().StringVar(&flagTraceID, "trace-id", "", "canonical trace ID (generated when omitted)")
	cmd.Flags().StringVar(&flagMissionID, "mission-id", "", "canonical mission ID (standalone ID when omitted)")
	cmd.Flags().StringVar(&flagWorkPackage, "work-package-id", "", "canonical work-package ID")
	cmd.Flags().StringVar(&flagAttemptID, "attempt-id", "", "canonical attempt ID (generated when omitted)")
	cmd.Flags().StringVar(&flagResultJSON, "result-json", "", "execution result path (default: config-home/runs/<attempt>/result.json)")
	cmd.Flags().StringVar(&flagEventsJSONL, "events-jsonl", "", "execution event path (default: config-home/runs/<attempt>/events.jsonl)")
	cmd.Flags().StringVar(&flagEvidenceJSON, "evidence-json", "", "agent evidence contract path (default: config-home/runs/<attempt>/agent-evidence.json)")
	cmd.Flags().StringVar(&flagBackend, "provider-backend", "", "inference backend identity recorded in the result")
	cmd.Flags().StringVar(&flagModelProfile, "provider-model-profile", "", "provider account/model profile identity")
	cmd.Flags().StringVar(&flagFunding, "provider-funding", "", "provider funding: subscription|api_metered|local")
	cmd.Flags().BoolVar(&flagRequireGates, "require-gates", false, "fail unless the agent writes a valid exact-revision gate evidence contract")
	cmd.Flags().BoolVar(&flagRequireE2E, "require-e2e-evidence", false, "fail unless the evidence contract includes a passing end-to-end gate and screenshot")
}

func resolveDeliveryID(value, prefix string) (string, error) {
	if value != "" {
		if strings.TrimSpace(value) != value || len(value) < 4 {
			return "", fmt.Errorf("%s id must be at least four non-whitespace characters", prefix)
		}
		return value, nil
	}
	return delivery.NewID(prefix)
}

func providerIdentity(profile string) (delivery.ProviderIdentity, error) {
	harness := map[string]string{
		"claude":   "claude_code",
		"codex":    "codex",
		"copilot":  "github_copilot_cli",
		"lokai":    "lokai",
		"opencode": "opencode",
		"generic":  "generic_acp",
	}[profile]
	if harness == "" {
		return delivery.ProviderIdentity{}, fmt.Errorf("unsupported provider profile: %s", profile)
	}
	funding := flagFunding
	if funding == "" {
		if profile == "lokai" {
			funding = "local"
		} else {
			funding = "subscription"
		}
	}
	if funding != "subscription" && funding != "api_metered" && funding != "local" {
		return delivery.ProviderIdentity{}, fmt.Errorf("invalid provider funding: %s", funding)
	}
	backend := flagBackend
	if backend == "" {
		backend = harness
	}
	modelProfile := flagModelProfile
	if modelProfile == "" {
		modelProfile = "default"
	}
	return delivery.ProviderIdentity{
		ProviderID: harness + ":headless:" + modelProfile,
		Harness:    harness,
		Transport:  "headless",
		Backend:    backend,
		Profile:    modelProfile,
		Funding:    funding,
	}, nil
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func orNone(s string) string {
	if s == "" {
		return "<none>"
	}
	return s
}

func createWorktree(cfg *config.Config, repoKey, task string) (string, error) {
	base := cfg.BaseBranch
	if base == "" {
		base = "main"
	}
	repoPath := cfg.ResolvedPath()
	ref := base
	if hasRemote(repoPath) {
		remoteCommit, err := remoteBranchCommit(repoPath, base)
		if err != nil {
			return "", err
		}
		// Fetch the advertised commit without writing FETCH_HEAD or any shared
		// remote-tracking ref. This avoids racing IDE/background fetches in large
		// repositories while still anchoring the worktree to current remote state.
		if err := runGit(repoPath, "fetch", "--no-tags", "--no-write-fetch-head", "origin", remoteCommit); err != nil {
			return "", err
		}
		ref = remoteCommit
	} else if gitSucceeds(repoPath, "rev-parse", "--verify", "--quiet", "origin/"+base) {
		ref = "origin/" + base
	}
	root := cfg.WorktreeRoot()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	path := filepath.Join(root, safePathPart(repoKey)+"-"+stamp+"-"+safePathPart(task))
	if err := runGit(repoPath, "worktree", "add", "--detach", path, ref); err != nil {
		return "", err
	}
	return path, nil
}

var gitObjectID = regexp.MustCompile(`^[0-9a-fA-F]{40,64}$`)

func remoteBranchCommit(repoPath, branch string) (string, error) {
	if !gitSucceeds(repoPath, "check-ref-format", "--branch", branch) {
		return "", fmt.Errorf("invalid base branch: %s", branch)
	}
	c := exec.Command("git", "-C", repoPath, "ls-remote", "--exit-code", "origin", "refs/heads/"+branch)
	out, err := c.Output()
	if err != nil {
		return "", fmt.Errorf("git ls-remote origin %s: %w", branch, err)
	}
	fields := strings.Fields(string(out))
	if len(fields) < 2 || !gitObjectID.MatchString(fields[0]) {
		return "", fmt.Errorf("git ls-remote origin %s returned no valid commit", branch)
	}
	return fields[0], nil
}

func runGit(repoPath string, args ...string) error {
	c := exec.Command("git", append([]string{"-C", repoPath}, args...)...)
	c.Stdout, c.Stderr = os.Stderr, os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

func hasRemote(repoPath string) bool {
	c := exec.Command("git", "-C", repoPath, "remote")
	out, err := c.Output()
	return err == nil && strings.TrimSpace(string(out)) != ""
}

func gitSucceeds(repoPath string, args ...string) bool {
	c := exec.Command("git", append([]string{"-C", repoPath}, args...)...)
	return c.Run() == nil
}

var unsafePathPart = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func safePathPart(s string) string {
	s = strings.Trim(unsafePathPart.ReplaceAllString(s, "-"), "-")
	if s == "" {
		return "task"
	}
	if len(s) > 64 {
		return strings.TrimRight(s[:64], "-")
	}
	return s
}

func shellish(s string) string {
	if strings.ContainsAny(s, " \t\n\"'") {
		return strconvQuote(s)
	}
	return s
}

func strconvQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}
