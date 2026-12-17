package cmd

import (
	"encoding/csv"
	"strings"
	"testing"
)

func TestFormatValidation(t *testing.T) {
	tests := []struct {
		input       string
		expectedFmt string
		shouldErr   bool
	}{
		{"", FormatCSV, false},
		{"csv", FormatCSV, false},
		{"CSV", FormatCSV, false},
		{" table ", FormatTable, false},
		{"TABLE", FormatTable, false},
		{"tsv", "", true},
		{"json", "", true},
		{"xml", "", true},
	}

	for _, tt := range tests {
		res, err := validateFormat(tt.input)
		if tt.shouldErr && err == nil {
			t.Errorf("validateFormat(%q) expected error, got nil", tt.input)
		}
		if !tt.shouldErr && err != nil {
			t.Errorf("validateFormat(%q) unexpected error: %v", tt.input, err)
		}
		if res != tt.expectedFmt {
			t.Errorf("validateFormat(%q) = %q; expected %q", tt.input, res, tt.expectedFmt)
		}
	}
}

func TestTaskListTableFormat(t *testing.T) {
	ctx := setupTestContext(t)

	_ = ProjectAdd(ctx, []string{"PRJAA", "PROJ", "Project description"})
	_ = TaskAdd(ctx, []string{"-p", "PROJ", "First Task", "Description 1"})
	_ = TaskAdd(ctx, []string{"-p", "PROJ", "Second Task", "Description 2"})

	// 1. Test table format output
	out, err := captureStdout(func() error {
		return TaskList(ctx, []string{"-F", "table"})
	})
	if err != nil {
		t.Fatalf("unexpected error with -F table: %v", err)
	}

	if !strings.Contains(out, "ID") || !strings.Contains(out, "PROJECT") || !strings.Contains(out, "TYPE") || !strings.Contains(out, "STATUS") || !strings.Contains(out, "PRIORITY") || !strings.Contains(out, "TITLE") {
		t.Errorf("expected uppercase table headers including TYPE, STATUS, PRIORITY in output, got:\n%s", out)
	}
	if strings.Contains(out, "RECALL") {
		t.Errorf("expected task table output to omit RECALL column, got:\n%s", out)
	}
	if !strings.Contains(out, "First Task") || !strings.Contains(out, "Second Task") {
		t.Errorf("expected task titles in table output, got:\n%s", out)
	}
	if !strings.Contains(out, "0001") || !strings.Contains(out, "0002") {
		t.Errorf("expected 4-digit formatted task IDs in table output, got:\n%s", out)
	}

	// 2. Test table format with no-header
	outNoHeader, err := captureStdout(func() error {
		return TaskList(ctx, []string{"--format", "table", "-n"})
	})
	if err != nil {
		t.Fatalf("unexpected error with --format table -n: %v", err)
	}
	if strings.Contains(outNoHeader, "PROJECT") {
		t.Errorf("expected no header in output, got:\n%s", outNoHeader)
	}
	if !strings.Contains(outNoHeader, "First Task") {
		t.Errorf("expected tasks in no-header table output, got:\n%s", outNoHeader)
	}

	// 3. Test invalid format
	err = TaskList(ctx, []string{"--format", "unknown"})
	if err == nil {
		t.Fatal("expected error with invalid format, got nil")
	}

	// 4. Test default format is CSV (no priority column, unpadded IDs, title always quoted with RFC 4180 escaping)
	_ = TaskAdd(ctx, []string{`Title, with "quotes"`})
	outCSV, err := captureStdout(func() error {
		return TaskList(ctx, []string{})
	})
	if err != nil {
		t.Fatalf("unexpected error with default format: %v", err)
	}
	wantCSV := "id,project,status,title\n" +
		"3,-,pending,\"Title, with \"\"quotes\"\"\"\n" +
		"1,PROJ,pending,\"First Task\"\n" +
		"2,PROJ,pending,\"Second Task\"\n"
	if outCSV != wantCSV {
		t.Errorf("expected CSV output:\n%q\ngot:\n%q", wantCSV, outCSV)
	}
	records, err := csv.NewReader(strings.NewReader(outCSV)).ReadAll()
	if err != nil {
		t.Fatalf("expected valid RFC 4180 CSV, got parse error: %v", err)
	}
	if len(records) != 4 || records[1][3] != `Title, with "quotes"` {
		t.Errorf("unexpected parsed CSV records: %#v", records)
	}

	// 5. Task table format shows type (without recall); memory table shows recall (without type/status/priority).
	_ = MemoryAdd(ctx, []string{"-p", "PROJ", "Memory item"})
	_, _ = captureStdout(func() error { return TaskView(ctx, []string{"4"}) })
	outAllTable, err := captureStdout(func() error {
		return TaskList(ctx, []string{"-T", "all", "-F", "table"})
	})
	if err != nil {
		t.Fatalf("unexpected error with -T all -F table: %v", err)
	}
	if !strings.Contains(outAllTable, "memory") || !strings.Contains(outAllTable, "Memory item") {
		t.Errorf("expected memory row in table output, got:\n%s", outAllTable)
	}
	if strings.Contains(outAllTable, "RECALL") {
		t.Errorf("expected task list -T all table output to omit RECALL column, got:\n%s", outAllTable)
	}
	outMemTable, err := captureStdout(func() error {
		return MemoryList(ctx, []string{"-F", "table"})
	})
	if err != nil {
		t.Fatalf("unexpected error with MemoryList -F table: %v", err)
	}
	if !strings.Contains(outMemTable, "ID") || !strings.Contains(outMemTable, "PROJECT") || !strings.Contains(outMemTable, "RECALL") || !strings.Contains(outMemTable, "TITLE") || !strings.Contains(outMemTable, "0004") || !strings.Contains(outMemTable, "1") {
		t.Errorf("expected memory table output with ID, PROJECT, RECALL, TITLE and recall=1, got:\n%s", outMemTable)
	}
	for _, forbidden := range []string{"TYPE", "STATUS", "PRIORITY"} {
		if strings.Contains(outMemTable, forbidden) {
			t.Errorf("expected memory table output to omit %s column, got:\n%s", forbidden, outMemTable)
		}
	}
}

