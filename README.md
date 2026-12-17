# Task CLI

Single-binary task manager written in Go. Tasks are plain Markdown files inside a
**vault** folder: each subfolder is a project, each `.md` file is a task. No
database, no server — the vault can be versioned with git, synced, or opened in
Obsidian/any editor.

## Vault layout

```
~/.task-cli-vault/
  .task-cli.yaml                   # vault settings (next_id), created automatically
  0004-tarefa-avulsa.md            # task without project (vault root)
  Task CLI/                        # project folder (folder name = project name)
    .project.yaml                  # project settings: code (5 letters, uppercase) + optional description
    0003-ajustar-filtro.md         # task: <id>-<slug>.md
    0007-novo-design.md
```

Task file:

```markdown
---
type: task               # task | memory
status: pending          # pending | in-progress | done
priority: high           # low | medium | high | urgent
recall: 0                # present for memory records (or tasks with recall > 0)
created: 2026-11-25T10:00:00-03:00
updated: 2026-11-25T10:00:00-03:00
---
# Ajustar filtro

Free-form Markdown description.
```

- **IDs** are global across the vault and never reused: a new task gets
  `max(next_id in .task-cli.yaml, highest ID on disk + 1)`. Commands refer to tasks
  by number (`task done 3`).
- The file name follows the title and project: changing the title renames the file,
  moving the task to another project moves the file.
- Files can be edited by hand. Unknown frontmatter keys (e.g. `tags`) are kept when
  the CLI rewrites a file. Files that do not match `<id>-*.md` are ignored.
- **Projects**: folder name = project name (spaces and accents allowed), and each
  project has a unique **code** of exactly 5 letters (`A-Z`, saved in uppercase) stored in
  `.project.yaml`. Commands accept either project name or code (case-insensitive, e.g.
  `-p "task cli"` or `-p TSKCL`).
- `project add` creates the folder plus `.project.yaml`, which holds `code` and an optional
  `description`. A folder created by hand is a project too (no `.project.yaml`
  needed; its code shows as `-` until set via `project update --code`). Hidden folders
  (starting with `.`) are ignored.

## Configuration

`~/.config/task-cli/config.yaml` (`$XDG_CONFIG_HOME/task-cli/config.yaml`; on
macOS/Windows, the OS user config dir). The file is optional.

```yaml
backend: vault               # "vault" (default) | "pocketbase"
vault: ~/.task-cli-vault     # ~, $VARS and paths relative to the config file work

# Used when backend is "pocketbase":
pocketbase:
  url: http://127.0.0.1:8090
  token: $TASK_CLI_PB_TOKEN  # superuser token (auto-creates collections on first use)
  description_max: 50000     # max characters for task descriptions (default: 50000; PocketBase default is 5000)
```

`task-cli config` opens this file in `$EDITOR` (then `$VISUAL`, default `nano`),
creating it from a commented template if it does not exist, and validates it when
the editor closes. It never opens the storage backend, so it works even with a broken config.

Per-vault settings live in `<vault>/.task-cli.yaml`, which travels with the vault.
Today it only holds `next_id` (the ID counter); the CLI updates that key and keeps
comments and other keys intact.

### PocketBase backend

When `backend: pocketbase` is configured (PocketBase v0.23+):

- Authentication uses a token (`pocketbase.token` or `TASK_CLI_PB_TOKEN`). Using a
  superuser impersonation token allows **lazy auto-setup**: on the first request that
  hits missing collections, `task-cli` automatically creates the `projects` and `tasks`
  collections (with a unique integer `seq` field, `description` max length set from
  `pocketbase.description_max` — default `50000`, `type` select `task`/`memory`, and
  integer `recall` field on `tasks`).
