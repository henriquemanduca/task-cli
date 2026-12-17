---
name: task-cli
description: >-
  Manage tasks and projects with the `task-cli` binary (single-binary Go CLI that
  stores tasks as Markdown files in a vault folder). Use when the user asks to add,
  list, view, update, prioritize, start, complete, or delete tasks, or to
  manage projects — e.g. "add a task", "list my pending tasks", "mark task 3 done",
  "move this to the Backlog project".
---

# task-cli

Single-binary CLI task manager written in Go. Use the installed `task-cli`
binary, or `./dist/task-cli` from a source checkout (`make build`).

## Storage (vault)

- Tasks are Markdown files in a vault folder (default `~/.task-cli-vault`).
- Each subfolder is a project; **the project name is the folder name** (spaces allowed),
  and each project has a unique 5-letter **code** (`A-Z`, saved uppercase) in `.project.yaml`.
  Commands match projects by name or code (case-insensitive); tasks without a
  project live in the vault root.
- Task file name: `<id>-<slug>.md` (e.g. `Task CLI/0003-ajustar-filtro.md`). IDs are
  global across the vault and never reused (counter `next_id` in `<vault>/.task-cli.yaml`).
- Task file content: YAML frontmatter (`type`, `status`, `priority`, optional `recall`, `created`,
  `updated`), then `# Title`, then the
  description in Markdown.
- `<project>/.project.yaml` holds `code` (5 letters, uppercase) and an optional `description`
  (created by `project add`).