func TestProjectListTableFormat(t *testing.T) {
	ctx := setupTestContext(t)

	_ = ProjectAdd(ctx, []string{"prjaa", "Project One", "Description 1"})
	_ = ProjectAdd(ctx, []string{"prjbb", "Project Two", "Description 2"})

	// 1. Test table format output
	out, err := captureStdout(func() error {
		return ProjectList(ctx, []string{"-F", "table", "-d"})
	})
	if err != nil {
		t.Fatalf("unexpected error with -F table: %v", err)
	}

	if !strings.Contains(out, "CODE") || !strings.Contains(out, "NAME") || !strings.Contains(out, "DESCRIPTION") {
		t.Errorf("expected uppercase headers in table output, got:\n%s", out)
	}
	if !strings.Contains(out, "PRJAA") || !strings.Contains(out, "Project One") || !strings.Contains(out, "PRJBB") || !strings.Contains(out, "Project Two") {
		t.Errorf("expected project rows in table output, got:\n%s", out)
	}

	// 2. Test table format with -n (no header)
	outNoHeader, err := captureStdout(func() error {
		return ProjectList(ctx, []string{"--format", "table", "-n"})
	})
	if err != nil {
		t.Fatalf("unexpected error with --format table -n: %v", err)
	}
	if strings.Contains(outNoHeader, "CODE") || strings.Contains(outNoHeader, "NAME") {
		t.Errorf("expected no header in output, got:\n%s", outNoHeader)
	}

	// 3. Test invalid format
	err = ProjectList(ctx, []string{"-F", "yaml"})
	if err == nil {
		t.Fatal("expected error with invalid format on ProjectList, got nil")
	}
}