- **Task description max length**: configurable via `pocketbase.description_max` or
  `TASK_CLI_PB_DESCRIPTION_MAX` (default `50000`). On existing `tasks` collections that
  still have a lower limit (such as PocketBase's 5000 default), saving a longer
  description within `description_max` automatically updates `tasks.description`'s `max`
  constraint via the PocketBase API (requires a superuser token; otherwise adjust `Max
  length` manually in the PocketBase Admin UI).
- **Existing PocketBase collections**:
  - If your `projects` collection was created before `code` was added, add a `code` field
    manually in the PocketBase Admin UI (Text, required, min `5`, max `5`, pattern
    `^[A-Z]{5}$`, plus a unique index on `code COLLATE NOCASE`).
  - If your `tasks` collection was created before `type` and `recall` were added, add two
    fields manually in the PocketBase Admin UI: `type` (Select, single value: `task`,
    `memory`) and `recall` (Number, integer only, min `0`). Records with an empty `type`
    are treated as `task` with `recall = 0`.
- `task delete <id>` permanently removes the task record from the `tasks` collection.
- `task edit <id>` renders the task to a temporary Markdown file, opens it in `$EDITOR`,
  and saves changes back to PocketBase.

Overrides (mainly for tests and scripting): `TASK_CLI_CONFIG=<file>` selects another
config file; `TASK_CLI_BACKEND=vault|pocketbase`, `TASK_CLI_PB_URL`, `TASK_CLI_PB_TOKEN`,
and `TASK_CLI_PB_DESCRIPTION_MAX` override backend settings; `TASK_CLI_VAULT=<dir>` or the
hidden global flag `--vault <dir>` force the local vault backend directly.

## Commands

```bash
# Projects
task-cli project add TSKCL "Task CLI" "Optional description"  # alias: create; code = 5 letters (saved uppercase)
task-cli project list [-d] [-n]                               # alias: ls; columns: code, name [, description]
task-cli project view TSKCL                                   # alias: show (accepts name or code)
task-cli project update TSKCL --code NEWCD                    # updates project code (-c/--code)
task-cli project update "Task CLI" --name "New name"          # renames the folder (tasks move with it)
task-cli project update "Task CLI" --desc "New description"   # --desc "" clears it

# Tasks
task-cli task add "Title" "Description"                       # vault root (default: type=task)
task-cli task add -p "Task CLI" --priority high -T memory "Title"
task-cli task list                                            # pending tasks (type=task by default)
task-cli task list -a | --done | in-progress                  # status filters
task-cli task list -T all | -T memory                         # type filters (task, memory, all)
task-cli task list -p "Task CLI" -t -n                        # project filter, date column, no header
task-cli task view 3 [-t]                                     # alias: show, get (increments recall for memories)
task-cli task update 3 "New title" "New description"          # alias: mod
task-cli task update 3 -p Other | -p none --priority urgent -T memory
task-cli task edit 3                                          # open the .md in $EDITOR (default nano)
task-cli task status 3 [in-progress]                          # show or set status
task-cli task start 3 | done 3 | pending 3                    # status shortcuts
task-cli task prio 3 urgent
task-cli task delete 3                                        # permanently delete the task

# Memories (aliases: mem, m)
task-cli memory add "Title" "Description"                     # creates record with type=memory
task-cli memory add -p "Task CLI" --priority high "Title"
task-cli memory list [-p "Task CLI"] [-s <status>] [-t] [-n]  # all statuses by default; alias: ls
task-cli memory view 3 [-t]                                   # increments recall counter; alias: show, get
task-cli memory update 3 [-p <project|none>] [-T <type>] [title] [description]
task-cli memory edit 3                                        # open the .md in $EDITOR
task-cli memory delete 3                                      # permanently delete the memory
```

Global flags: `-F/--format csv|table` (anywhere in the command line), `-h/--help`,
`-v/--version`. `task-cli help <command>` shows help for a subcommand.

## Rules

- There is no aborted/cancelled status: a task that is stopped or cancelled is deleted.
- `delete` permanently removes the task (deletes the `.md` file in the vault, or the
  record in PocketBase).
- `recall` is an automatic read counter that increments only on `view` (`task view` /
  `memory view`) and only for records with `type: memory`. In the local vault,
  incrementing `recall` leaves `updated` unchanged. Converting a record between
  `memory` and `task` preserves its existing `recall` count.
- `list` output is CSV with a header by default (`-n` hides it; `title` in `task list` /
  `memory list` and non-empty `description` in `project list -d` are always quoted).
  Nothing is printed when there are no rows.

```
# task list columns (csv):      id, project, status, title [, created_at]
# task list columns (table):    ID  PROJECT  TYPE  STATUS  PRIORITY  TITLE  [CREATED_AT]
# memory list columns (csv):    id, project, recall, title [, created_at]
# memory list columns (table):  ID  PROJECT  RECALL  TITLE  [CREATED_AT]
# project list columns:         code, name [, description]
```

## Build & test

```bash
make build        # static binary (CGO_ENABLED=0) at dist/task-cli
make install      # installs to ~/.local/bin
make test         # go test ./...
```
