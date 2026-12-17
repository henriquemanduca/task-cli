// Package pocketbase implements store.Store backed by a PocketBase (v0.23+)
// instance over its HTTP REST API using token authentication and lazy
// collection auto-setup.
package pocketbase

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"task-cli/internal/store"
)

const (
	projectsCollection    = "projects"
	tasksCollection       = "tasks"
	defaultPerPage        = 500
	maxSeqRetries         = 3
	DefaultDescriptionMax = 50000
)

// Store implements store.Store against a PocketBase server.
type Store struct {
	baseURL        string
	token          string
	httpClient     *http.Client
	schemaEnsured  bool
	descriptionMax int
}

// Option configures a PocketBase Store.
type Option func(*Store)

// WithDescriptionMax configures the maximum character length for task
// descriptions when creating or syncing the PocketBase tasks collection.
func WithDescriptionMax(max int) Option {
	return func(s *Store) {
		if max > 0 {
			s.descriptionMax = max
		}
	}
}

var _ store.Store = (*Store)(nil)

// Open returns a PocketBase Store configured with baseURL and auth token.
func Open(baseURL, token string, opts ...Option) (*Store, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	token = strings.TrimSpace(token)
	if baseURL == "" {
		return nil, errors.New("pocketbase URL is required")
	}
	if token == "" {
		return nil, errors.New("pocketbase token is required")
	}
	s := &Store{
		baseURL:        baseURL,
		token:          token,
		httpClient:     &http.Client{Timeout: 15 * time.Second},
		descriptionMax: DefaultDescriptionMax,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s, nil
}

// -----------------------------------------------------------------------------
// Wire types
// -----------------------------------------------------------------------------

type pbError struct {
	Status  int                       `json:"status"`
	Message string                    `json:"message"`
	Data    map[string]map[string]any `json:"data"`
}

func (e *pbError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("pocketbase error (%d): %s", e.Status, e.Message)
	}
	return fmt.Sprintf("pocketbase HTTP error %d", e.Status)
}

func (e *pbError) hasFieldError(field string) bool {
	if e == nil || e.Data == nil {
		return false
	}
	_, ok := e.Data[field]
	return ok
}

type listResponse[T any] struct {
	Page       int `json:"page"`
	PerPage    int `json:"perPage"`
	TotalItems int `json:"totalItems"`
	TotalPages int `json:"totalPages"`
	Items      []T `json:"items"`
}

type projectRecord struct {
	ID          string `json:"id"`
	Code        string `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Created     string `json:"created"`
	Updated     string `json:"updated"`
}

type taskRecord struct {
	ID          string `json:"id"`
	Seq         int64  `json:"seq"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Type        string `json:"type"`
	Status      string `json:"status"`
	Priority    string `json:"priority"`
	Recall      int    `json:"recall"`
	Project     string `json:"project"`
	Created     string `json:"created"`
	Updated     string `json:"updated"`
	Expand      struct {
		Project *projectRecord `json:"project"`
	} `json:"expand"`
}

type collectionRecord struct {
	ID     string           `json:"id"`
	Name   string           `json:"name"`
	Fields []map[string]any `json:"fields,omitempty"`
}

// -----------------------------------------------------------------------------
// HTTP & Lazy Auto-Setup
// -----------------------------------------------------------------------------

func (s *Store) authHeader() string {
	if strings.HasPrefix(strings.ToLower(s.token), "bearer ") {
		return s.token
	}
	return "Bearer " + s.token
}

func (s *Store) doRaw(method, path string, query url.Values, body any, out any) error {
	endpoint := s.baseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}

	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encoding request body: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequest(method, endpoint, bodyReader)
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Authorization", s.authHeader())
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("pocketbase request failed: %w", err)
	}
	defer resp.Body.Close()

	respData, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("reading pocketbase response: %w", err)
	}

	if resp.StatusCode >= 400 {
		apiErr := &pbError{Status: resp.StatusCode}
		_ = json.Unmarshal(respData, apiErr)
		if apiErr.Status == 0 {
			apiErr.Status = resp.StatusCode
		}
		return apiErr
	}

	if out != nil && len(respData) > 0 {
		if err := json.Unmarshal(respData, out); err != nil {
			return fmt.Errorf("decoding pocketbase response: %w", err)
		}
	}
	return nil
}

