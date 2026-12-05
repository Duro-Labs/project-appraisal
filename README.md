# project-appraisal

Measures where AI spend goes. `appraisal sweep` reads every local Claude Code, Codex and Hermes session, links sessions that are the same piece of work, and totals their tokens per group. `appraisal serve` opens a local page to merge, split, nest and rename groups; totals recalculate on every edit.

The **Environment** view lists the skills, rules, memories, hooks and plugins found in each workspace and in the catalog. It shows which files are already in the catalog, which are built into a tool, and why a file was not ingested. Catalog items can have several versions from this machine or imported inventories, with origins and file diffs. Catalog scanning and browsing do not change the agent files on disk. The Environment view also acts on them: it activates skills globally or per project, shows drift between the catalog and the files on disk, takes a workspace over and restores backups. Every action shows a dry run first. Applied actions are backed up under the data folder's `backups/`, and backups are never pruned. Nothing is written until the location table in `internal/locations/locations.json` has been confirmed by `appraisal env probe-locations`.

Sessions default to most recent activity in each group tree, with a Most tokens option. Environment workspaces and Catalog items default to recent session activity, with a Name option. Workspace activity uses the latest session whose working directory is inside that project; a catalog item uses the latest activity in a workspace where an origin was recorded. Global stays first in the workspace list, and entries without matching sessions follow dated entries.

    make build                     # builds web assets with Node, then the Go binary
    go build -o appraisal ./cmd/appraisal  # also works with committed web assets; no Node needed
    ./appraisal sweep              # incremental; JEV judges uncertain pairs (budget --max-judgments, default 500)
    ./appraisal sweep --no-judge   # rules only, no network
    ./appraisal status
    ./appraisal catalog scan       # scans this machine and configured set-repo branches into the database
    ./appraisal catalog import FILE.json
    ./appraisal catalog status
    ./appraisal serve              # http://127.0.0.1:7790
    ./appraisal env workspaces
    ./appraisal env action '{"Action":"make_global","ItemID":12}'   # dry run; add --apply to write
    ./appraisal env take-over global                                 # dry run; add --apply to write
    ./appraisal env update-sources                                   # dry run; add --apply to write
    ./appraisal env backups
    ./appraisal env restore RUN --apply

## Command line

Everything the Environment view does is also a command. Items are named by catalog key (`skill:NAME`, `rule:RULES.md#SECTION`, `plugin:NAME@MARKET`) or ID; workspaces by `global`, ID or path. Changes are dry runs until `--apply`.

    ./appraisal catalog list [--kind skill]               # every catalog item with its tools and description
    ./appraisal catalog show skill:NAME                   # the item's latest version in full
    ./appraisal env status global                         # every item in a workspace and its state
    ./appraisal env imports /path/to/project              # only what is placed there
    ./appraisal env activate skill:NAME /path/to/project  # add to a project (or make global with `global`); --tools Claude,Codex
    ./appraisal env deactivate skill:NAME global
    ./appraisal env blank /path/to/project                # exclude every active Global item that has a per-project switch
    ./appraisal env blank /path/to/project --undo         # lift those exclusions

`suggest` reads a folder's manifests (composer.json, package.json, go.mod, Cargo.toml, pyproject.toml, Gemfile, Docker files, WordPress headers, the git remote) into facts such as `laravel react go github`, and lists the Global skills and rules whose tags fit: `core` (any project), `stack:<x>` (only with x), `needs:git|github|docker`, `extra` (listed, placed only with `--all`), `personal` and `skip` (never). Tags live in `$XDG_CONFIG_HOME/project-appraisal/tags.tsv`, one line per item: `kind<TAB>id<TAB>tags<TAB>source`, where id is the skill name, `rules/<section>` or `runtime/<tool>`. Items without a line are tagged once by Claude Haiku (source `auto`; `--no-model` skips it); `--scope brief.md` also asks it which technologies a written brief implies. `--apply` places the suggestions in the folder's workspace.

    ./appraisal env suggest /path/to/project [--stack laravel,github] [--scope brief.md] [--apply [--all]]

In the web UI, a project workspace's **Suggest** button shows the same list from the workspace folder and adds the checked items to the project with their tools. It reads the tags file but never calls the model, so untagged items are counted, not tagged; run the command once to tag them.