- Config: `~/.config/task-cli/config.yaml` supports `backend: vault` (default, with `vault: <path>`)
  or `backend: pocketbase` (with `pocketbase.url`, `pocketbase.token`, and optional
  `pocketbase.description_max` — default `50000`, or env vars `TASK_CLI_BACKEND`,
  `TASK_CLI_PB_URL`, `TASK_CLI_PB_TOKEN`, `TASK_CLI_PB_DESCRIPTION_MAX`; lazy auto-setup
  creates `projects` (with unique 5-letter `code`) and `tasks` collections with `seq`,
  `description` max length, `type`, and `recall` fields on first use, and lazily raises
  `tasks.description` max on existing collections when needed; existing PocketBase
  collections need `projects.code` (text, min/max 5, `^[A-Z]{5}$`, unique) and
  `tasks.type`/`tasks.recall` added manually). `task-cli config`
  opens it in `$EDITOR` (interactive — don't run it as an agent; edit the file directly).
- For tests/demos, use a throwaway vault: `TASK_CLI_VAULT=/tmp/v task-cli ...`
  or `task-cli --vault /tmp/v ...`.
- Reading a task file directly is fine; to change tasks prefer the CLI (it keeps
  file names and `updated` consistent).

## Projects

```bash
task-cli project add PRDBL "Product Backlog" "Main project backlog"   # alias: create; code = 5 letters (saved uppercase); description optional
task-cli project list            # alias: ls; CSV: code,name
task-cli project list -d -n      # + description, no header
task-cli project view PRDBL      # alias: show (accepts name or code)
task-cli project update PRDBL --code BKLGG                      # updates project code (-c/--code)
task-cli project update "Product Backlog" --name "Backlog"      # renames the folder; aliases: edit, mod
task-cli project update Backlog --desc "New description"        # --desc "" clears it
```

## Tasks

Types: `task` (default), `memory`. `recall` is an automatic read counter incremented only on `view` for `type=memory` records (preserving `updated` in the local vault; switching `memory` <-> `task` preserves the existing `recall` value).
Statuses: `pending`, `in-progress`, `done`. There is no aborted/cancelled status — to cancel or stop a task, delete it (`task delete` permanently removes it).
Priorities: `low`, `medium`, `high`, `urgent`.

```bash
task-cli task add "Standalone Task" "Description"         # aliases: create, new
task-cli task add -p Backlog --priority high -T task "Project Task"

task-cli task list              # pending tasks (type=task default), CSV with header; alias: ls
task-cli task list -a           # all statuses
task-cli task list -T all       # all types (task + memory); -T memory for memories only
task-cli task list --done       # only done
task-cli task list in-progress  # positional status filter (or -s/--status)
task-cli task list -p Backlog   # filter by project name
task-cli task list -n -t        # no header, with created_at column

task-cli task view 1            # details + file path (aliases: show, get); -t for timestamps; increments recall for memory
task-cli task update 1 "New title" "New description"   # alias: mod
task-cli task update 1 -p Other     # move to project "Other" (moves the file)
task-cli task update 1 -p none      # move back to the vault root
task-cli task update 1 --priority urgent
task-cli task update 1 -T memory    # change type (task | memory); preserves recall
task-cli task edit 1            # open the task's .md in $EDITOR (default nano)
task-cli task prio 1 high       # aliases: priority, set-prio, set-priority
task-cli task status 1          # show status
task-cli task status 1 in-progress
task-cli task start 1           # set-in-progress
task-cli task done 1            # set-done
task-cli task pending 1         # set-pending
task-cli task delete 1          # permanently delete task (aliases: del, rm, remove)
```

## Memories

Dedicated command group for `type=memory` records (`memory`, aliases: `mem`, `m`):

```bash
task-cli memory add "Architecture Decision" "Details..."   # aliases: create, new; supports -p, --priority
task-cli memory list            # all statuses by default, CSV with recall; alias: ls
task-cli memory list -p Backlog # filter by project; also supports -s/--status, --done, -t, -n, -F
task-cli memory view 2          # displays details and increments recall (aliases: show, get)
task-cli memory update 2 [-p <proj|none>] [--priority <prio>] [-T <type>] [title] [description]
task-cli memory edit 2          # open the .md in $EDITOR
task-cli memory delete 2        # permanently delete record (aliases: del, rm, remove)
```

## Task descriptions (project memory)

Every task description must be **complete and self-contained**, serving as long-term **project memory** of why the task existed, what was decided, and what was actually built or changed. Avoid vague one-liners whenever concrete context is available.

- **Use structured Markdown** (short sections, bullet lists, file/symbol references). Multiline descriptions can be passed directly in a quoted bash string to `task add` or `task update`.
- **When creating a pending / in-progress task**, include:
  - **Context & goal**: what problem it solves and why it matters.
  - **Scope & requirements**: concrete details, constraints, relevant files/components, and acceptance criteria.
- **When recording or completing (`done`) a task**, update the description so it documents:
  - **What was done**: concrete summary of the implementation and behavior changes.
  - **Affected areas**: key files, packages, schemas, or commands created/modified/removed.
  - **Decisions & trade-offs**: important technical choices, breaking changes, or manual migration steps (e.g. PocketBase schema adjustments).
  - **Verification**: tests, builds, or checks run to validate the change.

## CSV output & scripting

`task list` and `project list` emit comma-separated values (RFC 4180) with a header
row (`-n` suppresses it; `title` in `task list` and non-empty `description` in
`project list -d` are always quoted, and empty values use `-`). Nothing is printed
when there are zero rows.

```
# task list columns (csv):        id, project, status, title [, created_at]
# task list columns (-F table):   ID  PROJECT  TYPE  STATUS  PRIORITY  TITLE  [CREATED_AT]
# memory list columns (csv):      id, project, recall, title [, created_at]
# memory list columns (-F table): ID  PROJECT  RECALL  TITLE  [CREATED_AT]
# project list columns:           code, name [, description]
```

```bash
task-cli task list -a -n | cut -d, -f3 | sort | uniq -c                # count by status
task-cli task list -a -n -p Backlog | awk -F',' '$3=="in-progress"'    # filter rows
```

## Gotchas

- Commands are hierarchical (`task ...`, `project ...`); there are no flat
  top-level shortcuts like `task-cli add`.
- `task list` with no arguments shows **pending** tasks only; use `-a` for everything.
- `-p` takes a project **name or code** (case-insensitive; quote names with spaces), never a number.
- Flags can appear before or after positional arguments.
- Version/help: `task-cli --version`, `task-cli --help`, `task-cli help task add`.