// doRecord executes a record API request with lazy schema auto-setup.
// On the first 404 before schema is verified, it ensures the projects and
// tasks collections exist and retries the request once.
func (s *Store) doRecord(method, path string, query url.Values, body any, out any) error {
	err := s.doRaw(method, path, query, body, out)
	if err == nil {
		return nil
	}
	var apiErr *pbError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound && !s.schemaEnsured {
		if setupErr := s.ensureSchema(); setupErr != nil {
			return setupErr
		}
		return s.doRaw(method, path, query, body, out)
	}
	return err
}

func (s *Store) ensureSchema() error {
	projID, err := s.ensureProjectsCollection()
	if err != nil {
		return err
	}
	if err := s.ensureTasksCollection(projID); err != nil {
		return err
	}
	s.schemaEnsured = true
	return nil
}

func (s *Store) ensureProjectsCollection() (string, error) {
	var col collectionRecord
	err := s.doRaw(http.MethodGet, "/api/collections/"+projectsCollection, nil, nil, &col)
	if err == nil {
		return col.ID, nil
	}
	var apiErr *pbError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
		return "", wrapSetupError(err)
	}

	payload := map[string]any{
		"name": projectsCollection,
		"type": "base",
		"fields": []map[string]any{
			{"name": "code", "type": "text", "required": true, "min": 5, "max": 5, "pattern": "^[A-Z]{5}$"},
			{"name": "name", "type": "text", "required": true},
			{"name": "description", "type": "text"},
			{"name": "created", "type": "autodate", "onCreate": true, "onUpdate": false},
			{"name": "updated", "type": "autodate", "onCreate": true, "onUpdate": true},
		},
		"indexes": []string{
			"CREATE UNIQUE INDEX idx_projects_code ON projects (code COLLATE NOCASE)",
			"CREATE UNIQUE INDEX idx_projects_name ON projects (name COLLATE NOCASE)",
		},
	}
	if err := s.doRaw(http.MethodPost, "/api/collections", nil, payload, &col); err != nil {
		return "", wrapSetupError(err)
	}
	return col.ID, nil
}

func (s *Store) ensureTasksCollection(projectsCollectionID string) error {
	var col collectionRecord
	err := s.doRaw(http.MethodGet, "/api/collections/"+tasksCollection, nil, nil, &col)
	if err == nil {
		return nil
	}
	var apiErr *pbError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
		return wrapSetupError(err)
	}

	payload := map[string]any{
		"name": tasksCollection,
		"type": "base",
		"fields": []map[string]any{
			{"name": "seq", "type": "number", "required": true, "onlyInt": true, "min": 1},
			{"name": "title", "type": "text", "required": true},
			{"name": "description", "type": "text", "max": s.descriptionMax},
			{
				"name":      "type",
				"type":      "select",
				"required":  true,
				"maxSelect": 1,
				"values": []string{
					string(store.TypeTask),
					string(store.TypeMemory),
				},
			},
			{
				"name":      "status",
				"type":      "select",
				"required":  true,
				"maxSelect": 1,
				"values": []string{
					string(store.StatusPending),
					string(store.StatusInProgress),
					string(store.StatusDone),
				},
			},
			{
				"name":      "priority",
				"type":      "select",
				"required":  true,
				"maxSelect": 1,
				"values": []string{
					string(store.PriorityLow),
					string(store.PriorityMedium),
					string(store.PriorityHigh),
					string(store.PriorityUrgent),
				},
			},
			{"name": "recall", "type": "number", "onlyInt": true, "min": 0},
			{
				"name":          "project",
				"type":          "relation",
				"collectionId":  projectsCollectionID,
				"maxSelect":     1,
				"cascadeDelete": false,
			},
			{"name": "created", "type": "autodate", "onCreate": true, "onUpdate": false},
			{"name": "updated", "type": "autodate", "onCreate": true, "onUpdate": true},
		},
		"indexes": []string{
			"CREATE UNIQUE INDEX idx_tasks_seq ON tasks (seq)",
		},
	}
	if err := s.doRaw(http.MethodPost, "/api/collections", nil, payload, &col); err != nil {
		return wrapSetupError(err)
	}
	return nil
}

