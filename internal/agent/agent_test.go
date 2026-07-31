package agent

import "testing"

func TestProfileForInfersFromBinaryName(t *testing.T) {
	cases := map[string]string{
		"claude":           "claude",
		"/usr/bin/claude":  "claude",
		"Claude.exe":       "claude",
		"codex":            "codex",
		"lokai":            "lokai",
		"/repo/bin/lokai":  "lokai",
		"opencode":         "opencode",
		"copilot":          "copilot",
		"/opt/bin/copilot": "copilot",
		"my-custom-agent":  "generic",
		"":                 "generic",
		"/opt/llm/aider":   "generic",
	}
	for in, want := range cases {
		if got := ProfileFor(in).Name; got != want {
			t.Errorf("ProfileFor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProfileByNameUnknownFallsBack(t *testing.T) {
	if p, ok := ProfileByName("nope"); ok || p.Name != "generic" {
		t.Errorf("ProfileByName(nope) = (%q,%v), want (generic,false)", p.Name, ok)
	}
	if p, ok := ProfileByName("CODEX"); !ok || p.Name != "codex" {
		t.Errorf("ProfileByName(CODEX) = (%q,%v), want (codex,true)", p.Name, ok)
	}
}

func TestPromptSlashVsInlined(t *testing.T) {
	claude, _ := ProfileByName("claude")
	if got := claude.Prompt("repo TASK-1"); got != "/ship-task repo TASK-1" {
		t.Errorf("claude prompt = %q", got)
	}

	generic, _ := ProfileByName("generic")
	p := generic.Prompt("repo TASK-1")
	if len(p) < 200 { // SKILL.md is inlined, so the prompt is large
		t.Errorf("generic prompt too short to contain inlined skill: %d bytes", len(p))
	}
}

func TestArgvPrintModes(t *testing.T) {
	claude, _ := ProfileByName("claude")
	// headless: -p <prompt> --permission-mode acceptEdits --allowedTools <rules>
	if got := claude.Argv("X", true); len(got) != 6 || got[0] != "-p" ||
		got[3] != "acceptEdits" || got[4] != "--allowedTools" || got[5] != "Bash(git:*)" {
		t.Errorf("claude print argv = %v", got)
	}
	if got := claude.Argv("X", false); len(got) != 1 || got[0] != "X" {
		t.Errorf("claude interactive argv = %v", got)
	}
	codex, _ := ProfileByName("codex")
	// headless: exec --sandbox <mode> -- <prompt>
	if got := codex.Argv("X", true); len(got) != 5 || got[0] != "exec" ||
		got[1] != "--sandbox" || got[2] != "workspace-write" || got[3] != "--" || got[4] != "X" {
		t.Errorf("codex print argv = %v", got)
	}
	// interactive: -- <prompt> (guards leading "---" of an inlined skill)
	if got := codex.Argv("X", false); len(got) != 2 || got[0] != "--" || got[1] != "X" {
		t.Errorf("codex interactive argv = %v", got)
	}
	lokai, _ := ProfileByName("lokai")
	if got := lokai.Argv("X", true); len(got) != 2 || got[0] != "-p" || got[1] != "X" {
		t.Errorf("lokai print argv = %v", got)
	}
	opencode, _ := ProfileByName("opencode")
	if got := opencode.Argv("X", true); len(got) != 6 || got[0] != "run" ||
		got[1] != "--format" || got[2] != "json" || got[3] != "--auto" || got[4] != "--" || got[5] != "X" {
		t.Errorf("opencode print argv = %v", got)
	}
	copilot, _ := ProfileByName("copilot")
	if got := copilot.Argv("X", true); len(got) != 10 || got[0] != "-p" ||
		got[1] != "X" || got[2] != "--allow-all" || got[7] != "long_context" ||
		got[8] != "--reasoning-effort" || got[9] != "high" {
		t.Errorf("copilot print argv = %v", got)
	}
}

func TestHeadlessOverridesViaEnv(t *testing.T) {
	t.Setenv("SHIPYARD_HEADLESS_ALLOWED", "Bash(git:*),Bash(pnpm test:*)")
	t.Setenv("SHIPYARD_CODEX_SANDBOX", "danger-full-access")
	claude, _ := ProfileByName("claude")
	if got := claude.Argv("X", true); got[5] != "Bash(git:*),Bash(pnpm test:*)" {
		t.Errorf("claude allowedTools override = %v", got)
	}
	codex, _ := ProfileByName("codex")
	if got := codex.Argv("X", true); got[2] != "danger-full-access" {
		t.Errorf("codex sandbox override = %v", got)
	}
	t.Setenv("SHIPYARD_COPILOT_CONTEXT", "default")
	t.Setenv("SHIPYARD_COPILOT_REASONING_EFFORT", "xhigh")
	copilot, _ := ProfileByName("copilot")
	got := copilot.Argv("X", true)
	if got[7] != "default" || got[9] != "xhigh" {
		t.Errorf("copilot env overrides = %v", got)
	}
}
