package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"task-cli/internal/pocketbase"
	"task-cli/internal/store"
)

func TestResolveContextPocketBaseBackend(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	content := "backend: pocketbase\npocketbase:\n  url: http://127.0.0.1:8090\n  token: super-secret\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TASK_CLI_CONFIG", cfgPath)
	t.Setenv("TASK_CLI_VAULT", "")
	t.Setenv("TASK_CLI_BACKEND", "")
	t.Setenv("TASK_CLI_PB_URL", "")
	t.Setenv("TASK_CLI_PB_TOKEN", "")

	ctx, rem, err := ResolveContext([]string{"task", "list"})
	if err != nil {
		t.Fatalf("ResolveContext: %v", err)
	}
	if _, ok := ctx.Store.(*pocketbase.Store); !ok {
		t.Fatalf("expected *pocketbase.Store, got %T", ctx.Store)
	}
	if len(rem) != 2 || rem[0] != "task" || rem[1] != "list" {
		t.Fatalf("unexpected remaining args: %v", rem)
	}

	// Explicit --vault flag overrides pocketbase backend.
	overrideDir := filepath.Join(dir, "override-vault")
	ctxVault, _, err := ResolveContext([]string{"--vault", overrideDir, "task", "list"})
	if err != nil {
		t.Fatalf("ResolveContext --vault override: %v", err)
	}
	if ctxVault.VaultPath != overrideDir {
		t.Fatalf("expected VaultPath %q, got %q", overrideDir, ctxVault.VaultPath)
	}
}

func TestConfigEditPocketBaseOutput(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	t.Setenv("TASK_CLI_CONFIG", cfgPath)
	t.Setenv("TASK_CLI_BACKEND", "")
	t.Setenv("TASK_CLI_PB_URL", "")
	t.Setenv("TASK_CLI_PB_TOKEN", "")
	t.Setenv("HOME", dir)

	fakeEditor(t, `cat > "$1" <<'EOF'
backend: pocketbase
pocketbase:
  url: https://pb.example.com
  token: my-secret-token
EOF`)

	out, err := captureStdout(func() error { return ConfigEdit(&Context{}, nil) })
	if err != nil {
		t.Fatalf("ConfigEdit: %v", err)
	}
	if !strings.Contains(out, "Backend: pocketbase (https://pb.example.com)") {
		t.Errorf("expected pocketbase backend output, got %q", out)
	}
	if strings.Contains(out, "my-secret-token") {
		t.Errorf("output must not leak token, got %q", out)
	}
}

// memoryStore is a minimal remote-style store (Path == "") for testing TaskEdit.
type memoryStore struct {
	store.Store
	task *store.Task
}

func (m *memoryStore) GetTask(id int64) (*store.Task, error) {
	if m.task == nil || m.task.ID != id {
		return nil, store.ErrTaskNotFound
	}
	cp := *m.task
	return &cp, nil
}

func (m *memoryStore) UpdateTask(id int64, fn func(t *store.Task) error) (*store.Task, error) {
	if m.task == nil || m.task.ID != id {
		return nil, store.ErrTaskNotFound
	}
	cp := *m.task
	if err := fn(&cp); err != nil {
		return nil, err
	}
	m.task = &cp
	return &cp, nil
}

func TestTaskEditRemoteStore(t *testing.T) {
	ms := &memoryStore{
		task: &store.Task{
			ID:          7,
			Title:       "Original Title",
			Description: "Original body",
			Status:      store.StatusPending,
			Priority:    store.PriorityMedium,
		},
	}
	ctx := &Context{Store: ms}

	// No changes made.
	fakeEditor(t, `true`)
	out, err := captureStdout(func() error { return TaskEdit(ctx, []string{"7"}) })
	if err != nil || out != "No changes made.\n" {
		t.Fatalf("no changes: out=%q err=%v", out, err)
	}

	// Edit type, title, priority, recall, and description via temp Markdown file.
	fakeEditor(t, `cat > "$1" <<'EOF'
---
type: memory
status: in-progress
priority: urgent
recall: 3
---
# Updated Title

New description line
EOF`)
	out, err = captureStdout(func() error { return TaskEdit(ctx, []string{"7"}) })
	if err != nil || !strings.Contains(out, "Task 7 updated successfully") {
		t.Fatalf("edit: out=%q err=%v", out, err)
	}
	if ms.task.Title != "Updated Title" || ms.task.Description != "New description line" ||
		ms.task.Type != store.TypeMemory || ms.task.Recall != 3 ||
		ms.task.Status != store.StatusInProgress || ms.task.Priority != store.PriorityUrgent {
		t.Fatalf("unexpected updated task: %+v", ms.task)
	}
}