func (s *Store) syncTasksDescriptionMax() (bool, error) {
	var col collectionRecord
	if err := s.doRaw(http.MethodGet, "/api/collections/"+tasksCollection, nil, nil, &col); err != nil {
		return false, wrapSetupError(err)
	}
	if len(col.Fields) == 0 {
		return false, nil
	}
	updated := false
	for _, f := range col.Fields {
		if name, _ := f["name"].(string); name == "description" {
			cur, _ := f["max"].(float64)
			effective := int(cur)
			if effective == 0 {
				effective = 5000 // PocketBase default when max is 0/unset
			}
			if effective >= s.descriptionMax {
				return false, nil
			}
			f["max"] = s.descriptionMax
			updated = true
			break
		}
	}
	if !updated {
		return false, nil
	}
	if err := s.doRaw(http.MethodPatch, "/api/collections/"+tasksCollection, nil, map[string]any{"fields": col.Fields}, &col); err != nil {
		return false, wrapSetupError(err)
	}
	return true, nil
}

func (s *Store) doTaskWrite(method, path string, query url.Values, payload map[string]any, description string, out any) error {
	err := s.doRecord(method, path, query, payload, out)
	if err == nil {
		return nil
	}
	var apiErr *pbError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest && apiErr.hasFieldError("description") &&
		s.descriptionMax > 0 && utf8.RuneCountInString(description) <= s.descriptionMax {
		updated, syncErr := s.syncTasksDescriptionMax()
		if syncErr != nil {
			return fmt.Errorf("%w (failed to update tasks.description max to %d: %v)", err, s.descriptionMax, syncErr)
		}
		if updated {
			return s.doRecord(method, path, query, payload, out)
		}
	}
	return err
}

func wrapSetupError(err error) error {
	var apiErr *pbError
	if errors.As(err, &apiErr) && (apiErr.Status == http.StatusUnauthorized || apiErr.Status == http.StatusForbidden) {
		return fmt.Errorf("pocketbase auto-setup requires a superuser token: %w", err)
	}
	return fmt.Errorf("pocketbase auto-setup failed: %w", err)
}

// -----------------------------------------------------------------------------
// Projects
// -----------------------------------------------------------------------------

func (s *Store) listProjectRecords() ([]projectRecord, error) {
	var all []projectRecord
	for page := 1; ; page++ {
		q := url.Values{
			"page":    {fmt.Sprintf("%d", page)},
			"perPage": {fmt.Sprintf("%d", defaultPerPage)},
		}
		var resp listResponse[projectRecord]
		if err := s.doRecord(http.MethodGet, "/api/collections/"+projectsCollection+"/records", q, nil, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Items...)
		if page >= resp.TotalPages || len(resp.Items) == 0 {
			break
		}
	}
	return all, nil
}

func (s *Store) findProjectRecord(ref string) (*projectRecord, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, ".") {
		return nil, store.ErrProjectNotFound
	}
	recs, err := s.listProjectRecords()
	if err != nil {
		return nil, err
	}
	for i := range recs {
		if strings.EqualFold(recs[i].Name, ref) {
			return &recs[i], nil
		}
	}
	for i := range recs {
		if recs[i].Code != "" && strings.EqualFold(recs[i].Code, ref) {
			return &recs[i], nil
		}
	}
	return nil, store.ErrProjectNotFound
}

func projectFromRecord(r projectRecord) *store.Project {
	return &store.Project{
		Code:        strings.ToUpper(strings.TrimSpace(r.Code)),
		Name:        strings.TrimSpace(r.Name),
		Description: strings.TrimSpace(r.Description),
	}
}

