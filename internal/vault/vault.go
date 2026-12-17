// Package vault stores projects and tasks as plain folders and Markdown files.
//
// Layout:
//
//	<vault>/
//	  .task-cli.yaml              vault settings (next_id)
//	  0004-task-without-project.md
//	  <Project name>/             project folder (folder name = project name)
//	    .project.yaml             project settings (code, optional description)
//	    0003-some-task.md         task file: <id>-<slug>.md
//
// Task files carry YAML frontmatter (status, priority, dates) followed by a
// "# Title" heading and a free-form Markdown description.
package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"
	"task-cli/internal/store"
)

var (
	ErrProjectExists      = store.ErrProjectExists
	ErrProjectCodeExists  = store.ErrProjectCodeExists
	ErrProjectNotFound    = store.ErrProjectNotFound
	ErrInvalidProjectName = store.ErrInvalidProjectName
	ErrInvalidProjectCode = store.ErrInvalidProjectCode
	ErrTaskNotFound       = store.ErrTaskNotFound
	ErrInvalidStatus      = store.ErrInvalidStatus
	ErrInvalidPriority    = store.ErrInvalidPriority
	ErrInvalidType        = store.ErrInvalidType
	ErrInvalidRecall      = store.ErrInvalidRecall
)

// ProjectFile is the hidden settings file inside a project folder.
const ProjectFile = ".project.yaml"

type Status = store.Status

const (
	StatusPending    = store.StatusPending
	StatusInProgress = store.StatusInProgress
	StatusDone       = store.StatusDone
)

// ParseStatus normalizes a raw status string and reports whether it is valid.
func ParseStatus(raw string) (Status, bool) {
	return store.ParseStatus(raw)
}

type Priority = store.Priority

const (
	PriorityLow    = store.PriorityLow
	PriorityMedium = store.PriorityMedium
	PriorityHigh   = store.PriorityHigh
	PriorityUrgent = store.PriorityUrgent
)

// ParsePriority normalizes a raw priority string and reports whether it is valid.
func ParsePriority(raw string) (Priority, bool) {
	return store.ParsePriority(raw)
}

type TaskType = store.TaskType

const (
	TypeTask   = store.TypeTask
	TypeMemory = store.TypeMemory
)

// ParseTaskType normalizes a raw task type string and reports whether it is valid.
func ParseTaskType(raw string) (TaskType, bool) {
	return store.ParseTaskType(raw)
}

// ParseProjectCode validates and normalizes a project code (5 ASCII letters, uppercase).
func ParseProjectCode(raw string) (string, error) {
	return store.ParseProjectCode(raw)
}

// Project is a folder in the vault root; its name is the folder name.
type Project = store.Project

// Task is a single task stored in the vault.
type Task = store.Task

// Store reads and writes a vault rooted at Root.
type Store struct {
	Root string
}

var _ store.Store = (*Store)(nil)

// Open returns a Store for root, creating the folder if needed.
func Open(root string) (*Store, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("creating vault %s: %w", root, err)
	}
	return &Store{Root: root}, nil
}

// now is overridable in tests.
var now = func() time.Time { return time.Now().Truncate(time.Second) }

// -----------------------------------------------------------------------------
// Projects
// -----------------------------------------------------------------------------

// projectMeta is the content of <project>/.project.yaml. Unknown keys are ignored.
type projectMeta struct {
	Code        string `yaml:"code"`
	Description string `yaml:"description"`
}

// isProjectDir reports whether a vault entry name is a project folder
// (hidden folders such as .git are not).
func isProjectDir(name string) bool {
	return !strings.HasPrefix(name, ".")
}