`blank` reports each item it keeps because its tool has no per-project switch (Codex skills, Cursor). MCP servers, agents and Codex features are not catalog items and are not switched off.

## Hermes

Hermes is a fourth skill tool. A Global Hermes skill is copied into `~/.agents/hermes-skills`, the folder Hermes reads through `skills.external_dirs`; a project one into `<ws>/.hermes/skills`, which Hermes loads only in repos trusted with `hermes skills trust`. The `hermes-skills` set repo is dissolved like the others (`appraisal env dissolve-sets`): every branch's skills, linked ones included, are kept as catalog versions before its `.git` is removed. Hermes switches skills off per profile, not per folder, so a Hermes skill cannot be excluded from one project. Hermes hooks, memories and `SOUL.md` are not placed by the catalog.

## Profiles and sharing

A profile is a named set of placements: `save` records what is active in a workspace, `apply` places the same items with the same tools in another workspace (skipping what is already there), and `remove` deactivates them. Profiles are JSON files under the data folder's `profiles/`.

    ./appraisal env profile save web /path/to/project --apply
    ./appraisal env profile apply web /path/to/other-project --apply
    ./appraisal env profile remove web /path/to/other-project --apply
    ./appraisal env profile list | show web

`catalog export FILE` writes the skills and `RULES.md` sections active in Global as an `agent-inventory/2` file, with secrets masked by the scanner's redaction, for a teammate's `catalog import`. A teammate's whole setup comes the other way through `agent-inventory`.

## Edit locations

An item can have an edit location: a folder you edit directly for a skill, or the script file for a hook. Set it from the item panel (`Edit location`, then `Set edit location`) or with `appraisal env action '{"Action":"set_source","ItemID":12,"Path":"/path/to/folder"}'`. The catalog row shows `newer in source` when that location differs from the catalog version, and a placement shows `Update from source` when it is behind.

`appraisal env update-sources` reviews every placement that is behind its edit location and updates them; add `--apply` to write. Choosing a skill version for a placement pins it, so it stops following the source. `Follow source` (`follow_source`) unpins it.

## Hooks

Global hook placements manage individual entries in Claude's `settings.json` and Codex's `hooks.json`. Cursor hooks and project hook placements are not supported yet. Ownership is the exact recorded entry bytes, event and matcher; no tag is added to the config. The hook's edit location is its script file, which stays where it is edited. Updating from source saves a script version and changes a config entry only if its command still runs another copy.

`Take over hooks` claims scanned entries in place, so existing hooks keep running during the action. It removes unmanaged entries without a script and refuses entries whose script exists but is absent from the catalog until the next scan. An owned entry can drift as `missing`, `changed`, `reformatted`, `duplicated` or `unreadable`; use Adopt drift to record the current entry or Revert drift to restore the recorded bytes. Codex requires trust again for new or moved hook entries, and the app does not trust them itself.

The CLI equivalent is `appraisal env take-over global --kind hook` for a dry run, or `appraisal env take-over global --kind hook --apply` to write.

## Rules

Global rules live as marked blocks (`<!-- appraisal:item <key> -->` … `<!-- /appraisal:item -->`): one block per rule in Codex's `~/.codex/AGENTS.md`, and one file per rule in Claude's `~/.claude/rules/`, so a project can exclude a single rule from Claude. Project rules are blocks in each worktree's `CLAUDE.md` (Claude) or `AGENTS.md` (Codex, Cursor), and `.mdc` rules are files in `.cursor/rules/`. Text outside the markers is never touched, a tracked target is refused, and a target the catalog creates is added to `.git/info/exclude`.

A rule's edit location is a file, or one section of a sectioned `RULES.md` written as `path#section`. `Take over rules` replaces the `rules-build` output: it needs `CLAUDE.md` to import only `RULES.md` and the Claude runtime note, and `AGENTS.md` to equal the generator's output; otherwise it refuses with nothing written. `appraisal env update-rules` follows whole section files: a new section becomes a Global rule for its siblings' tools, a deleted one is deactivated, and changed text is written into every block. Owned blocks drift as `changed`, `missing` or `unreadable`. Global Cursor rules and Codex execution-policy `.rules` files are not managed.

    ./appraisal env take-over global --kind rule       # dry run; add --apply to write
    ./appraisal env update-rules                       # dry run; add --apply to write