// AddProject creates a new project record.
func (s *Store) AddProject(code, name, description string) (*store.Project, error) {
	parsedCode, err := store.ParseProjectCode(code)
	if err != nil {
		return nil, fmt.Errorf("%w: %q", err, code)
	}
	name = strings.TrimSpace(name)
	if err := store.ValidateProjectName(name); err != nil {
		return nil, fmt.Errorf("%w: %q", err, name)
	}
	recs, err := s.listProjectRecords()
	if err != nil {
		return nil, err
	}
	for _, r := range recs {
		if strings.EqualFold(r.Name, name) {
			return nil, fmt.Errorf("%w: %q", store.ErrProjectExists, name)
		}
		if r.Code != "" && strings.EqualFold(r.Code, parsedCode) {
			return nil, fmt.Errorf("%w: %q", store.ErrProjectCodeExists, parsedCode)
		}
	}

	payload := map[string]any{
		"code":        parsedCode,
		"name":        name,
		"description": strings.TrimSpace(description),
	}
	var created projectRecord
	if err := s.doRecord(http.MethodPost, "/api/collections/"+projectsCollection+"/records", nil, payload, &created); err != nil {
		var apiErr *pbError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest {
			if apiErr.hasFieldError("code") {
				return nil, fmt.Errorf("%w: %q", store.ErrProjectCodeExists, parsedCode)
			}
			if apiErr.hasFieldError("name") {
				return nil, fmt.Errorf("%w: %q", store.ErrProjectExists, name)
			}
		}
		return nil, err
	}
	return projectFromRecord(created), nil
}

// ListProjects returns all projects sorted case-insensitively by name.
func (s *Store) ListProjects() ([]store.Project, error) {
	recs, err := s.listProjectRecords()
	if err != nil {
		return nil, err
	}
	projects := make([]store.Project, 0, len(recs))
	for _, r := range recs {
		projects = append(projects, *projectFromRecord(r))
	}
	sort.Slice(projects, func(i, j int) bool {
		return strings.ToLower(projects[i].Name) < strings.ToLower(projects[j].Name)
	})
	return projects, nil
}

// GetProject finds a project by name or code (case-insensitive).
func (s *Store) GetProject(ref string) (*store.Project, error) {
	rec, err := s.findProjectRecord(ref)
	if err != nil {
		return nil, err
	}
	return projectFromRecord(*rec), nil
}

// RenameProject renames an existing project. Case-only renames are allowed.
func (s *Store) RenameProject(ref, newName string) (*store.Project, error) {
	rec, err := s.findProjectRecord(ref)
	if err != nil {
		return nil, err
	}
	newName = strings.TrimSpace(newName)
	if err := store.ValidateProjectName(newName); err != nil {
		return nil, fmt.Errorf("%w: %q", err, newName)
	}
	if newName == rec.Name {
		return projectFromRecord(*rec), nil
	}
	recs, err := s.listProjectRecords()
	if err != nil {
		return nil, err
	}
	for _, other := range recs {
		if other.ID != rec.ID && strings.EqualFold(other.Name, newName) {
			return nil, fmt.Errorf("%w: %q", store.ErrProjectExists, other.Name)
		}
	}

	var updated projectRecord
	payload := map[string]any{"name": newName}
	if err := s.doRecord(http.MethodPatch, "/api/collections/"+projectsCollection+"/records/"+rec.ID, nil, payload, &updated); err != nil {
		return nil, err
	}
	return projectFromRecord(updated), nil
}

