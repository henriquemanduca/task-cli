package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskAdd(t *testing.T) {
	ctx := setupTestContext(t)
	_ = ProjectAdd(ctx, []string{"PRJAA", "PROJ", "My Project"})

	if err := TaskAdd(ctx, []string{}); err == nil {
		t.Fatal("expected error without title")
	}
	if err := TaskAdd(ctx, []string{"-f", "X", "Title"}); err == nil {
		t.Fatal("expected error for unknown flag -f")
	}

	out, err := captureStdout(func() error {
		return TaskAdd(ctx, []string{"-p", "prjaa", "Buy groceries", "Milk, eggs, bread"})
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "Task created successfully (ID: 1) in project 'PROJ'") {
		t.Errorf("unexpected output: %q", out)
	}
	if _, err := os.Stat(filepath.Join(ctx.VaultPath, "PROJ", "0001-buy-groceries.md")); err != nil {
		t.Fatalf("expected task file in project folder: %v", err)
	}

	// Flag after positionals, no project → vault root.
	if err := TaskAdd(ctx, []string{"Standalone", "desc", "--priority", "urgent"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	task, err := ctx.Store.GetTask(2)
	if err != nil {
		t.Fatal(err)
	}
	if task.ProjectName != "" || task.Priority != "urgent" || task.Description != "desc" {
		t.Errorf("unexpected task: %+v", task)
	}
	if filepath.Dir(task.Path) != ctx.VaultPath {
		t.Errorf("expected task in vault root, got %s", task.Path)
	}

	if err := TaskAdd(ctx, []string{"-p", "NOPE", "x"}); err == nil || !strings.Contains(err.Error(), "project 'NOPE' not found") {
		t.Fatalf("expected project not found, got %v", err)
	}
	if err := TaskAdd(ctx, []string{"--priority", "critical", "x"}); err == nil || !strings.Contains(err.Error(), "invalid priority") {
		t.Fatalf("expected invalid priority, got %v", err)
	}
}

func TestTaskList(t *testing.T) {
	ctx := setupTestContext(t)
	_ = ProjectAdd(ctx, []string{"BETAA", "BETA", "Beta"})
	_ = ProjectAdd(ctx, []string{"ALPHA", "ALPHA", "Alpha"})
	_ = TaskAdd(ctx, []string{"-p", "BETA", "Beta task"})   // 1
	_ = TaskAdd(ctx, []string{"-p", "ALPHA", "Alpha task"}) // 2
	_ = TaskAdd(ctx, []string{"Root task"})                 // 3
	_ = TaskAdd(ctx, []string{"-p", "ALPHA", "Done task"})  // 4
	_ = TaskSetDone(ctx, []string{"4"})
	_ = TaskDelete(ctx, []string{"3"})

	out, err := captureStdout(func() error { return TaskList(ctx, nil) })
	if err != nil {
		t.Fatal(err)
	}
	want := "id,project,status,title\n" +
		"2,ALPHA,pending,\"Alpha task\"\n" +
		"1,BETA,pending,\"Beta task\"\n"
	if out != want {
		t.Errorf("default list:\n%q\nwant:\n%q", out, want)
	}

	out, _ = captureStdout(func() error { return TaskList(ctx, []string{"--done", "-n"}) })
	if out != "4,ALPHA,done,\"Done task\"\n" {
		t.Errorf("done list: %q", out)
	}

	out, _ = captureStdout(func() error { return TaskList(ctx, []string{"-a", "-p", "alpha", "-n"}) })
	if strings.Count(out, "\n") != 2 || strings.Contains(out, "BETA") {
		t.Errorf("project filter: %q", out)
	}

	out, _ = captureStdout(func() error { return TaskList(ctx, []string{"-a", "-p", "betaa", "-n"}) })
	if out != "1,BETA,pending,\"Beta task\"\n" {
		t.Errorf("project filter by code: %q", out)
	}

	out, _ = captureStdout(func() error { return TaskList(ctx, []string{"in-progress"}) })
	if out != "" {
		t.Errorf("expected no output (not even header) for empty result, got %q", out)
	}

	if err := TaskList(ctx, []string{"deleted"}); err == nil {
		t.Fatal("expected error listing 'deleted' status")
	}
}

func TestTaskViewUpdateAndMove(t *testing.T) {
	ctx := setupTestContext(t)
	_ = ProjectAdd(ctx, []string{"PRJAA", "A", "Project A"})
	_ = ProjectAdd(ctx, []string{"PRJBB", "B", "Project B"})
	_ = TaskAdd(ctx, []string{"-p", "A", "Original title", "Original desc"})

	out, err := captureStdout(func() error { return TaskView(ctx, []string{"1", "-t"}) })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Task: 0001", "Project: A", "Title: Original title", "Status: pending", "Created At:", "File: ", "Original desc"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in view:\n%s", want, out)
		}
	}

	if err := TaskUpdate(ctx, []string{"1", "-p", "prjbb", "--priority", "high", "New title"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	task, _ := ctx.Store.GetTask(1)
	if task.Title != "New title" || task.Description != "Original desc" || task.ProjectName != "B" || task.Priority != "high" {
		t.Errorf("unexpected task after update: %+v", task)
	}
	if task.Path != filepath.Join(ctx.VaultPath, "B", "0001-new-title.md") {
		t.Errorf("unexpected path after move/rename: %s", task.Path)
	}
	if _, err := os.Stat(filepath.Join(ctx.VaultPath, "A", "0001-original-title.md")); !os.IsNotExist(err) {
		t.Errorf("expected old file to be removed, stat err = %v", err)
	}

	if err := TaskUpdate(ctx, []string{"1", "-p", "none"}); err != nil {
		t.Fatal(err)
	}
	task, _ = ctx.Store.GetTask(1)
	if task.ProjectName != "" || filepath.Dir(task.Path) != ctx.VaultPath {
		t.Errorf("expected task detached to vault root: %+v", task)
	}

	if err := TaskUpdate(ctx, []string{"1", "-p", "NOPE"}); err == nil || !strings.Contains(err.Error(), "project 'NOPE' not found") {
		t.Fatalf("expected project not found, got %v", err)
	}
	if err := TaskUpdate(ctx, []string{"99", "x"}); err == nil || !strings.Contains(err.Error(), "task with ID 99 not found") {
		t.Fatalf("expected not found, got %v", err)
	}
	if err := TaskView(ctx, []string{"abc"}); err == nil || !strings.Contains(err.Error(), "invalid task ID") {
		t.Fatalf("expected invalid ID, got %v", err)
	}
}

func TestTaskStatus(t *testing.T) {
	ctx := setupTestContext(t)
	_ = TaskAdd(ctx, []string{"Status task"})

	out, _ := captureStdout(func() error { return TaskStatus(ctx, []string{"1"}) })
	if out != "Task 0001 status: pending\n" {
		t.Errorf("query: %q", out)
	}

	// Reversed argument order and status synonyms.
	if err := TaskStatus(ctx, []string{"doing", "1"}); err != nil {
		t.Fatal(err)
	}
	if task, _ := ctx.Store.GetTask(1); task.Status != "in-progress" {
		t.Errorf("expected in-progress, got %s", task.Status)
	}

	if err := TaskStatus(ctx, []string{"1", "deleted"}); err == nil {
		t.Fatal("expected error setting status deleted")
	}

	for _, st := range []string{"aborted", "abort", "cancel"} {
		if err := TaskStatus(ctx, []string{"1", st}); err == nil || !strings.Contains(err.Error(), "invalid status") {
			t.Errorf("expected invalid status error for %q, got %v", st, err)
		}
	}
	out, _ = captureStdout(func() error { return TaskStatus(ctx, []string{"1"}) })
	if out != "Task 0001 status: in-progress\n" {
		t.Errorf("query status: %q", out)
	}
}

func TestTaskDelete(t *testing.T) {
	ctx := setupTestContext(t)
	_ = TaskAdd(ctx, []string{"Keep"})      // 1
	_ = TaskAdd(ctx, []string{"To delete"}) // 2

	out, err := captureStdout(func() error { return TaskDelete(ctx, []string{"2"}) })
	if err != nil {
		t.Fatalf("unexpected error deleting task: %v", err)
	}
	if out != "Task 2 deleted successfully\n" {
		t.Errorf("unexpected delete output: %q", out)
	}

	for _, run := range []func() error{
		func() error { return TaskUpdate(ctx, []string{"2", "x"}) },
		func() error { return TaskSetPriority(ctx, []string{"2", "low"}) },
		func() error { return TaskSetPending(ctx, []string{"2"}) },
		func() error { return TaskSetDone(ctx, []string{"2"}) },
		func() error { return TaskEdit(ctx, []string{"2"}) },
		func() error { return TaskView(ctx, []string{"2"}) },
		func() error { return TaskDelete(ctx, []string{"2"}) },
	} {
		if err := run(); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Errorf("expected not found error for deleted task, got %v", err)
		}
	}

	// Stored next_id keeps ID 2 from being reused in the vault.
	_ = TaskAdd(ctx, []string{"Next"})
	if _, err := ctx.Store.GetTask(3); err != nil {
		t.Errorf("expected new task to get ID 3: %v", err)
	}
}

func TestTaskEditOpensFile(t *testing.T) {
	ctx := setupTestContext(t)
	_ = TaskAdd(ctx, []string{"Edit me", "old body"})

	// Fake editor: rewrite the title heading and body of the file it receives.
	script := filepath.Join(t.TempDir(), "editor.sh")
	content := "#!/bin/sh\nsed -i 's/^# Edit me$/# Edited title/; s/^old body$/new body/' \"$1\"\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", script)

	out, err := captureStdout(func() error { return TaskEdit(ctx, []string{"1"}) })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "Task 1 updated successfully") {
		t.Errorf("unexpected output: %q", out)
	}
	task, _ := ctx.Store.GetTask(1)
	if task.Title != "Edited title" || task.Description != "new body" {
		t.Errorf("unexpected task after edit: %+v", task)
	}
	if filepath.Base(task.Path) != "0001-edited-title.md" {
		t.Errorf("expected file renamed after title change, got %s", task.Path)
	}

	// Editor that changes nothing.
	t.Setenv("EDITOR", "true")
	out, _ = captureStdout(func() error { return TaskEdit(ctx, []string{"1"}) })
	if !strings.Contains(out, "No changes made.") {
		t.Errorf("expected no changes, got %q", out)
	}
}

