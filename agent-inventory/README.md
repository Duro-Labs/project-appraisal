# agent-inventory

Maps every skill, rule, memory and hook that Claude Code, Codex, Cursor and Hermes load on a machine into one JSON file, so inventories from several machines or developers can be compared and merged. Read-only: it never changes the files it maps.

Import its output into project appraisal with `appraisal catalog import FILE.json`. The catalog keeps content versions and source information; it does not activate or copy imported files into agent configuration.

    go run .                          # from this folder; writes agent-inventory-<host>-<date>.json
    go build -o agent-inventory .     # or build once and copy the static binary
    GOOS=darwin GOARCH=arm64 go build -o agent-inventory-mac .

## What it reads

- Global setup: `~/.claude` (CLAUDE.md, settings, hooks, skills, installed plugins), `~/.codex` (AGENTS.md, rules, hooks, skills), `~/.cursor` (skills, hooks.json and hooks), Hermes (`$HERMES_HOME`, profiles, external skill dirs), and the shared `~/.agents` (RULES.md, runtime, hooks, skills).
- Project setup in every folder found from session history: Claude transcripts, Cursor workspaces and `~/.claude/projects` entries whose transcripts were pruned, Codex rollouts, Hermes `state.db`. For each folder and its parents: AGENTS.md, CLAUDE.md, MEMORY.md, `.claude/{settings,skills,hooks,rules,memory}`, `.codex/{hooks,skills,config.toml}`, `.cursor/{skills,rules,hooks.json,hooks}`, `.agents/skills`, `skills/`, Hermes files.

Flags:

| Flag | Effect |
|---|---|
| `-o FILE` | output path, `-` for stdout |
| `--scan DIR` | also map every git repo under DIR (`--depth`, default 4), including repos no session ran in |
| `--workspace DIR` | also map one project folder |
| `--no-sessions` | skip session history; map only the global setup and `--scan`/`--workspace` folders |
| `--copies` | keep identical files in other worktrees of a repo as separate items (default: one item listing its `copies`) |
| `--no-content` | leave file contents out |

Honors `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `HERMES_HOME`.

## Output

`schema` is `agent-inventory/2`. Each item:

| Field | Meaning |
|---|---|
| `kind` | `skill`, `rule`, `memory` or `hook` (hook scripts and the configs that register them) |
| `tool`, `also` | tool whose folder holds the file, and other tools that load the same file through a link |
| `name` | skill folder name; `plugin:skill` for plugin skills |
| `scope`, `global` | `Global` for always-on setup, else the project folder |
| `path` | `~`-relative path |
| `repo` | for files inside a git repo: `remote` (origin, normalized to `host/org/repo`, credentials removed) and `path` inside the repo. Match items across developers on this pair, not on `path` |
| `plugin`, `builtin` | plugin that ships the skill; tool that bundles it (Codex, claude.ai, Hermes) |
| `off`, `off_for`, `run_by` | why an item does not load, per tool when it differs; which tools run a hook script |
| `size`, `modified`, `copies`, `error` | file size and mtime; identical files in other worktrees (see `--copies`); read error |
| `sha256`, `content` | hash of the file as on disk, and its content with secrets masked |
| `files` | for skills: every file in the skill's folder with its path, size, `mode` (permission bits), sha256, and text `content` (redacted) or `base64` for binary files; a symlink carries its `link` target and the target's content |
| `redacted`, `error` | which secret patterns were masked; a per-file read error |

Top level: `schema`, `generated_at`, `host`, `user`, `os`, `homes` (tool to config folder: `claude`, `codex`, `cursor`, `hermes`, `shared`), `workspaces`, `counts`, `items`.

Secrets are masked by pattern (API keys, GitHub and Slack tokens, bearer tokens, private keys, credentials in URLs) and, in config files, by key name (`*token*`, `*secret*`, `*api_key*`, `*password*`). Pattern matching misses secrets with no recognizable shape, and memory files can hold private notes: read the file before sharing it.