// SetProjectCode updates a project's code (validated and normalized to uppercase).
func (s *Store) SetProjectCode(ref, code string) (*store.Project, error) {
	rec, err := s.findProjectRecord(ref)
	if err != nil {
		return nil, err
	}
	parsedCode, err := store.ParseProjectCode(code)
	if err != nil {
		return nil, fmt.Errorf("%w: %q", err, code)
	}
	recs, err := s.listProjectRecords()
	if err != nil {
		return nil, err
	}
	for _, other := range recs {
		if other.ID != rec.ID && other.Code != "" && strings.EqualFold(other.Code, parsedCode) {
			return nil, fmt.Errorf("%w: %q", store.ErrProjectCodeExists, parsedCode)
		}
	}

	var updated projectRecord
	payload := map[string]any{"code": parsedCode}
	if err := s.doRecord(http.MethodPatch, "/api/collections/"+projectsCollection+"/records/"+rec.ID, nil, payload, &updated); err != nil {
		var apiErr *pbError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest && apiErr.hasFieldError("code") {
			return nil, fmt.Errorf("%w: %q", store.ErrProjectCodeExists, parsedCode)
		}
		return nil, err
	}
	return projectFromRecord(updated), nil
}

// SetProjectDescription updates (or clears) a project's description.
func (s *Store) SetProjectDescription(ref, description string) (*store.Project, error) {
	rec, err := s.findProjectRecord(ref)
	if err != nil {
		return nil, err
	}
	var updated projectRecord
	payload := map[string]any{"description": strings.TrimSpace(description)}
	if err := s.doRecord(http.MethodPatch, "/api/collections/"+projectsCollection+"/records/"+rec.ID, nil, payload, &updated); err != nil {
		return nil, err
	}
	return projectFromRecord(updated), nil
}

// -----------------------------------------------------------------------------
// Tasks
// -----------------------------------------------------------------------------

func (s *Store) nextSeq() (int64, error) {
	q := url.Values{
		"sort":    {"-seq"},
		"perPage": {"1"},
		"fields":  {"seq"},
	}
	var resp listResponse[struct {
		Seq int64 `json:"seq"`
	}]
	if err := s.doRecord(http.MethodGet, "/api/collections/"+tasksCollection+"/records", q, nil, &resp); err != nil {
		return 0, err
	}
	if len(resp.Items) == 0 {
		return 1, nil
	}
	return resp.Items[0].Seq + 1, nil
}

func (s *Store) findTaskRecord(seq int64) (*taskRecord, error) {
	q := url.Values{
		"filter":  {fmt.Sprintf("seq = %d", seq)},
		"expand":  {"project"},
		"perPage": {"1"},
	}
	var resp listResponse[taskRecord]
	if err := s.doRecord(http.MethodGet, "/api/collections/"+tasksCollection+"/records", q, nil, &resp); err != nil {
		return nil, err
	}
	if len(resp.Items) == 0 {
		return nil, store.ErrTaskNotFound
	}
	return &resp.Items[0], nil
}

func taskFromRecord(r taskRecord) *store.Task {
	recall := r.Recall
	if recall < 0 {
		recall = 0
	}
	t := &store.Task{
		ID:          r.Seq,
		Title:       strings.TrimSpace(r.Title),
		Description: strings.TrimSpace(r.Description),
		Type:        store.TypeTask,
		Status:      store.StatusPending,
		Priority:    store.PriorityMedium,
		Recall:      recall,
		CreatedAt:   parsePBTime(r.Created),
		UpdatedAt:   parsePBTime(r.Updated),
	}
	if tt, ok := store.ParseTaskType(r.Type); ok {
		t.Type = tt
	}
	if st, ok := store.ParseStatus(r.Status); ok {
		t.Status = st
	}
	if pr, ok := store.ParsePriority(r.Priority); ok {
		t.Priority = pr
	}
	if r.Expand.Project != nil {
		t.ProjectName = strings.TrimSpace(r.Expand.Project.Name)
	}
	return t
}