func TestMemoryCommandsTypeAndRecall(t *testing.T) {
	ctx := setupTestContext(t)
	_ = ProjectAdd(ctx, []string{"PRJAA", "PROJ", "My Project"})

	// Create a regular task and two memories (via memory add and task add --type memory).
	_ = TaskAdd(ctx, []string{"-p", "PROJ", "Regular task", "Task body"}) // 1

	out, err := captureStdout(func() error {
		return MemoryAdd(ctx, []string{"-p", "PROJ", "Arch decision", "Use Markdown"})
	})
	if err != nil {
		t.Fatalf("MemoryAdd: %v", err)
	}
	if out != "Memory created successfully (ID: 2) in project 'PROJ'\n" {
		t.Errorf("unexpected MemoryAdd output: %q", out)
	}

	out, err = captureStdout(func() error {
		return TaskAdd(ctx, []string{"-T", "memory", "Root memory", "Standalone note"})
	})
	if err != nil {
		t.Fatalf("TaskAdd -T memory: %v", err)
	}
	if out != "Memory created successfully (ID: 3)\n" {
		t.Errorf("unexpected TaskAdd -T memory output: %q", out)
	}

	// Mark memory 3 as done so we verify memory list shows all statuses by default.
	_ = TaskSetDone(ctx, []string{"3"})

	// Invalid type rejected on add, list, update.
	if err := TaskAdd(ctx, []string{"--type", "note", "Bad"}); err == nil || !strings.Contains(err.Error(), "invalid type") {
		t.Errorf("expected invalid type on add, got %v", err)
	}
	if err := TaskList(ctx, []string{"-T", "note"}); err == nil || !strings.Contains(err.Error(), "invalid type") {
		t.Errorf("expected invalid type on list, got %v", err)
	}
	if err := TaskUpdate(ctx, []string{"1", "--type", "note"}); err == nil || !strings.Contains(err.Error(), "invalid type") {
		t.Errorf("expected invalid type on update, got %v", err)
	}

	// task list defaults to type=task only, CSV columns unchanged.
	out, err = captureStdout(func() error { return TaskList(ctx, nil) })
	if err != nil {
		t.Fatal(err)
	}
	wantTaskCSV := "id,project,status,title\n1,PROJ,pending,\"Regular task\"\n"
	if out != wantTaskCSV {
		t.Errorf("task list default CSV:\n%q\nwant:\n%q", out, wantTaskCSV)
	}

	// task list -T all -a keeps CSV columns unchanged and includes tasks + memories.
	out, err = captureStdout(func() error { return TaskList(ctx, []string{"-T", "all", "-a"}) })
	if err != nil {
		t.Fatal(err)
	}
	wantAllCSV := "id,project,status,title\n" +
		"3,-,done,\"Root memory\"\n" +
		"1,PROJ,pending,\"Regular task\"\n" +
		"2,PROJ,pending,\"Arch decision\"\n"
	if out != wantAllCSV {
		t.Errorf("task list -T all -a CSV:\n%q\nwant:\n%q", out, wantAllCSV)
	}

	// task view on task: shows Type: task, hides Recall, does not increment.
	out, err = captureStdout(func() error { return TaskView(ctx, []string{"1"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Type: task\n") || strings.Contains(out, "Recall:") {
		t.Errorf("unexpected task view output:\n%s", out)
	}
	tk1, _ := ctx.Store.GetTask(1)
	if tk1.Recall != 0 {
		t.Errorf("expected task recall=0, got %d", tk1.Recall)
	}

	// task view on memory: increments recall and displays updated value.
	out, err = captureStdout(func() error { return TaskView(ctx, []string{"2"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Type: memory\n") || !strings.Contains(out, "Recall: 1\n") {
		t.Errorf("expected Type: memory and Recall: 1 in view:\n%s", out)
	}
	out, err = captureStdout(func() error { return TaskView(ctx, []string{"2"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Recall: 2\n") {
		t.Errorf("expected Recall: 2 on second view:\n%s", out)
	}

	// memory list shows all statuses by default with id, project, recall, title columns.
	out, err = captureStdout(func() error { return MemoryList(ctx, nil) })
	if err != nil {
		t.Fatal(err)
	}
	wantMemCSV := "id,project,recall,title\n" +
		"3,-,0,\"Root memory\"\n" +
		"2,PROJ,2,\"Arch decision\"\n"
	if out != wantMemCSV {
		t.Errorf("memory list default CSV:\n%q\nwant:\n%q", out, wantMemCSV)
	}

	// memory list accepts status filter (-s done).
	out, err = captureStdout(func() error { return MemoryList(ctx, []string{"-s", "done", "-n"}) })
	if err != nil {
		t.Fatal(err)
	}
	if out != "3,-,0,\"Root memory\"\n" {
		t.Errorf("memory list -s done: %q", out)
	}

	// Convert memory 2 -> task via update -T task: preserves recall, stops incrementing.
	if err := TaskUpdate(ctx, []string{"2", "-T", "task"}); err != nil {
		t.Fatalf("TaskUpdate -T task: %v", err)
	}
	out, err = captureStdout(func() error { return TaskView(ctx, []string{"2"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Type: task\n") || strings.Contains(out, "Recall:") {
		t.Errorf("expected converted task view to omit Recall:\n%s", out)
	}
	tk2, _ := ctx.Store.GetTask(2)
	if tk2.Recall != 2 {
		t.Errorf("expected preserved recall=2 after convert, got %d", tk2.Recall)
	}

	// Convert back to memory: view resumes incrementing from 2 -> 3.
	if err := TaskUpdate(ctx, []string{"2", "--type", "memory"}); err != nil {
		t.Fatalf("TaskUpdate --type memory: %v", err)
	}
	out, err = captureStdout(func() error { return TaskView(ctx, []string{"2"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Recall: 3\n") {
		t.Errorf("expected Recall: 3 after converting back to memory:\n%s", out)
	}
}
