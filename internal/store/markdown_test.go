package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRenderAndParseTaskMarkdownTypeAndRecall(t *testing.T) {
	ts := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	t.Run("task with zero recall omits recall", func(t *testing.T) {
		data, err := RenderTaskMarkdown(&Task{
			Title:     "Regular task",
			Type:      TypeTask,
			Status:    StatusPending,
			Priority:  PriorityMedium,
			Recall:    0,
			CreatedAt: ts,
			UpdatedAt: ts,
		})
		if err != nil {
			t.Fatal(err)
		}
		got := string(data)
		if !strings.Contains(got, "type: task\n") {
			t.Errorf("expected type: task in frontmatter:\n%s", got)
		}
		if strings.Contains(got, "recall:") {
			t.Errorf("expected recall omitted for task with recall=0:\n%s", got)
		}
		parsed, err := ParseTaskMarkdown(data)
		if err != nil {
			t.Fatal(err)
		}
		if parsed.Type != TypeTask || parsed.Recall != 0 {
			t.Errorf("unexpected parsed task: %+v", parsed)
		}
	})

	t.Run("task with positive recall keeps recall", func(t *testing.T) {
		data, err := RenderTaskMarkdown(&Task{
			Title:     "Converted task",
			Type:      TypeTask,
			Status:    StatusPending,
			Priority:  PriorityMedium,
			Recall:    4,
			CreatedAt: ts,
			UpdatedAt: ts,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "recall: 4\n") {
			t.Errorf("expected recall: 4 preserved in frontmatter:\n%s", data)
		}
		parsed, err := ParseTaskMarkdown(data)
		if err != nil {
			t.Fatal(err)
		}
		if parsed.Type != TypeTask || parsed.Recall != 4 {
			t.Errorf("unexpected parsed task: %+v", parsed)
		}
	})

	t.Run("memory with zero recall writes recall: 0", func(t *testing.T) {
		data, err := RenderTaskMarkdown(&Task{
			Title:     "Memory note",
			Type:      TypeMemory,
			Status:    StatusPending,
			Priority:  PriorityMedium,
			Recall:    0,
			CreatedAt: ts,
			UpdatedAt: ts,
		})
		if err != nil {
			t.Fatal(err)
		}
		got := string(data)
		if !strings.Contains(got, "type: memory\n") || !strings.Contains(got, "recall: 0\n") {
			t.Errorf("expected type: memory and recall: 0 in frontmatter:\n%s", got)
		}
		parsed, err := ParseTaskMarkdown(data)
		if err != nil {
			t.Fatal(err)
		}
		if parsed.Type != TypeMemory || parsed.Recall != 0 {
			t.Errorf("unexpected parsed memory: %+v", parsed)
		}
	})

	t.Run("legacy file without type or recall defaults to task and 0", func(t *testing.T) {
		legacy := "---\nstatus: done\npriority: high\n---\n# Legacy\n"
		parsed, err := ParseTaskMarkdown([]byte(legacy))
		if err != nil {
			t.Fatal(err)
		}
		if parsed.Type != TypeTask || parsed.Recall != 0 || parsed.Status != StatusDone {
			t.Errorf("unexpected parsed legacy task: %+v", parsed)
		}
	})

	t.Run("invalid type and negative recall fail validation", func(t *testing.T) {
		if _, err := ParseTaskMarkdown([]byte("---\ntype: note\n---\n# Bad\n")); !errors.Is(err, ErrInvalidType) {
			t.Errorf("expected ErrInvalidType, got %v", err)
		}
		if _, err := ParseTaskMarkdown([]byte("---\ntype: memory\nrecall: -1\n---\n# Bad\n")); !errors.Is(err, ErrInvalidRecall) {
			t.Errorf("expected ErrInvalidRecall, got %v", err)
		}
	})
}