// Add creates a new pending task or memory record with an auto-incremented seq number.
func (s *Store) Add(title, description, projectName string, priority store.Priority, taskType store.TaskType) (*store.Task, error) {
	if priority == "" {
		priority = store.PriorityMedium
	}
	if _, ok := store.ParsePriority(string(priority)); !ok {
		return nil, fmt.Errorf("%w: %q", store.ErrInvalidPriority, priority)
	}
	if taskType == "" {
		taskType = store.TypeTask
	}
	parsedType, ok := store.ParseTaskType(string(taskType))
	if !ok {
		return nil, fmt.Errorf("%w: %q", store.ErrInvalidType, taskType)
	}

	var projectID string
	var canonicalProject string
	if strings.TrimSpace(projectName) != "" {
		p, err := s.findProjectRecord(projectName)
		if err != nil {
			return nil, err
		}
		projectID = p.ID
		canonicalProject = p.Name
	}

	trimmedDesc := strings.TrimSpace(description)
	var lastErr error
	for attempt := 0; attempt < maxSeqRetries; attempt++ {
		seq, err := s.nextSeq()
		if err != nil {
			return nil, err
		}
		payload := map[string]any{
			"seq":         seq,
			"title":       strings.TrimSpace(title),
			"description": trimmedDesc,
			"type":        string(parsedType),
			"status":      string(store.StatusPending),
			"priority":    string(priority),
			"recall":      0,
			"project":     projectID,
		}
		q := url.Values{"expand": {"project"}}
		var created taskRecord
		err = s.doTaskWrite(http.MethodPost, "/api/collections/"+tasksCollection+"/records", q, payload, trimmedDesc, &created)
		if err == nil {
			t := taskFromRecord(created)
			if t.ProjectName == "" && canonicalProject != "" {
				t.ProjectName = canonicalProject
			}
			return t, nil
		}
		var apiErr *pbError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest && apiErr.hasFieldError("seq") {
			lastErr = err
			continue
		}
		return nil, err
	}
	return nil, fmt.Errorf("failed to allocate unique task seq after %d attempts: %w", maxSeqRetries, lastErr)
}

// GetTask returns a task by seq ID.
func (s *Store) GetTask(id int64) (*store.Task, error) {
	rec, err := s.findTaskRecord(id)
	if err != nil {
		return nil, err
	}
	return taskFromRecord(*rec), nil
}

// IncrementRecall increments the recall counter for a memory record in PocketBase.
// For non-memory tasks, it returns the task unchanged without sending a PATCH request.
func (s *Store) IncrementRecall(id int64) (*store.Task, error) {
	rec, err := s.findTaskRecord(id)
	if err != nil {
		return nil, err
	}
	t := taskFromRecord(*rec)
	if t.Type != store.TypeMemory {
		return t, nil
	}
	payload := map[string]any{
		"recall": t.Recall + 1,
	}
	q := url.Values{"expand": {"project"}}
	var updated taskRecord
	if err := s.doRecord(http.MethodPatch, "/api/collections/"+tasksCollection+"/records/"+rec.ID, q, payload, &updated); err != nil {
		return nil, err
	}
	return taskFromRecord(updated), nil
}