// validateName checks that name can be used as a project folder name.
func validateName(name string) error {
	invalid := name == "" || name == "." || name == ".." || !isProjectDir(name) ||
		strings.ContainsAny(name, `/\`) ||
		strings.IndexFunc(name, unicode.IsControl) >= 0
	if invalid {
		return fmt.Errorf("%w: %q", ErrInvalidProjectName, name)
	}
	return nil
}

// findProjectByName finds a project by folder name (case-insensitive).
func (s *Store) findProjectByName(name string) (*Project, error) {
	name = strings.TrimSpace(name)
	if name == "" || !isProjectDir(name) {
		return nil, ErrProjectNotFound
	}
	entries, err := os.ReadDir(s.Root)
	if err != nil {
		return nil, fmt.Errorf("reading vault: %w", err)
	}
	for _, e := range entries {
		if e.IsDir() && isProjectDir(e.Name()) && strings.EqualFold(e.Name(), name) {
			return s.loadProject(e.Name())
		}
	}
	return nil, ErrProjectNotFound
}

// findProjectByCode finds a project by its code (case-insensitive).
func (s *Store) findProjectByCode(code string) (*Project, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, ErrProjectNotFound
	}
	projects, err := s.ListProjects()
	if err != nil {
		return nil, err
	}
	for i := range projects {
		if projects[i].Code != "" && strings.EqualFold(projects[i].Code, code) {
			return &projects[i], nil
		}
	}
	return nil, ErrProjectNotFound
}

// AddProject creates a project folder and its .project.yaml.
func (s *Store) AddProject(code, name, description string) (*Project, error) {
	parsedCode, err := store.ParseProjectCode(code)
	if err != nil {
		return nil, fmt.Errorf("%w: %q", err, code)
	}
	name = strings.TrimSpace(name)
	if err := validateName(name); err != nil {
		return nil, err
	}
	if _, err := s.findProjectByName(name); err == nil {
		return nil, fmt.Errorf("%w: %q", ErrProjectExists, name)
	} else if !errors.Is(err, ErrProjectNotFound) {
		return nil, err
	}
	if _, err := s.findProjectByCode(parsedCode); err == nil {
		return nil, fmt.Errorf("%w: %q", ErrProjectCodeExists, parsedCode)
	} else if !errors.Is(err, ErrProjectNotFound) {
		return nil, err
	}

	dir := filepath.Join(s.Root, name)
	if err := os.Mkdir(dir, 0o755); err != nil {
		if os.IsExist(err) {
			return nil, fmt.Errorf("%w: %q", ErrProjectExists, name)
		}
		return nil, fmt.Errorf("creating project folder: %w", err)
	}
	description = strings.TrimSpace(description)
	err = editYAMLFile(filepath.Join(dir, ProjectFile), "task-cli project settings", func(m *yaml.Node) {
		setMappingValue(m, "code", parsedCode, "!!str")
		if description == "" {
			deleteMappingKey(m, "description")
		} else {
			setMappingValue(m, "description", description, "!!str")
		}
	})
	if err != nil {
		return nil, err
	}
	return &Project{Code: parsedCode, Name: name, Description: description, Path: dir}, nil
}

// ListProjects returns every project folder, sorted by name (case-insensitive).
func (s *Store) ListProjects() ([]Project, error) {
	entries, err := os.ReadDir(s.Root)
	if err != nil {
		return nil, fmt.Errorf("reading vault: %w", err)
	}
	var projects []Project
	for _, e := range entries {
		if !e.IsDir() || !isProjectDir(e.Name()) {
			continue
		}
		p, err := s.loadProject(e.Name())
		if err != nil {
			return nil, err
		}
		projects = append(projects, *p)
	}
	sort.Slice(projects, func(i, j int) bool {
		return strings.ToLower(projects[i].Name) < strings.ToLower(projects[j].Name)
	})
	return projects, nil
}

// GetProject finds a project by name or code (case-insensitive).
func (s *Store) GetProject(ref string) (*Project, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || !isProjectDir(ref) {
		return nil, ErrProjectNotFound
	}
	if p, err := s.findProjectByName(ref); err == nil || !errors.Is(err, ErrProjectNotFound) {
		return p, err
	}
	return s.findProjectByCode(ref)
}

// RenameProject renames the project folder (tasks move with it).
// A case-only change of the name is allowed.
func (s *Store) RenameProject(ref, newName string) (*Project, error) {
	p, err := s.GetProject(ref)
	if err != nil {
		return nil, err
	}
	newName = strings.TrimSpace(newName)
	if err := validateName(newName); err != nil {
		return nil, err
	}
	if newName == p.Name {
		return p, nil
	}
	if other, err := s.findProjectByName(newName); err == nil && other.Path != p.Path {
		return nil, fmt.Errorf("%w: %q", ErrProjectExists, other.Name)
	} else if err != nil && !errors.Is(err, ErrProjectNotFound) {
		return nil, err
	}
	target := filepath.Join(s.Root, newName)
	if err := os.Rename(p.Path, target); err != nil {
		return nil, fmt.Errorf("renaming project folder: %w", err)
	}
	return s.loadProject(newName)
}

// SetProjectCode updates a project's code (validated and normalized to uppercase).
func (s *Store) SetProjectCode(ref, code string) (*Project, error) {
	p, err := s.GetProject(ref)
	if err != nil {
		return nil, err
	}
	parsedCode, err := store.ParseProjectCode(code)
	if err != nil {
		return nil, fmt.Errorf("%w: %q", err, code)
	}
	if other, err := s.findProjectByCode(parsedCode); err == nil && other.Path != p.Path {
		return nil, fmt.Errorf("%w: %q", ErrProjectCodeExists, parsedCode)
	} else if err != nil && !errors.Is(err, ErrProjectNotFound) {
		return nil, err
	}
	err = editYAMLFile(filepath.Join(p.Path, ProjectFile), "task-cli project settings", func(m *yaml.Node) {
		setMappingValue(m, "code", parsedCode, "!!str")
	})
	if err != nil {
		return nil, err
	}
	p.Code = parsedCode
	return p, nil
}

// SetProjectDescription updates (or clears) the project description.
func (s *Store) SetProjectDescription(ref, description string) (*Project, error) {
	p, err := s.GetProject(ref)
	if err != nil {
		return nil, err
	}
	if err := s.setProjectDescription(p, description); err != nil {
		return nil, err
	}
	return p, nil
}

func (s *Store) setProjectDescription(p *Project, description string) error {
	description = strings.TrimSpace(description)
	err := editYAMLFile(filepath.Join(p.Path, ProjectFile), "task-cli project settings", func(m *yaml.Node) {
		if description == "" {
			deleteMappingKey(m, "description")
		} else {
			setMappingValue(m, "description", description, "!!str")
		}
	})
	if err != nil {
		return err
	}
	p.Description = description
	return nil
}

func (s *Store) loadProject(dirName string) (*Project, error) {
	dir := filepath.Join(s.Root, dirName)
	var meta projectMeta
	if err := decodeYAMLFile(filepath.Join(dir, ProjectFile), &meta); err != nil {
		return nil, err
	}
	return &Project{
		Code:        strings.ToUpper(strings.TrimSpace(meta.Code)),
		Name:        dirName,
		Description: strings.TrimSpace(meta.Description),
		Path:        dir,
	}, nil
}

// -----------------------------------------------------------------------------
// Tasks
// -----------------------------------------------------------------------------

var taskFileRe = regexp.MustCompile(`^(\d+)(?:-.*)?\.md$`)

// taskFile is a task location discovered while scanning the vault.
type taskFile struct {
	id      int64
	project string
	path    string
}

// scanTaskFiles lists task files in the vault root and each project folder.
func (s *Store) scanTaskFiles() ([]taskFile, error) {
	return scanTaskFilesIn(s.Root)
}

// scanTaskFilesIn lists task files in base and in its project subfolders.
func scanTaskFilesIn(base string) ([]taskFile, error) {
	var files []taskFile
	collect := func(dir, project string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return fmt.Errorf("reading %s: %w", dir, err)
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			m := taskFileRe.FindStringSubmatch(e.Name())
			if m == nil {
				continue
			}
			id, err := strconv.ParseInt(m[1], 10, 64)
			if err != nil {
				continue
			}
			files = append(files, taskFile{id: id, project: project, path: filepath.Join(dir, e.Name())})
		}
		return nil
	}

	if err := collect(base, ""); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", base, err)
	}
	for _, e := range entries {
		if e.IsDir() && isProjectDir(e.Name()) {
			if err := collect(filepath.Join(base, e.Name()), e.Name()); err != nil {
				return nil, err
			}
		}
	}
	return files, nil
}

func (s *Store) findTaskFile(id int64) (*taskFile, error) {
	files, err := s.scanTaskFiles()
	if err != nil {
		return nil, err
	}
	var found *taskFile
	for i := range files {
		if files[i].id != id {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("duplicate task ID %d: %s and %s", id, found.path, files[i].path)
		}
		found = &files[i]
	}
	if found == nil {
		return nil, ErrTaskNotFound
	}
	return found, nil
}

// nextID returns max(next_id from the vault settings, highest ID on disk + 1).
// The stored counter keeps IDs from being reused after files are deleted;
// the scan keeps it correct if the counter is stale or missing.
func (s *Store) nextID() (int64, error) {
	files, err := s.scanTaskFiles()
	if err != nil {
		return 0, err
	}
	var max int64
	for _, f := range files {
		if f.id > max {
			max = f.id
		}
	}
	settings, err := s.Settings()
	if err != nil {
		return 0, err
	}
	return maxInt64(max+1, settings.NextID), nil
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func loadTask(f taskFile) (*Task, error) {
	data, err := os.ReadFile(f.path)
	if err != nil {
		return nil, fmt.Errorf("reading task %d: %w", f.id, err)
	}
	t, err := store.ParseTaskMarkdown(data)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", f.path, err)
	}
	t.ID = f.id
	t.ProjectName = f.project
	t.Path = f.path
	return t, nil
}

func renderTask(t *Task) ([]byte, error) {
	return store.RenderTaskMarkdown(t)
}

// taskPath builds <vault>/[<project>/]<id>-<slug>.md.
func (s *Store) taskPath(id int64, project, title string) string {
	name := fmt.Sprintf("%04d", id)
	if slug := Slugify(title); slug != "" {
		name += "-" + slug
	}
	return filepath.Join(s.Root, project, name+".md")
}

// saveTask writes the task to its canonical path, moving/renaming the old file if needed.
func (s *Store) saveTask(t *Task) error {
	return s.saveTaskTo(t, s.taskPath(t.ID, t.ProjectName, t.Title))
}

// saveTaskTo writes the task to target and removes its previous file.
func (s *Store) saveTaskTo(t *Task, target string) error {
	data, err := renderTask(t)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", filepath.Dir(target), err)
	}
	if err := writeFileAtomic(target, data); err != nil {
		return err
	}
	if t.Path != "" && t.Path != target {
		if err := os.Remove(t.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("removing old task file: %w", err)
		}
	}
	t.Path = target
	return nil
}

// Add creates a new pending task or memory record. projectName may be empty (vault root).
func (s *Store) Add(title, description, projectName string, priority Priority, taskType TaskType) (*Task, error) {
	if priority == "" {
		priority = PriorityMedium
	}
	if _, ok := ParsePriority(string(priority)); !ok {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPriority, priority)
	}
	if taskType == "" {
		taskType = TypeTask
	}
	parsedType, ok := ParseTaskType(string(taskType))
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrInvalidType, taskType)
	}
	if projectName != "" {
		p, err := s.GetProject(projectName)
		if err != nil {
			return nil, err
		}
		projectName = p.Name
	}
	id, err := s.nextID()
	if err != nil {
		return nil, err
	}
	// Reserve the ID before writing the task: a failed write only burns an ID.
	if err := s.setNextID(id + 1); err != nil {
		return nil, err
	}
	ts := now()
	t := &Task{
		ID:          id,
		ProjectName: projectName,
		Title:       strings.TrimSpace(title),
		Description: strings.TrimSpace(description),
		Type:        parsedType,
		Status:      StatusPending,
		Priority:    priority,
		Recall:      0,
		CreatedAt:   ts,
		UpdatedAt:   ts,
	}
	if err := s.saveTask(t); err != nil {
		return nil, err
	}
	return t, nil
}

// GetTask returns a task by ID.
func (s *Store) GetTask(id int64) (*Task, error) {
	f, err := s.findTaskFile(id)
	if err != nil {
		return nil, err
	}
	return loadTask(*f)
}

// IncrementRecall increments the recall counter for a memory record without modifying UpdatedAt.
// For non-memory tasks, it returns the task unchanged without writing to disk.
func (s *Store) IncrementRecall(id int64) (*Task, error) {
	t, err := s.GetTask(id)
	if err != nil {
		return nil, err
	}
	if t.Type != TypeMemory {
		return t, nil
	}
	t.Recall++
	if err := s.saveTask(t); err != nil {
		return nil, err
	}
	return t, nil
}

// List returns tasks filtered by status, project name, and type (all optional),
// ordered by project name then ID.
func (s *Store) List(statusFilter, projectFilter, typeFilter string) ([]Task, error) {
	var status Status
	if statusFilter != "" {
		var ok bool
		if status, ok = ParseStatus(statusFilter); !ok {
			return nil, fmt.Errorf("%w: %q", ErrInvalidStatus, statusFilter)
		}
	}
	var taskType TaskType
	if typeFilter != "" {
		var ok bool
		if taskType, ok = ParseTaskType(typeFilter); !ok {
			return nil, fmt.Errorf("%w: %q", ErrInvalidType, typeFilter)
		}
	}
	resolvedProject := strings.TrimSpace(projectFilter)
	if resolvedProject != "" {
		if p, err := s.GetProject(resolvedProject); err == nil {
			resolvedProject = p.Name
		} else if !errors.Is(err, ErrProjectNotFound) {
			return nil, err
		}
	}
	files, err := s.scanTaskFiles()
	if err != nil {
		return nil, err
	}
	var tasks []Task
	for _, f := range files {
		if resolvedProject != "" && !strings.EqualFold(f.project, resolvedProject) {
			continue
		}
		t, err := loadTask(f)
		if err != nil {
			return nil, err
		}
		if status != "" && t.Status != status {
			continue
		}
		if taskType != "" && t.Type != taskType {
			continue
		}
		tasks = append(tasks, *t)
	}
	sort.SliceStable(tasks, func(i, j int) bool {
		pi, pj := strings.ToLower(tasks[i].ProjectName), strings.ToLower(tasks[j].ProjectName)
		if pi != pj {
			return pi < pj
		}
		return tasks[i].ID < tasks[j].ID
	})
	return tasks, nil
}

// UpdateTask applies fn to a task and saves it.
func (s *Store) UpdateTask(id int64, fn func(t *Task) error) (*Task, error) {
	t, err := s.GetTask(id)
	if err != nil {
		return nil, err
	}
	if err := fn(t); err != nil {
		return nil, err
	}
	if _, ok := ParsePriority(string(t.Priority)); !ok {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPriority, t.Priority)
	}
	if _, ok := ParseStatus(string(t.Status)); !ok {
		return nil, fmt.Errorf("%w: %q", ErrInvalidStatus, t.Status)
	}
	if t.Type == "" {
		t.Type = TypeTask
	}
	parsedType, ok := ParseTaskType(string(t.Type))
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrInvalidType, t.Type)
	}
	t.Type = parsedType
	if t.Recall < 0 {
		return nil, fmt.Errorf("%w: %d", ErrInvalidRecall, t.Recall)
	}
	if t.ProjectName != "" {
		p, err := s.GetProject(t.ProjectName)
		if err != nil {
			return nil, err
		}
		t.ProjectName = p.Name
	}
	t.UpdatedAt = now()
	if err := s.saveTask(t); err != nil {
		return nil, err
	}
	return t, nil
}

// SetStatus changes the status of a task.
func (s *Store) SetStatus(id int64, status Status) (*Task, error) {
	parsed, ok := ParseStatus(string(status))
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrInvalidStatus, status)
	}
	return s.UpdateTask(id, func(t *Task) error {
		t.Status = parsed
		return nil
	})
}

// Delete permanently removes a task file from the vault.
func (s *Store) Delete(id int64) error {
	f, err := s.findTaskFile(id)
	if err != nil {
		return err
	}
	if err := os.Remove(f.path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrTaskNotFound
		}
		return fmt.Errorf("deleting task %d: %w", id, err)
	}
	return nil
}

// -----------------------------------------------------------------------------
// Helpers
// -----------------------------------------------------------------------------

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

var accentReplacer = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i",
	"ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u",
	"ç", "c", "ñ", "n",
)

const maxSlugLen = 50

// Slugify turns a title into a lowercase ASCII file-name fragment.
func Slugify(title string) string {
	s := accentReplacer.Replace(strings.ToLower(title))
	var b strings.Builder
	dash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > maxSlugLen {
		// Cut at a word boundary when possible.
		cut := slug[:maxSlugLen+1]
		if i := strings.LastIndexByte(cut, '-'); i > 0 {
			slug = cut[:i]
		} else {
			slug = slug[:maxSlugLen]
		}
	}
	return slug
}
