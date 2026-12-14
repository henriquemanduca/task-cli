// Package store defines the domain types, sentinel errors, and storage
// interface implemented by task-cli backends (local Markdown vault, PocketBase).
package store

import (
	"errors"
	"strings"
	"time"
	"unicode"
)

var (
	ErrProjectExists      = errors.New("project already exists")
	ErrProjectNotFound    = errors.New("project not found")
	ErrInvalidProjectName = errors.New("invalid project name")
	ErrTaskNotFound       = errors.New("task not found")
	ErrInvalidStatus      = errors.New("invalid status")
	ErrInvalidPriority    = errors.New("invalid priority")
	ErrInvalidType        = errors.New("invalid task type")
	ErrInvalidRecall      = errors.New("invalid recall count")
)

type Status string

const (
	StatusPending    Status = "pending"
	StatusInProgress Status = "in-progress"
	StatusDone       Status = "done"
)

// ParseStatus normalizes a raw status string and reports whether it is valid.
func ParseStatus(raw string) (Status, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "pending":
		return StatusPending, true
	case "in-progress":
		return StatusInProgress, true
	case "done":
		return StatusDone, true
	default:
		return "", false
	}
}

type Priority string

const (
	PriorityLow    Priority = "low"
	PriorityMedium Priority = "medium"
	PriorityHigh   Priority = "high"
	PriorityUrgent Priority = "urgent"
)

// ParsePriority normalizes a raw priority string and reports whether it is valid.
func ParsePriority(raw string) (Priority, bool) {
	switch p := Priority(strings.ToLower(strings.TrimSpace(raw))); p {
	case PriorityLow, PriorityMedium, PriorityHigh, PriorityUrgent:
		return p, true
	default:
		return "", false
	}
}

type TaskType string

const (
	TypeTask   TaskType = "task"
	TypeMemory TaskType = "memory"
)

// ParseTaskType normalizes a raw task type string and reports whether it is valid.
func ParseTaskType(raw string) (TaskType, bool) {
	switch tt := TaskType(strings.ToLower(strings.TrimSpace(raw))); tt {
	case TypeTask, TypeMemory:
		return tt, true
	default:
		return "", false
	}
}

// ValidateProjectName checks that name is a valid project name across backends.
func ValidateProjectName(name string) error {
	invalid := name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") ||
		strings.ContainsAny(name, `/\`) ||
		strings.IndexFunc(name, unicode.IsControl) >= 0
	if invalid {
		return ErrInvalidProjectName
	}
	return nil
}

// Project represents a task project.
type Project struct {
	Name        string
	Description string
	Path        string // local folder path (vault backend only; empty for remote backends)
}

// Task represents a single task or memory record.
type Task struct {
	ID          int64
	ProjectName string
	Title       string
	Description string
	Type        TaskType
	Status      Status
	Priority    Priority
	Recall      int
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Path        string // local task file path (vault backend only; empty for remote backends)

	// Extra keeps unknown frontmatter keys (e.g. tags added by hand) on rewrite.
	Extra map[string]any
}

// Store is the persistence contract implemented by storage backends.
type Store interface {
	// Projects
	AddProject(name, description string) (*Project, error)
	ListProjects() ([]Project, error)
	GetProject(name string) (*Project, error)
	RenameProject(name, newName string) (*Project, error)
	SetProjectDescription(name, description string) (*Project, error)

	// Tasks
	Add(title, description, projectName string, priority Priority, taskType TaskType) (*Task, error)
	GetTask(id int64) (*Task, error)
	IncrementRecall(id int64) (*Task, error)
	List(statusFilter, projectFilter, typeFilter string) ([]Task, error)
	UpdateTask(id int64, fn func(t *Task) error) (*Task, error)
	SetStatus(id int64, status Status) (*Task, error)
	Delete(id int64) error
}