// List returns tasks filtered by status, project name, and type (all optional),
// ordered by project name (case-insensitive) then ID.
func (s *Store) List(statusFilter, projectFilter, typeFilter string) ([]store.Task, error) {
	var status store.Status
	if statusFilter != "" {
		var ok bool
		if status, ok = store.ParseStatus(statusFilter); !ok {
			return nil, fmt.Errorf("%w: %q", store.ErrInvalidStatus, statusFilter)
		}
	}
	var taskType store.TaskType
	if typeFilter != "" {
		var ok bool
		if taskType, ok = store.ParseTaskType(typeFilter); !ok {
			return nil, fmt.Errorf("%w: %q", store.ErrInvalidType, typeFilter)
		}
	}

	var tasks []store.Task
	projectFilter = strings.TrimSpace(projectFilter)
	if projectFilter != "" {
		if p, err := s.findProjectRecord(projectFilter); err == nil {
			projectFilter = p.Name
		} else if !errors.Is(err, store.ErrProjectNotFound) {
			return nil, err
		}
	}
	for page := 1; ; page++ {
		q := url.Values{
			"expand":  {"project"},
			"page":    {fmt.Sprintf("%d", page)},
			"perPage": {fmt.Sprintf("%d", defaultPerPage)},
		}
		if status != "" {
			q.Set("filter", fmt.Sprintf(`status = "%s"`, string(status)))
		}
		var resp listResponse[taskRecord]
		if err := s.doRecord(http.MethodGet, "/api/collections/"+tasksCollection+"/records", q, nil, &resp); err != nil {
			return nil, err
		}
		for _, r := range resp.Items {
			t := taskFromRecord(r)
			if projectFilter != "" && !strings.EqualFold(t.ProjectName, projectFilter) {
				continue
			}
			if taskType != "" && t.Type != taskType {
				continue
			}
			tasks = append(tasks, *t)
		}
		if page >= resp.TotalPages || len(resp.Items) == 0 {
			break
		}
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

// UpdateTask applies fn to a task and persists the changes.
func (s *Store) UpdateTask(id int64, fn func(t *store.Task) error) (*store.Task, error) {
	rec, err := s.findTaskRecord(id)
	if err != nil {
		return nil, err
	}
	t := taskFromRecord(*rec)
	if err := fn(t); err != nil {
		return nil, err
	}
	if _, ok := store.ParsePriority(string(t.Priority)); !ok {
		return nil, fmt.Errorf("%w: %q", store.ErrInvalidPriority, t.Priority)
	}
	if _, ok := store.ParseStatus(string(t.Status)); !ok {
		return nil, fmt.Errorf("%w: %q", store.ErrInvalidStatus, t.Status)
	}
	if t.Type == "" {
		t.Type = store.TypeTask
	}
	parsedType, ok := store.ParseTaskType(string(t.Type))
	if !ok {
		return nil, fmt.Errorf("%w: %q", store.ErrInvalidType, t.Type)
	}
	t.Type = parsedType
	if t.Recall < 0 {
		return nil, fmt.Errorf("%w: %d", store.ErrInvalidRecall, t.Recall)
	}

	var projectID string
	var canonicalProject string
	if strings.TrimSpace(t.ProjectName) != "" {
		p, err := s.findProjectRecord(t.ProjectName)
		if err != nil {
			return nil, err
		}
		projectID = p.ID
		canonicalProject = p.Name
	}

	trimmedDesc := strings.TrimSpace(t.Description)
	payload := map[string]any{
		"title":       strings.TrimSpace(t.Title),
		"description": trimmedDesc,
		"type":        string(t.Type),
		"status":      string(t.Status),
		"priority":    string(t.Priority),
		"recall":      t.Recall,
		"project":     projectID,
	}
	q := url.Values{"expand": {"project"}}
	var updated taskRecord
	if err := s.doTaskWrite(http.MethodPatch, "/api/collections/"+tasksCollection+"/records/"+rec.ID, q, payload, trimmedDesc, &updated); err != nil {
		return nil, err
	}
	res := taskFromRecord(updated)
	if res.ProjectName == "" && canonicalProject != "" {
		res.ProjectName = canonicalProject
	}
	return res, nil
}

// SetStatus changes the status of a task.
func (s *Store) SetStatus(id int64, status store.Status) (*store.Task, error) {
	parsed, ok := store.ParseStatus(string(status))
	if !ok {
		return nil, fmt.Errorf("%w: %q", store.ErrInvalidStatus, status)
	}
	return s.UpdateTask(id, func(t *store.Task) error {
		t.Status = parsed
		return nil
	})
}

// Delete permanently deletes a task record by seq ID.
func (s *Store) Delete(id int64) error {
	rec, err := s.findTaskRecord(id)
	if err != nil {
		return err
	}
	return s.doRecord(http.MethodDelete, "/api/collections/"+tasksCollection+"/records/"+rec.ID, nil, nil, nil)
}

func parsePBTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999Z07:00",
		"2006-01-02 15:04:05.999Z",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05Z",
	}
	for _, layout := range layouts {
		if ts, err := time.Parse(layout, raw); err == nil {
			return ts
		}
	}
	return time.Time{}
}
