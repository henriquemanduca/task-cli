package store

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

type taskFrontmatter struct {
	Type     TaskType       `yaml:"type"`
	Status   Status         `yaml:"status"`
	Priority Priority       `yaml:"priority"`
	Recall   *int           `yaml:"recall,omitempty"`
	Created  time.Time      `yaml:"created"`
	Updated  time.Time      `yaml:"updated"`
	Extra    map[string]any `yaml:",inline"`
}

var frontmatterDelim = []byte("---")

// RenderTaskMarkdown serializes a Task to YAML frontmatter + "# Title" + body.
func RenderTaskMarkdown(t *Task) ([]byte, error) {
	taskType := t.Type
	if taskType == "" {
		taskType = TypeTask
	}
	var recall *int
	if taskType == TypeMemory || t.Recall > 0 {
		r := t.Recall
		recall = &r
	}
	meta := taskFrontmatter{
		Type:     taskType,
		Status:   t.Status,
		Priority: t.Priority,
		Recall:   recall,
		Created:  t.CreatedAt,
		Updated:  t.UpdatedAt,
		Extra:    t.Extra,
	}
	body := "# " + t.Title + "\n"
	if t.Description != "" {
		body += "\n" + t.Description + "\n"
	}
	return joinFrontmatter(meta, body)
}

// ParseTaskMarkdown parses YAML frontmatter + "# Title" + body into a Task.
// It validates type, status, priority, and recall when present in frontmatter.
func ParseTaskMarkdown(data []byte) (*Task, error) {
	var meta taskFrontmatter
	body, err := splitFrontmatter(data, &meta)
	if err != nil {
		return nil, err
	}
	title, desc := splitTitle(body)

	t := &Task{
		Title:       title,
		Description: desc,
		Type:        TypeTask,
		Status:      StatusPending,
		Priority:    PriorityMedium,
		Recall:      0,
		CreatedAt:   meta.Created,
		UpdatedAt:   meta.Updated,
		Extra:       meta.Extra,
	}
	if strings.TrimSpace(string(meta.Type)) != "" {
		tt, ok := ParseTaskType(string(meta.Type))
		if !ok {
			return nil, fmt.Errorf("%w: %q", ErrInvalidType, meta.Type)
		}
		t.Type = tt
	}
	if strings.TrimSpace(string(meta.Status)) != "" {
		st, ok := ParseStatus(string(meta.Status))
		if !ok {
			return nil, fmt.Errorf("%w: %q", ErrInvalidStatus, meta.Status)
		}
		t.Status = st
	}
	if strings.TrimSpace(string(meta.Priority)) != "" {
		pr, ok := ParsePriority(string(meta.Priority))
		if !ok {
			return nil, fmt.Errorf("%w: %q", ErrInvalidPriority, meta.Priority)
		}
		t.Priority = pr
	}
	if meta.Recall != nil {
		if *meta.Recall < 0 {
			return nil, fmt.Errorf("%w: %d", ErrInvalidRecall, *meta.Recall)
		}
		t.Recall = *meta.Recall
	}
	return t, nil
}

func splitTitle(body string) (string, string) {
	body = strings.TrimLeft(body, "\r\n")
	first, rest, _ := strings.Cut(body, "\n")
	if strings.HasPrefix(first, "# ") {
		return strings.TrimSpace(first[2:]), strings.TrimSpace(rest)
	}
	return "", strings.TrimSpace(body)
}

func splitFrontmatter(data []byte, v any) (string, error) {
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	normalized := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	if !bytes.HasPrefix(normalized, []byte("---\n")) {
		return string(normalized), nil
	}
	rest := normalized[4:]
	var yamlPart, body []byte
	if bytes.HasPrefix(rest, []byte("---\n")) || bytes.Equal(rest, frontmatterDelim) {
		yamlPart, body = nil, bytes.TrimPrefix(rest, frontmatterDelim)
	} else {
		end := bytes.Index(rest, []byte("\n---"))
		if end < 0 {
			return "", errors.New("unterminated frontmatter")
		}
		yamlPart = rest[:end+1]
		body = rest[end+4:]
	}
	if len(bytes.TrimSpace(yamlPart)) > 0 {
		if err := yaml.Unmarshal(yamlPart, v); err != nil {
			return "", fmt.Errorf("invalid frontmatter: %w", err)
		}
	}
	return strings.TrimPrefix(string(body), "\n"), nil
}

func joinFrontmatter(meta any, body string) ([]byte, error) {
	y, err := yaml.Marshal(meta)
	if err != nil {
		return nil, fmt.Errorf("encoding frontmatter: %w", err)
	}
	var b bytes.Buffer
	b.WriteString("---\n")
	b.Write(y)
	b.WriteString("---\n")
	b.WriteString(body)
	return b.Bytes(), nil
}
