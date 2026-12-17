# AGENTS.md

## Project

Single-binary Go CLI for task management backed by a **Markdown vault** (folders = projects, `.md` files = tasks). No database, server, frontend, or generated code. The module is named `task-cli`, so internal imports are `task-cli/internal/...`. The only external dependency is `go.yaml.in/yaml/v3`.

## Build and test

- `make build` — static build (`CGO_ENABLED=0`) to `dist/task-cli` (gitignored).
- `make test` — runs `go test ./...`.
- Single test: `go test ./internal/cmd -run TestTaskAdd` or `go test ./internal/vault -run TestTaskFileFormat`.
- `make build-all` — cross-compiles Linux amd64/arm64/armv7 into `dist/`; run it before `make checksums` (checksums only matches `dist/task-cli-*`).
- `make run` runs from source; use it only with a throwaway vault (`TASK_CLI_VAULT=/tmp/v`).
- `make install-skill` — installs/updates `skill/task-cli.md` into `~/.agents/skills/task-cli/SKILL.md` (override with `SKILLDIR`).
- No CI, lint, or formatter config exists; `go test ./...` is the only configured verification.
- `go.mod` requires Go 1.26.8.

## Architecture

- `main.go` — global `--version` flag, usage text (`printUsage`), dispatch.
- `internal/config/config.go` — loads `config.yaml` (`$TASK_CLI_CONFIG` or `os.UserConfigDir()/task-cli/config.yaml`); supports `backend` (`vault` default | `pocketbase`), `vault` (default `~/.task-cli-vault`, with `~`/`$VAR` expansion), and `pocketbase` (`url`, `token`, `description_max` default `50000`), plus env overrides (`TASK_CLI_BACKEND`, `TASK_CLI_PB_URL`, `TASK_CLI_PB_TOKEN`, `TASK_CLI_PB_DESCRIPTION_MAX`); unknown keys are errors.
- `internal/store/` — domain types (`Task`, `Project`, `Status`, `Priority`), sentinel errors, Markdown render/parse helpers, and the `Store` interface implemented by all backends.
- `internal/vault/vault.go` — local Markdown vault implementation of `store.Store`: projects, tasks, frontmatter parsing/writing, IDs, slugs, atomic writes.
- `internal/pocketbase/pocketbase.go` — PocketBase v0.23+ REST API implementation of `store.Store` (stdlib `net/http`, Bearer token auth, lazy collection auto-setup for `projects`/`tasks`, unique integer `seq` field with retry on conflict).
- `internal/cmd/` — hierarchical command routing via `NewRootCommand` in `router.go`; `task.go`, `project.go` and `config.go` contain handlers; `context.go` resolves global flags and selects the storage backend (`--vault` / `TASK_CLI_VAULT` force local vault); `editor.go` has `openInEditor` (shared by `task edit` and `config`).
- `task-cli config` opens `config.yaml` in `$EDITOR` (template created if missing), validates it with `config.Load` afterwards, and — like `version`/`help` — is skipped by `ResolveContext`, so it works with a broken config.
- Adding a command requires a handler `func(*cmd.Context, []string) error`, registration in `NewRootCommand` (`internal/cmd/router.go`), and updates to `README.md`, `main.go:printUsage`, and `skill/task-cli.md` (these are separate and drift easily).

## Vault format

- Layout: `<vault>/[<project>/]<id>-<slug>.md`; tasks without project live in the vault root. Only one folder level is scanned.
- **Project name = folder name** (any folder in the vault root not starting with `.`; spaces/accents allowed; `/`, `\` and control chars rejected by `validateName`), and each project has a unique 5-letter **code** (`[A-Z]{5}`, validated by `store.ParseProjectCode` and saved uppercase). Projects are matched case-insensitively by name or code. `project add <code> <name> [desc]` creates `<project>/.project.yaml` holding `code` and an optional `description` (written via `yaml.Node`, so comments/unknown keys survive; empty description removes the key). `project update --name` renames the folder (tasks move with it); `--code` (`-c`) updates the code.
- Task file: YAML frontmatter (`status`, `priority`, `created`, `updated`), then `# Title`, then the description. Unknown frontmatter keys are preserved on rewrite (`taskMeta.Extra`).
- IDs are global: next ID = `max(next_id, highest ID in file names + 1)`. Two files with the same ID make lookups of that ID fail with a "duplicate task ID" error.
- YAML side files (`.task-cli.yaml`, `.project.yaml`) go through `internal/vault/yamlfile.go` (`decodeYAMLFile`, `editYAMLFile`).
- Per-vault settings: `<vault>/.task-cli.yaml` (`internal/vault/settings.go`). Holds `next_id`, reserved (written) before the task file is created. It is edited through `yaml.Node` so comments and unknown keys survive; unknown keys are ignored on read (forward compatibility). Vault-level options go here; user/machine options (like the vault path) go in `config.yaml`.
- Saving a task rewrites it to its canonical path, so title changes rename the file and project changes move it.
- Writes are atomic (temp file + rename in the same folder).

## CLI gotchas

- Global `-F/--format` is transversal and can appear anywhere. `--vault <dir>` (hidden) and `TASK_CLI_VAULT` override the configured vault; always use a temp vault when manually exercising commands.
- Each command parses its own `flag.FlagSet`. `splitFlagsAndPosArgs` lets flags appear before or after positionals, but every value-taking flag must be listed in that command's `valueFlags` map or its value becomes a positional argument.
- `-p/--proj/--project` accepts a project **name or code** (`add`, `update`, `list`). `update -p none` moves the task back to the vault root.
- Statuses are `pending`, `in-progress`, `done` (there is no aborted/cancelled status — cancelled tasks are deleted); priorities are `low`, `medium`, `high`, `urgent`. `list` defaults to pending; `-a/--all/all` shows all statuses.
- `delete` is a permanent hard delete: it removes the task's `.md` file from the vault (or sends `DELETE` to PocketBase). In the vault, `.task-cli.yaml`'s `next_id` keeps IDs from being reused.
- `task edit` opens the task's `.md` file itself in `$EDITOR`/`$VISUAL` (default `nano`), then re-saves it through the vault (validates it, bumps `updated`, renames on title change).
- There are no flat top-level aliases (`add`, `done`, `lp`…); only hierarchical routes and their per-node aliases.
- CSV list commands print no header at all when there are zero rows. Task list rows use `cleanOneLine` for title; keep newline/tab stripping when adding fields, and update the header when adding a column. CSV `task list` omits `priority` and uses unpadded IDs (with `title` always quoted), `project list` outputs `code,name` (with `-d` adding `description`, quoting non-empty descriptions while `-` stays unquoted), while `-F table` keeps `PRIORITY` and 4-digit zero-padded IDs.

## Tests

- `cmd` tests call handlers directly; use `setupTestContext(t)` (`helpers_test.go`) for a temp vault and `captureStdout` for output.
- `vault` tests override the package-level `now` for deterministic timestamps.
- Tests assert exact output strings, so message changes can break tests.

## Release notes

- `install.sh` prefers a local `dist/task-cli-<os>-<arch>`, `dist/task-cli`, or `./task-cli`; otherwise it downloads the release asset `task-cli-<os>-<arch>` from `GITHUB_REPO="seu-usuario/task-cli"`, which is still a placeholder.
