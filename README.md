<p align="center">
  <img src="assets/shipyard-hero.png" alt="shipyard — point an agent at a repo and a task, get a PR-ready branch back" width="100%">
</p>

# shipyard

[![CI](https://github.com/edihasaj/shipyard/actions/workflows/ci.yml/badge.svg)](https://github.com/edihasaj/shipyard/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/edihasaj/shipyard?sort=semver)](https://github.com/edihasaj/shipyard/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/edihasaj/shipyard.svg)](https://pkg.go.dev/github.com/edihasaj/shipyard)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**Point an agent at a repo + a task. Get a PR-ready branch back.**

shipyard runs a per-task pipeline against any repo you've configured, so you
stop doing the manual loop by hand:

```
resolve task → branch (your convention) → implement → gates (lint/type/test)
→ security review → adversarial code review → PR description → optional smoke
→ stop PR-ready  |  open a PR     (per the repo's config)
```

The pipeline logic is an installable **skill**; this binary is the launcher +
config layer around it. One config file per repo describes what differs
(task source, branch/commit convention, gates, push policy). Add a repo = add
a YAML, not new code.

## Install

```sh
# Homebrew (tap)
brew install edihasaj/tap/shipyard

# or from source
go install github.com/edihasaj/shipyard@latest

# install the pipeline skill for your agent (Claude Code by default)
shipyard install-skill
```

shipyard shells out to an agent CLI (default `claude`; override with
`$SHIPYARD_AGENT` or `--agent`).

### shipyard is a launcher, not an LLM client

shipyard contains **no model API calls** and no API key. It resolves your repo
config, builds the task prompt, and execs an agent CLI — the agent does the
thinking. The pipeline itself is the bundled `ship-task` skill (`SKILL.md`).
This keeps shipyard thin and lets it ride your agent's existing tools (`gh`,
`git`, MCP, `/security-review`, `/code-review`), repo context, and permission
model instead of reimplementing them.

### Agents

Each agent has an **invocation profile** (how shipyard renders the prompt and
builds argv). Pick it with `--agent-profile` or `$SHIPYARD_AGENT_PROFILE`;
otherwise it's inferred from the agent binary name.

| Profile | Agent | How the task is delivered |
|---|---|---|
| `claude` *(default)* | Claude Code | `/ship-task` slash command (runs the installed skill) |
| `codex` | OpenAI Codex CLI | pipeline inlined in the prompt; `codex exec` when headless |
| `copilot` | GitHub Copilot CLI | pipeline inlined; headless prompt mode with configured MCP servers |
| `lokai` | Lokai | pipeline inlined; `lokai -p` when headless |
| `opencode` | OpenCode | pipeline inlined; `opencode run --format json --auto` when headless |
| `generic` | any other CLI | pipeline inlined in the prompt; passed as one positional arg |

Skill-aware agents (Claude Code) use the installed skill; others receive the
full pipeline inlined in the prompt, so they don't need a separate install
step. Add an agent by adding a profile in `internal/agent` — no launch-path
changes.

Copilot uses MCP servers from `~/.copilot/mcp-config.json`, which makes it a
good fit for Jira-backed enterprise profiles. Headless runs default to the long
context window and high reasoning effort. Override those with
`SHIPYARD_COPILOT_CONTEXT` and `SHIPYARD_COPILOT_REASONING_EFFORT`.

## Configure a repo

```sh
shipyard init my-app          # scaffolds ~/.config/shipyard/repos/my-app.yml
$EDITOR ~/.config/shipyard/repos/my-app.yml
```

Config home resolves in order: `$SHIPYARD_HOME` → `./.shipyard` →
`$XDG_CONFIG_HOME/shipyard` (default `~/.config/shipyard`). Run `shipyard where`
to see the resolved paths. Configs are **yours** — keep them private; shipyard
itself ships only the schema + examples.

A minimal config:

```yaml
key: my-app
path: ~/code/my-app
task_source: github
github: { repo: acme/my-app }
base_branch: main
branch_format: "{type}/{slug}"
branch_types: { feature: feat, bug: fix, chore: chore }
commit_convention: conventional
gates:
  install: "pnpm install"
  lint: "pnpm lint"
  typecheck: "tsc --noEmit"
  test: "pnpm test"
worktree:
  enabled: true
  root: ~/Projects/farm/worktrees
vmlab:
  enabled: true
  target: marketing-site
  web: "goto http://localhost:3000 && screenshot /tmp/site.png"
review: { security: true, level: high }
pr: { base: main, draft: false }
push: ask              # manual | pr | ask
```

See [`internal/assets/schema/_schema.yml`](internal/assets/schema/_schema.yml)
for every field, documented.

### Custom PR templates (incl. Obsidian)

`pr.template` controls the PR body skeleton. Leave it `""` for the built-in
default (Summary / Changes / Testing / Risk / Linked task), or point it at your
team's template so every PR matches house style:

```yaml
pr:
  template: ~/templates/pr.md                                  # a file path
  # template: "obsidian://open?vault=main&file=Team/pr-template" # an Obsidian note
```

When set, the pipeline reads that template and fills in only the prose
placeholders and obvious tokens (e.g. `<TICKET-ID>`) — headers, comments, and
review checklists are preserved verbatim. Obsidian URLs are resolved with the
`obsidian` CLI (`obsidian read path="<note>.md" vault=<v>`), so you can keep a
PR template in your vault and reference it by URL.

## Use

```sh
shipyard list                                  # configured repos
shipyard my-app "add CSV export to reports"     # free-text task
shipyard my-app ABC-123                          # Jira key
shipyard my-app "#86 fix null totals"            # GitHub issue
shipyard https://github.com/acme/my-app/issues/86   # paste a URL — repo inferred
```

Or, inside an agent session already in the repo: `/ship-task my-app ABC-123`.

## Push policy is the safety rail

- `push: manual` — never pushes. Stops PR-ready and hands back. Use for
  enterprise repos where you push by hand.
- `push: ask` — summarizes, then asks.
- `push: pr` — pushes and opens the PR automatically.

## Worktrees and vmlab

For farm-style concurrency, enable `worktree.enabled`. shipyard creates a
detached git worktree from `base_branch`, runs the agent inside it, and passes
`SHIPYARD_WORKTREE_PATH=<path>` in the task notes so the bundled skill keeps all
edits in that worktree. Worktrees are left in place for inspection/cleanup.

For real smoke tests, set `vmlab.enabled` and one of `flow`, `command`, `web`,
or `gui`. The skill runs the matching `vmlab` command after the normal gates and
reports the evidence bundle/path when available.

## Execution records

Every launch receives canonical trace, mission, and attempt IDs. Shipyard
passes them to the agent as `SHIPYARD_TRACE_ID`, `SHIPYARD_MISSION_ID`, and
`SHIPYARD_ATTEMPT_ID`, then writes:

- `runs/<attempt>/events.jsonl` — durable canonical started/terminal lifecycle
  events with repository, target, actor, provenance, and policy context.
- `runs/<attempt>/result.json` — provider identity, exit/failure class, base
  revision, and exact candidate revision.

The runs directory lives under the resolved Shipyard config home, outside the
repository. Override paths with `--events-jsonl` and `--result-json`; accept
Oktapod IDs with `--trace-id`, `--mission-id`, `--work-package-id`, and
`--attempt-id`.

An agent exit is execution success only. Agents write the exact-revision
`shipyard.agent-evidence.v1` contract at `$SHIPYARD_EVIDENCE_PATH`; Shipyard
validates its gate states and existing artifact paths before copying them into
the canonical result. `--require-gates` fails closed when the contract is
missing or invalid. `--require-e2e-evidence` additionally requires a passing
end-to-end gate and screenshot. Shipyard never infers proof from friendly
terminal prose.

## Commands

| Command | What |
|---|---|
| `shipyard <repo> <task>` | run the pipeline (`-p`/`--print` for headless; `--agent`/`--agent-profile` to pick the agent) |
| `shipyard list` | list configured repos |
| `shipyard init <repo>` | scaffold a config from the schema |
| `shipyard install-skill` | install the ship-task skill for the agent |
| `shipyard where` | print the resolved config home |

## License

MIT © Edi Hasaj
