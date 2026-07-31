package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edihasaj/shipyard/internal/config"
)

// buildBinary compiles shipyard once into a temp dir and returns its path.
func buildBinary(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "shipyard")
	// build from the module root (two levels up from internal/cli)
	cmd := exec.Command("go", "build", "-o", bin, "../..")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build failed: %v\n%s", err, out)
	}
	return bin
}

// fakeAgent writes a small script that records argv + cwd to logPath.
func fakeAgent(t *testing.T, logPath string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fakeagent")
	script := "#!/usr/bin/env bash\n" +
		"echo \"CWD=$(pwd)\" >> " + logPath + "\n" +
		"echo \"ARGS=$*\" >> " + logPath + "\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// setupHome creates a config home with one repo config and returns (home, repoPath).
func setupHome(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	repo := initGitRepo(t)
	reposDir := filepath.Join(home, "repos")
	if err := os.MkdirAll(reposDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "key: testrepo\npath: " + repo + "\n" +
		"task_source: github\ngithub:\n  repo: acme/testrepo\n" +
		"base_branch: main\nbranch_format: \"{type}/{slug}\"\n" +
		"push: ask\n"
	if err := os.WriteFile(filepath.Join(reposDir, "testrepo.yml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	return home, repo
}

// run drives shipyard with the claude profile pinned, so the fake agent (whose
// name doesn't match a built-in profile) still receives the "/ship-task …"
// slash command rather than the generic inlined-skill prompt.
func run(t *testing.T, bin, home, agent string, args ...string) (string, error) {
	t.Helper()
	return runProfile(t, bin, home, agent, "claude", args...)
}

func runProfile(t *testing.T, bin, home, agent, profile string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	env := append(os.Environ(),
		"SHIPYARD_HOME="+home,
		"SHIPYARD_AGENT="+agent,
	)
	if profile != "" {
		env = append(env, "SHIPYARD_AGENT_PROFILE="+profile)
	}
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestPlainInvoke(t *testing.T) {
	bin := buildBinary(t)
	home, repo := setupHome(t)
	log := filepath.Join(t.TempDir(), "agent.log")
	agent := fakeAgent(t, log)

	if _, err := run(t, bin, home, agent, "testrepo", "add csv export"); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	b, _ := os.ReadFile(log)
	s := string(b)
	physicalRepo, _ := filepath.EvalSymlinks(repo)
	if !strings.Contains(s, "CWD="+physicalRepo) {
		t.Errorf("agent not run in repo cwd:\n%s", s)
	}
	if !strings.Contains(s, "/ship-task testrepo add csv export") {
		t.Errorf("prompt malformed:\n%s", s)
	}
}

func TestURLInference(t *testing.T) {
	bin := buildBinary(t)
	home, _ := setupHome(t)
	log := filepath.Join(t.TempDir(), "agent.log")
	agent := fakeAgent(t, log)

	if _, err := run(t, bin, home, agent, "https://github.com/acme/testrepo/issues/42"); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	b, _ := os.ReadFile(log)
	if !strings.Contains(string(b), "/ship-task testrepo") {
		t.Errorf("URL did not resolve to testrepo:\n%s", b)
	}
}

func TestHeadlessFlag(t *testing.T) {
	bin := buildBinary(t)
	home, _ := setupHome(t)
	log := filepath.Join(t.TempDir(), "agent.log")
	agent := fakeAgent(t, log)

	if _, err := run(t, bin, home, agent, "-p", "testrepo", "fix bug"); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	b, _ := os.ReadFile(log)
	s := string(b)
	if !strings.Contains(s, "-p") || !strings.Contains(s, "acceptEdits") {
		t.Errorf("headless flags not forwarded:\n%s", s)
	}
}

func TestWorktreeRunsAgentInGeneratedWorktree(t *testing.T) {
	bin := buildBinary(t)
	home := t.TempDir()
	repo := initGitRepo(t)
	root := filepath.Join(t.TempDir(), "worktrees")
	reposDir := filepath.Join(home, "repos")
	if err := os.MkdirAll(reposDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "key: testrepo\npath: " + repo + "\n" +
		"base_branch: main\nbranch_format: \"{type}/{slug}\"\n" +
		"worktree:\n  enabled: true\n  root: " + root + "\n" +
		"push: ask\n"
	if err := os.WriteFile(filepath.Join(reposDir, "testrepo.yml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "agent.log")
	agent := fakeAgent(t, log)

	if _, err := run(t, bin, home, agent, "testrepo", "fix browser smoke"); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	s := readFile(t, log)
	if strings.Contains(s, "CWD="+repo) {
		t.Fatalf("agent ran in source repo, not worktree:\n%s", s)
	}
	physicalRoot, _ := filepath.EvalSymlinks(root)
	if !strings.Contains(s, "CWD="+physicalRoot) {
		t.Errorf("agent cwd did not point under worktree root:\n%s", s)
	}
	if !strings.Contains(s, "SHIPYARD_WORKTREE_PATH=") {
		t.Errorf("prompt did not include worktree path note:\n%s", s)
	}
}

func TestRemoteWorktreeUsesAdvertisedCommitWithoutUpdatingTrackingRef(t *testing.T) {
	repo := initGitRepo(t)
	bare := filepath.Join(t.TempDir(), "origin.git")
	runGitForTest(t, t.TempDir(), "init", "--bare", bare)
	runGitForTest(t, repo, "remote", "add", "origin", bare)
	runGitForTest(t, repo, "push", "-u", "origin", "main")
	old := strings.TrimSpace(gitOutputForTest(t, repo, "rev-parse", "HEAD"))
	if err := os.WriteFile(filepath.Join(repo, "next.txt"), []byte("next\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitForTest(t, repo, "add", "next.txt")
	runGitForTest(t, repo, "-c", "user.name=Shipyard Test", "-c", "user.email=shipyard@example.com", "commit", "-m", "next")
	want := strings.TrimSpace(gitOutputForTest(t, repo, "rev-parse", "HEAD"))
	runGitForTest(t, repo, "push", "origin", "main")
	runGitForTest(t, repo, "update-ref", "refs/remotes/origin/main", old)

	cfg := &config.Config{Key: "testrepo", Path: repo, BaseBranch: "main"}
	cfg.Worktree.Root = filepath.Join(t.TempDir(), "worktrees")
	path, err := createWorktree(cfg, "testrepo", "remote-head")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(gitOutputForTest(t, path, "rev-parse", "HEAD")); got != want {
		t.Fatalf("worktree HEAD = %s, want remote %s", got, want)
	}
	if got := strings.TrimSpace(gitOutputForTest(t, repo, "rev-parse", "origin/main")); got != old {
		t.Fatalf("origin/main changed to %s, want untouched %s", got, old)
	}
}

// Non-claude agents have no ship-task skill, so the generic profile must inline
// the whole pipeline (SKILL.md) plus the task inputs into the prompt.
func TestGenericProfileInlinesSkill(t *testing.T) {
	bin := buildBinary(t)
	home, _ := setupHome(t)
	log := filepath.Join(t.TempDir(), "agent.log")
	agent := fakeAgent(t, log)

	if _, err := runProfile(t, bin, home, agent, "generic", "testrepo", "fix bug"); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	s := readFile(t, log)
	if !strings.Contains(s, "point-and-ship pipeline") {
		t.Errorf("generic profile did not inline SKILL.md:\n%s", s)
	}
	if !strings.Contains(s, "Inputs") || !strings.Contains(s, "testrepo fix bug") {
		t.Errorf("generic profile did not append inputs:\n%s", s)
	}
}

// codex uses `codex exec <prompt>` in headless mode.
func TestCodexHeadless(t *testing.T) {
	bin := buildBinary(t)
	home, _ := setupHome(t)
	log := filepath.Join(t.TempDir(), "agent.log")
	agent := fakeAgent(t, log)

	if _, err := runProfile(t, bin, home, agent, "codex", "-p", "testrepo", "fix bug"); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	s := readFile(t, log)
	if !strings.Contains(s, "ARGS=exec ") {
		t.Errorf("codex headless did not use `exec`:\n%s", s)
	}
}

func TestWritesCanonicalExecutionResult(t *testing.T) {
	bin := buildBinary(t)
	home, _ := setupHome(t)
	log := filepath.Join(t.TempDir(), "agent.log")
	agent := fakeAgent(t, log)
	resultPath := filepath.Join(t.TempDir(), "result.json")
	eventsPath := filepath.Join(t.TempDir(), "events.jsonl")

	if _, err := runProfile(
		t,
		bin,
		home,
		agent,
		"codex",
		"--trace-id", "trace_test_001",
		"--mission-id", "mission_test_001",
		"--attempt-id", "attempt_test_001",
		"--result-json", resultPath,
		"--events-jsonl", eventsPath,
		"testrepo", "fix bug",
	); err != nil {
		t.Fatalf("run failed: %v", err)
	}

	result := readFile(t, resultPath)
	if !strings.Contains(result, `"schema_version": "delivery.v1"`) ||
		!strings.Contains(result, `"attempt_id": "attempt_test_001"`) ||
		!strings.Contains(result, `"harness": "codex"`) ||
		!strings.Contains(result, `"gates_reported": false`) {
		t.Fatalf("unexpected execution result:\n%s", result)
	}
	events := readFile(t, eventsPath)
	if !strings.Contains(events, `"event_type":"attempt.started"`) ||
		!strings.Contains(events, `"event_type":"attempt.completed"`) ||
		!strings.Contains(events, `"idempotency_key":"shipyard:attempt_test_001:event:1"`) ||
		!strings.Contains(events, `"tenant_id":"local"`) ||
		!strings.Contains(events, `"actor":{"actor_id":"shipyard","role":"system"}`) {
		t.Fatalf("unexpected execution events:\n%s", events)
	}
}

func TestRequiredEndToEndEvidenceFlowsIntoCanonicalResult(t *testing.T) {
	bin := buildBinary(t)
	home, _ := setupHome(t)
	agent := filepath.Join(t.TempDir(), "evidence-agent")
	script := `#!/usr/bin/env bash
set -euo pipefail
artifact="$(dirname "$SHIPYARD_EVIDENCE_PATH")/proof.png"
printf proof > "$artifact"
revision="$(git rev-parse HEAD)"
printf '{"schema_version":"shipyard.agent-evidence.v1","revision":"%s","gates":[{"name":"live","status":"passed","evidence_id":"proof.png","kind":"browser","end_to_end":true,"command":"smoke","assertions":["result visible"]}],"artifacts":["%s"]}\n' "$revision" "$artifact" > "$SHIPYARD_EVIDENCE_PATH"
`
	if err := os.WriteFile(agent, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	resultPath := filepath.Join(t.TempDir(), "result.json")
	if out, err := runProfile(t, bin, home, agent, "codex", "--require-gates", "--require-e2e-evidence", "--result-json", resultPath, "testrepo", "prove it"); err != nil {
		t.Fatalf("run failed: %v\n%s", err, out)
	}
	result := readFile(t, resultPath)
	if !strings.Contains(result, `"gates_reported": true`) || !strings.Contains(result, `"end_to_end": true`) || !strings.Contains(result, `proof.png`) {
		t.Fatalf("evidence missing from result:\n%s", result)
	}
}

func TestRequiredEvidenceFailsWhenAgentWritesNoContract(t *testing.T) {
	bin := buildBinary(t)
	home, _ := setupHome(t)
	agent := fakeAgent(t, filepath.Join(t.TempDir(), "agent.log"))
	resultPath := filepath.Join(t.TempDir(), "result.json")
	out, err := runProfile(t, bin, home, agent, "codex", "--require-e2e-evidence", "--result-json", resultPath, "testrepo", "prove it")
	if err == nil {
		t.Fatalf("expected missing evidence failure:\n%s", out)
	}
	result := readFile(t, resultPath)
	if !strings.Contains(result, `"failure_class": "gate"`) || !strings.Contains(result, "required agent evidence contract was not written") {
		t.Fatalf("unexpected result:\n%s", result)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func initGitRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGitForTest(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitForTest(t, repo, "add", "README.md")
	runGitForTest(t, repo, "-c", "user.name=Shipyard Test", "-c", "user.email=shipyard@example.com", "commit", "-m", "init")
	return repo
}

func runGitForTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func gitOutputForTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func TestUnknownRepoFails(t *testing.T) {
	bin := buildBinary(t)
	home, _ := setupHome(t)
	agent := fakeAgent(t, filepath.Join(t.TempDir(), "a.log"))

	out, err := run(t, bin, home, agent, "nonexistent", "x")
	if err == nil {
		t.Error("expected nonzero exit for unknown repo")
	}
	if !strings.Contains(out, "testrepo") {
		t.Errorf("error should list configured repos:\n%s", out)
	}
}

func TestUnresolvableURLFails(t *testing.T) {
	bin := buildBinary(t)
	home, _ := setupHome(t)
	agent := fakeAgent(t, filepath.Join(t.TempDir(), "a.log"))

	if _, err := run(t, bin, home, agent, "https://github.com/who/unknown/issues/1"); err == nil {
		t.Error("expected nonzero exit for unresolvable URL")
	}
}

func TestListAndWhere(t *testing.T) {
	bin := buildBinary(t)
	home, _ := setupHome(t)
	agent := fakeAgent(t, filepath.Join(t.TempDir(), "a.log"))

	out, err := run(t, bin, home, agent, "list")
	if err != nil || !strings.Contains(out, "testrepo") {
		t.Errorf("list failed: %v\n%s", err, out)
	}
	out, err = run(t, bin, home, agent, "where")
	if err != nil || !strings.Contains(out, home) {
		t.Errorf("where failed: %v\n%s", err, out)
	}
}