## Plugins and project exclusion

Claude plugins are switched by members of `enabledPlugins`: Global placements own a member in `~/.claude/settings.json`, project placements one in each worktree's `.claude/settings.local.json`. Ownership is the exact member; every other byte of the file, including hook entries, is left as it is. Codex and Cursor plugins are not managed. `Take over plugins` claims each `true` member naming an installed catalog plugin in place, without writing; `false` members are listed and left alone. An owned member drifts as `missing`, `changed` or `unreadable`.

An item active in Global can be excluded from one project with `Exclude from project`, for the tools whose capability the item panel shows as supported: a Claude plugin gets `"<plugin>": false` in `enabledPlugins`, a Claude skill `"<skill>": "off"` in `skillOverrides`, a Global Claude rule the path of its file in `claudeMdExcludes`. All three go into the project's `.claude/settings.local.json`; a tracked copy of that file is refused, and an untracked one is added to `.git/info/exclude`. Memories are reported unsupported. Without `--tools`, an exclusion covers the item's Global tools that have a switch. `Undo exclusion` removes what the exclusion added. The capability table is at `GET /api/capabilities`.

    ./appraisal env take-over global --kind plugin                    # dry run; add --apply to write
    ./appraisal env exclude plugin:NAME@MARKET /path/to/project      # dry run; add --apply to write
    ./appraisal env unexclude plugin:NAME@MARKET /path/to/project --apply

## Memories

Memory placements manage Claude project memories: one file in the project's memory folder under `~/.claude/projects/<key>/memory/` and the one line in `MEMORY.md` that links it. Claude keeps one memory folder per git repository, so all worktrees of a project share it. Claude has no global memory folder, and Codex and Cursor memories are not supported. A project whose settings move the memory folder (`autoMemoryDirectory`) is refused. A memory file the catalog does not own is never drift and is never removed, and hand-written index lines and prose keep their bytes. Adding a memory creates the folder and `MEMORY.md` when they are missing; deactivating removes the owned file and line, and removes `MEMORY.md` only if the catalog created it and it is now empty. Folders are left in place.

`Take over memories` on a project claims the scanned memory files and their index lines in place and writes nothing; files the last scan has not seen are listed and stay unmanaged until a rescan. An owned memory can drift as `missing` or `changed`, and its line as `missing`, `reworded`, `duplicated` or `unreadable`. Every write and claim rechecks its file and the index right before it happens and fails the run if a session changed them since the plan; a session that writes in the instant between the recheck and the write can still lose that write, and the backup run holds the previous bytes.

Apply sends the dry run's digest, so a plan that changed since the review is refused. In the CLI, a dry run prints `digest <hex>`; pass it back with `--expect`: `appraisal env take-over /path/to/project --kind memory`, then `appraisal env take-over /path/to/project --kind memory --apply --expect <hex>`.

Reads `~/.claude/projects` plus any archived copies unpacked to `<data>/archives/claude/<name>/projects` (a session already present live is never replaced by its archived copy), `$CODEX_HOME` (default `~/.codex`) and every Hermes profile `state.db` under `$HERMES_HOME` (default `$XDG_DATA_HOME/hermes` if present, else `~/.hermes`), all read-only. Writes only `$XDG_DATA_HOME/project-appraisal/appraisal.db` (default `~/.local/share/project-appraisal/`).

Optional Obsidian Vault connector following the [hoard](https://github.com/Duro-Labs/hoard) layout: it groups non-code sessions by Vault subject folder and links sessions that wrote the same Vault note. The root comes from `--vault <root>`, `APPRAISAL_VAULT=<root>`, or hoard's `HOARD_VAULT_ROOT`; off by default. Only session cards (prompt excerpts, file names, branch) are sent to TypeSafe JEV; the key comes from `TYPESAFE_API_KEY` or Hermes's `.env`.

Token counts are usage as recorded by each tool, deduplicated per API request. They are not a bill: cost (phase 2) is applied later per model and plan.

`agent-inventory/` is a standalone Go module that writes one machine's agent setup to a JSON file for importing into the catalog; see its README.
