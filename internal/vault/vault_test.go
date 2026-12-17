package vault

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "vault"))
	if err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	old := now
	now = func() time.Time { return fixed }
	t.Cleanup(func() { now = old })
	return s
}

func TestTaskFileFormat(t *testing.T) {
	s := newStore(t)
	if _, err := s.AddProject("tskcl", "Task CLI", "Projeto"); err != nil {
		t.Fatal(err)
	}
	task, err := s.Add("Ajustar filtro de listagem", "Corpo **md**", "task cli", PriorityHigh, TypeTask)
	if err != nil {
		t.Fatal(err)
	}
	if task.ID != 1 || task.ProjectName != "Task CLI" || task.Type != TypeTask || task.Recall != 0 {
		t.Fatalf("unexpected task: %+v", task)
	}

	data, err := os.ReadFile(filepath.Join(s.Root, "Task CLI", "0001-ajustar-filtro-de-listagem.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := `---
type: task
status: pending
priority: high
created: 2026-11-25T10:00:00Z
updated: 2026-11-25T10:00:00Z
---
# Ajustar filtro de listagem

Corpo **md**
`
	if string(data) != want {
		t.Errorf("unexpected file:\n%s\nwant:\n%s", data, want)
	}

	proj, err := os.ReadFile(filepath.Join(s.Root, "Task CLI", ProjectFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(proj) != "# task-cli project settings\ncode: TSKCL\ndescription: Projeto\n" {
		t.Errorf("unexpected project file:\n%s", proj)
	}
}

func TestHandWrittenTaskFile(t *testing.T) {
	s := newStore(t)
	if err := os.Mkdir(filepath.Join(s.Root, "WORK"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Written by hand / in Obsidian: CRLF, extra keys, missing fields.
	content := "---\r\nstatus: in-progress\r\ntags: [a, b]\r\n---\r\n\r\n# Hand made\r\n\r\nSome notes\r\n"
	path := filepath.Join(s.Root, "WORK", "0042-whatever.md")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	// Files that are not tasks are ignored.
	_ = os.WriteFile(filepath.Join(s.Root, "WORK", "notes.md"), []byte("hello"), 0o644)
	_ = os.WriteFile(filepath.Join(s.Root, "README.md"), []byte("hello"), 0o644)

	task, err := s.GetTask(42)
	if err != nil {
		t.Fatal(err)
	}
	if task.Title != "Hand made" || task.Description != "Some notes" || task.Status != StatusInProgress || task.Priority != PriorityMedium || task.ProjectName != "WORK" || task.Type != TypeTask || task.Recall != 0 {
		t.Fatalf("unexpected parsed task: %+v", task)
	}

	if next, _ := s.Add("Next", "", "", "", ""); next.ID != 43 {
		t.Errorf("expected next ID 43, got %d", next.ID)
	}

	// Rewriting keeps unknown keys.
	if _, err := s.SetStatus(42, StatusDone); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(s.Root, "WORK", "0042-hand-made.md"))
	if !strings.Contains(string(data), "tags:") || !strings.Contains(string(data), "status: done") {
		t.Errorf("expected tags preserved and status updated:\n%s", data)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("expected old file name to be gone")
	}
}

func TestBrokenAndDuplicateFiles(t *testing.T) {
	s := newStore(t)
	_ = os.WriteFile(filepath.Join(s.Root, "0001-a.md"), []byte("---\nstatus: [\n---\n# A\n"), 0o644)
	if _, err := s.GetTask(1); err == nil || !strings.Contains(err.Error(), "0001-a.md") {
		t.Errorf("expected parse error naming the file, got %v", err)
	}

	_ = os.WriteFile(filepath.Join(s.Root, "0002-a.md"), []byte("# A\n"), 0o644)
	_ = os.WriteFile(filepath.Join(s.Root, "0002-b.md"), []byte("# B\n"), 0o644)
	if _, err := s.GetTask(2); err == nil || !strings.Contains(err.Error(), "duplicate task ID 2") {
		t.Errorf("expected duplicate error, got %v", err)
	}

	// No frontmatter at all is fine: defaults apply.
	_ = os.WriteFile(filepath.Join(s.Root, "0003.md"), []byte("# Plain\n\nbody\n"), 0o644)
	task, err := s.GetTask(3)
	if err != nil || task.Title != "Plain" || task.Status != StatusPending {
		t.Errorf("unexpected plain task: %+v, %v", task, err)
	}
}

func TestStatusAndDelete(t *testing.T) {
	s := newStore(t)
	task, _ := s.Add("T", "", "", "", "")

	if _, err := s.SetStatus(task.ID, StatusDone); err != nil {
		t.Fatal(err)
	}
	for _, st := range []Status{"deleted", "aborted", "abort"} {
		if _, err := s.SetStatus(task.ID, st); !errors.Is(err, ErrInvalidStatus) {
			t.Errorf("expected invalid status for %q, got %v", st, err)
		}
	}

	if _, err := s.AddProject("PROJP", "P", ""); err != nil {
		t.Fatal(err)
	}
	other, _ := s.Add("Other", "", "P", "", "")
	if err := s.Delete(other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(other.Path); !os.IsNotExist(err) {
		t.Errorf("expected task file to be permanently removed")
	}
	if _, err := os.Stat(filepath.Join(s.Root, ".trash")); !os.IsNotExist(err) {
		t.Errorf("expected no .trash directory to be created")
	}
	if err := s.Delete(other.ID); !errors.Is(err, ErrTaskNotFound) {
		t.Errorf("expected not found deleting twice, got %v", err)
	}
	// Stored next_id prevents reusing the deleted ID.
	if next, _ := s.Add("Next", "", "", "", ""); next.ID != 3 {
		t.Errorf("expected ID 3 (deleted ID 2 reserved by next_id), got %d", next.ID)
	}
	if _, err := s.GetTask(other.ID); !errors.Is(err, ErrTaskNotFound) {
		t.Errorf("expected deleted task not found, got %v", err)
	}
	tasks, _ := s.List("", "", "")
	if len(tasks) != 2 || tasks[0].ID != task.ID || tasks[1].ID != 3 {
		t.Errorf("expected task 1 and task 3 listed, got %+v", tasks)
	}
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Ajustar Filtro":           "ajustar-filtro",
		"  Ação: revisão / ÇÃO!! ": "acao-revisao-cao",
		"***":                      "",
		strings.Repeat("abc ", 30): strings.TrimSuffix(strings.Repeat("abc-", 12), "-"),
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSettingsNextID(t *testing.T) {
	s := newStore(t)
	settingsPath := filepath.Join(s.Root, SettingsFile)

	// First task creates the settings file.
	a, _ := s.Add("A", "", "", "", "")
	b, _ := s.Add("B", "", "", "", "")
	if a.ID != 1 || b.ID != 2 {
		t.Fatalf("unexpected IDs %d, %d", a.ID, b.ID)
	}
	data, err := os.ReadFile(settingsPath)
	if err != nil || !strings.Contains(string(data), "next_id: 3") {
		t.Fatalf("expected next_id: 3, got %q (%v)", data, err)
	}

	// Highest file removed by hand: its ID is not reused.
	if err := os.Remove(b.Path); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Add("C", "", "", "", ""); c.ID != 3 {
		t.Errorf("expected ID 3 (no reuse), got %d", c.ID)
	}

	// Stale counter (file copied in by hand): the scan wins.
	_ = os.WriteFile(filepath.Join(s.Root, "0010-x.md"), []byte("# X\n"), 0o644)
	if d, _ := s.Add("D", "", "", "", ""); d.ID != 11 {
		t.Errorf("expected ID 11 from scan, got %d", d.ID)
	}

	// Comments and unknown keys survive; counter set by hand is honored.
	custom := "# my vault\nfuture_option: true # keep me\nnext_id: 100\n"
	_ = os.WriteFile(settingsPath, []byte(custom), 0o644)
	if e, _ := s.Add("E", "", "", "", ""); e.ID != 100 {
		t.Errorf("expected ID 100 from settings, got %d", e.ID)
	}
	data, _ = os.ReadFile(settingsPath)
	for _, want := range []string{"# my vault", "future_option: true # keep me", "next_id: 101"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("expected %q in settings:\n%s", want, data)
		}
	}

	// Settings file is not a project nor a task.
	if projects, _ := s.ListProjects(); len(projects) != 0 {
		t.Errorf("unexpected projects: %+v", projects)
	}

	_ = os.WriteFile(settingsPath, []byte("- not\n- a map\n"), 0o644)
	if _, err := s.Add("F", "", "", "", ""); err == nil || !strings.Contains(err.Error(), SettingsFile) {
		t.Errorf("expected settings parse error, got %v", err)
	}
}

func TestMemoryTypeAndRecall(t *testing.T) {
	s := newStore(t)
	createdAt := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)

	tk, err := s.Add("Regular task", "body", "", PriorityMedium, TypeTask)
	if err != nil {
		t.Fatal(err)
	}
	mem, err := s.Add("Project memory", "decision details", "", PriorityMedium, TypeMemory)
	if err != nil {
		t.Fatal(err)
	}
	if mem.Type != TypeMemory || mem.Recall != 0 {
		t.Fatalf("unexpected memory: %+v", mem)
	}

	rawMem, err := os.ReadFile(mem.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawMem), "type: memory\n") || !strings.Contains(string(rawMem), "recall: 0\n") {
		t.Errorf("expected type: memory and recall: 0 in file:\n%s", rawMem)
	}

	// Advance clock to confirm IncrementRecall preserves UpdatedAt.
	later := createdAt.Add(2 * time.Hour)
	now = func() time.Time { return later }

	// IncrementRecall on task does not increment recall.
	gotTask, err := s.IncrementRecall(tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotTask.Recall != 0 || !gotTask.UpdatedAt.Equal(createdAt) {
		t.Errorf("expected task recall unchanged, got %+v", gotTask)
	}

	// IncrementRecall on memory increments recall and keeps UpdatedAt intact.
	gotMem, err := s.IncrementRecall(mem.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotMem.Recall != 1 || !gotMem.UpdatedAt.Equal(createdAt) {
		t.Errorf("expected recall=1 and UpdatedAt=%v, got recall=%d UpdatedAt=%v", createdAt, gotMem.Recall, gotMem.UpdatedAt)
	}
	gotMem, err = s.IncrementRecall(mem.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotMem.Recall != 2 || !gotMem.UpdatedAt.Equal(createdAt) {
		t.Errorf("expected recall=2 and UpdatedAt=%v, got recall=%d UpdatedAt=%v", createdAt, gotMem.Recall, gotMem.UpdatedAt)
	}

	// List filtering by type.
	onlyTasks, err := s.List("", "", "task")
	if err != nil || len(onlyTasks) != 1 || onlyTasks[0].ID != tk.ID {
		t.Fatalf("List(task): %+v, %v", onlyTasks, err)
	}
	onlyMemories, err := s.List("", "", "memory")
	if err != nil || len(onlyMemories) != 1 || onlyMemories[0].ID != mem.ID || onlyMemories[0].Recall != 2 {
		t.Fatalf("List(memory): %+v, %v", onlyMemories, err)
	}
	all, err := s.List("", "", "")
	if err != nil || len(all) != 2 {
		t.Fatalf("List(all): %+v, %v", all, err)
	}
	if _, err := s.List("", "", "invalid"); !errors.Is(err, ErrInvalidType) {
		t.Errorf("expected ErrInvalidType, got %v", err)
	}

	// Converting memory -> task preserves recall but stops incrementing it.
	converted, err := s.UpdateTask(mem.ID, func(t *Task) error {
		t.Type = TypeTask
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if converted.Type != TypeTask || converted.Recall != 2 || !converted.UpdatedAt.Equal(later) {
		t.Fatalf("unexpected converted task: %+v", converted)
	}
	afterConvertView, err := s.IncrementRecall(mem.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterConvertView.Recall != 2 {
		t.Errorf("expected recall to stay 2 while type=task, got %d", afterConvertView.Recall)
	}

	// Converting back to memory resumes incrementing from preserved recall.
	if _, err := s.UpdateTask(mem.ID, func(t *Task) error {
		t.Type = TypeMemory
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	resumed, err := s.IncrementRecall(mem.ID)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Recall != 3 {
		t.Errorf("expected recall to resume at 3, got %d", resumed.Recall)
	}
}

func TestProjectCodeValidationAndLookup(t *testing.T) {
	s := newStore(t)

	for _, bad := range []string{"", "abcd", "abcdef", "abc12", "ab-cd", "ab_cd", "ábcde"} {
		if _, err := s.AddProject(bad, "Valid", ""); !errors.Is(err, ErrInvalidProjectCode) {
			t.Errorf("expected ErrInvalidProjectCode for %q, got %v", bad, err)
		}
	}

	p, err := s.AddProject("myprj", "My Project", "Desc")
	if err != nil {
		t.Fatalf("AddProject: %v", err)
	}
	if p.Code != "MYPRJ" || p.Name != "My Project" {
		t.Fatalf("unexpected project: %+v", p)
	}

	// Duplicate code (case-insensitive) rejected.
	if _, err := s.AddProject("MYPRJ", "Other Project", ""); !errors.Is(err, ErrProjectCodeExists) {
		t.Fatalf("expected ErrProjectCodeExists, got %v", err)
	}

	// Lookup by code (case-insensitive).
	got, err := s.GetProject("myprj")
	if err != nil || got.Name != "My Project" || got.Code != "MYPRJ" {
		t.Fatalf("GetProject by code: %+v (%v)", got, err)
	}

	// Task add and list work with project code.
	tk, err := s.Add("Task via code", "", "myprj", PriorityMedium, TypeTask)
	if err != nil || tk.ProjectName != "My Project" {
		t.Fatalf("Add task by code: %+v (%v)", tk, err)
	}
	listed, err := s.List("", "MYPRJ", "")
	if err != nil || len(listed) != 1 || listed[0].ID != tk.ID {
		t.Fatalf("List tasks by code: %+v (%v)", listed, err)
	}

	// SetProjectCode updates code and validates uniqueness.
	if _, err := s.AddProject("OTHER", "Other", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetProjectCode("myprj", "other"); !errors.Is(err, ErrProjectCodeExists) {
		t.Fatalf("expected ErrProjectCodeExists on SetProjectCode, got %v", err)
	}
	if _, err := s.SetProjectCode("myprj", "12345"); !errors.Is(err, ErrInvalidProjectCode) {
		t.Fatalf("expected ErrInvalidProjectCode on SetProjectCode, got %v", err)
	}
	updated, err := s.SetProjectCode("myprj", "newcd")
	if err != nil || updated.Code != "NEWCD" {
		t.Fatalf("SetProjectCode: %+v (%v)", updated, err)
	}
	if _, err := s.GetProject("MYPRJ"); !errors.Is(err, ErrProjectNotFound) {
		t.Errorf("expected old code MYPRJ not found, got %v", err)
	}
	if got, err := s.GetProject("newcd"); err != nil || got.Name != "My Project" {
		t.Errorf("expected lookup by new code NEWCD, got %+v (%v)", got, err)
	}
}
