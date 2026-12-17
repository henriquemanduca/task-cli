package pocketbase

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"task-cli/internal/store"
)

// fakePB is an in-memory PocketBase v0.23+ HTTP server for unit tests.
type fakePB struct {
	mu               sync.Mutex
	token            string
	allowSetup       bool
	collections      map[string]collectionRecord
	collectionSchema map[string]map[string]any
	projects         map[string]projectRecord
	tasks            map[string]taskRecord
	nextRecID        int
	seqConflictRem   int // number of times POST /tasks returns a seq unique conflict
	createdCols      []string
	patchTaskCalls   int
	patchColCalls    int
}

func newFakePB(token string, preCreateCollections bool) *fakePB {
	f := &fakePB{
		token:            token,
		allowSetup:       true,
		collections:      make(map[string]collectionRecord),
		collectionSchema: make(map[string]map[string]any),
		projects:         make(map[string]projectRecord),
		tasks:            make(map[string]taskRecord),
	}
	if preCreateCollections {
		f.collections[projectsCollection] = collectionRecord{ID: "pbc_projects", Name: projectsCollection}
		f.collections[tasksCollection] = collectionRecord{
			ID:   "pbc_tasks",
			Name: tasksCollection,
			Fields: []map[string]any{
				{"name": "seq", "type": "number", "required": true},
				{"name": "title", "type": "text", "required": true},
				{"name": "description", "type": "text", "max": float64(0)},
			},
		}
	}
	return f
}

func (f *fakePB) taskDescriptionMax() int {
	col, ok := f.collections[tasksCollection]
	if !ok {
		return 5000
	}
	for _, field := range col.Fields {
		if name, _ := field["name"].(string); name == "description" {
			if m, ok := field["max"].(float64); ok && int(m) > 0 {
				return int(m)
			}
		}
	}
	return 5000
}

func (f *fakePB) newID(prefix string) string {
	f.nextRecID++
	return fmt.Sprintf("%s_%04d", prefix, f.nextRecID)
}

func (f *fakePB) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if r.Header.Get("Authorization") != "Bearer "+f.token {
		writePBError(w, http.StatusUnauthorized, "invalid token", nil)
		return
	}

	path := r.URL.Path
	switch {
	case path == "/api/collections" && r.Method == http.MethodPost:
		if !f.allowSetup {
			writePBError(w, http.StatusForbidden, "only superusers can perform this action", nil)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writePBError(w, http.StatusBadRequest, "bad json", nil)
			return
		}
		name, _ := body["name"].(string)
		var fields []map[string]any
		if rawFields, ok := body["fields"].([]any); ok {
			for _, rf := range rawFields {
				if fm, ok := rf.(map[string]any); ok {
					fields = append(fields, fm)
				}
			}
		}
		col := collectionRecord{ID: "pbc_" + name, Name: name, Fields: fields}
		f.collections[name] = col
		f.collectionSchema[name] = body
		f.createdCols = append(f.createdCols, name)
		writeJSON(w, http.StatusOK, col)

	case strings.HasPrefix(path, "/api/collections/") && !strings.Contains(strings.TrimPrefix(path, "/api/collections/"), "/"):
		if !f.allowSetup {
			writePBError(w, http.StatusForbidden, "only superusers can perform this action", nil)
			return
		}
		name := strings.TrimPrefix(path, "/api/collections/")
		col, ok := f.collections[name]
		if !ok {
			writePBError(w, http.StatusNotFound, "The requested resource wasn't found.", nil)
			return
		}
		if r.Method == http.MethodPatch {
			f.patchColCalls++
			var body struct {
				Fields []map[string]any `json:"fields"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				writePBError(w, http.StatusBadRequest, "bad json", nil)
				return
			}
			if body.Fields != nil {
				col.Fields = body.Fields
			}
			f.collections[name] = col
		}
		writeJSON(w, http.StatusOK, col)

	case path == "/api/collections/projects/records":
		if _, ok := f.collections[projectsCollection]; !ok {
			writePBError(w, http.StatusNotFound, "Missing collection context.", nil)
			return
		}
		f.handleProjects(w, r)

	case strings.HasPrefix(path, "/api/collections/projects/records/"):
		if _, ok := f.collections[projectsCollection]; !ok {
			writePBError(w, http.StatusNotFound, "Missing collection context.", nil)
			return
		}
		id := strings.TrimPrefix(path, "/api/collections/projects/records/")
		f.handleProjectByID(w, r, id)

	case path == "/api/collections/tasks/records":
		if _, ok := f.collections[tasksCollection]; !ok {
			writePBError(w, http.StatusNotFound, "Missing collection context.", nil)
			return
		}
		f.handleTasks(w, r)

	case strings.HasPrefix(path, "/api/collections/tasks/records/"):
		if _, ok := f.collections[tasksCollection]; !ok {
			writePBError(w, http.StatusNotFound, "Missing collection context.", nil)
			return
		}
		id := strings.TrimPrefix(path, "/api/collections/tasks/records/")
		f.handleTaskByID(w, r, id)

	default:
		writePBError(w, http.StatusNotFound, "not found", nil)
	}
}

func (f *fakePB) handleProjects(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		items := make([]projectRecord, 0, len(f.projects))
		for _, p := range f.projects {
			items = append(items, p)
		}
		writeJSON(w, http.StatusOK, listResponse[projectRecord]{
			Page: 1, PerPage: 500, TotalItems: len(items), TotalPages: 1, Items: items,
		})
	case http.MethodPost:
		var body struct {
			Code        string `json:"code"`
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, p := range f.projects {
			if strings.EqualFold(p.Name, body.Name) {
				writePBError(w, http.StatusBadRequest, "Failed to create record.", map[string]map[string]any{
					"name": {"code": "validation_not_unique"},
				})
				return
			}
			if body.Code != "" && strings.EqualFold(p.Code, body.Code) {
				writePBError(w, http.StatusBadRequest, "Failed to create record.", map[string]map[string]any{
					"code": {"code": "validation_not_unique"},
				})
				return
			}
		}
		ts := time.Now().UTC().Format("2006-01-02 15:04:05.000Z")
		rec := projectRecord{
			ID:          f.newID("prj"),
			Code:        body.Code,
			Name:        body.Name,
			Description: body.Description,
			Created:     ts,
			Updated:     ts,
		}
		f.projects[rec.ID] = rec
		writeJSON(w, http.StatusOK, rec)
	}
}

func (f *fakePB) handleProjectByID(w http.ResponseWriter, r *http.Request, id string) {
	rec, ok := f.projects[id]
	if !ok {
		writePBError(w, http.StatusNotFound, "not found", nil)
		return
	}
	if r.Method == http.MethodPatch {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if code, ok := body["code"].(string); ok {
			for otherID, p := range f.projects {
				if otherID != id && p.Code != "" && strings.EqualFold(p.Code, code) {
					writePBError(w, http.StatusBadRequest, "Failed to update record.", map[string]map[string]any{
						"code": {"code": "validation_not_unique"},
					})
					return
				}
			}
			rec.Code = code
		}
		if name, ok := body["name"].(string); ok {
			rec.Name = name
		}
		if desc, ok := body["description"].(string); ok {
			rec.Description = desc
		}
		rec.Updated = time.Now().UTC().Format("2006-01-02 15:04:05.000Z")
		f.projects[id] = rec
		writeJSON(w, http.StatusOK, rec)
	}
}

func (f *fakePB) expandTask(t taskRecord, expand string) taskRecord {
	if strings.Contains(expand, "project") && t.Project != "" {
		if p, ok := f.projects[t.Project]; ok {
			cp := p
			t.Expand.Project = &cp
		}
	}
	return t
}

func (f *fakePB) handleTasks(w http.ResponseWriter, r *http.Request) {
	expand := r.URL.Query().Get("expand")
	switch r.Method {
	case http.MethodGet:
		filter := r.URL.Query().Get("filter")
		sortParam := r.URL.Query().Get("sort")
		perPage, _ := strconv.Atoi(r.URL.Query().Get("perPage"))
		if perPage <= 0 {
			perPage = 500
		}

		var items []taskRecord
		for _, t := range f.tasks {
			if !matchesTaskFilter(t, filter) {
				continue
			}
			items = append(items, f.expandTask(t, expand))
		}
		if sortParam == "-seq" {
			sort.Slice(items, func(i, j int) bool { return items[i].Seq > items[j].Seq })
		}
		if len(items) > perPage {
			items = items[:perPage]
		}
		writeJSON(w, http.StatusOK, listResponse[taskRecord]{
			Page: 1, PerPage: perPage, TotalItems: len(items), TotalPages: 1, Items: items,
		})

	case http.MethodPost:
		if f.seqConflictRem > 0 {
			f.seqConflictRem--
			writePBError(w, http.StatusBadRequest, "Failed to create record.", map[string]map[string]any{
				"seq": {"code": "validation_not_unique"},
			})
			return
		}
		var body struct {
			Seq         int64  `json:"seq"`
			Title       string `json:"title"`
			Description string `json:"description"`
			Type        string `json:"type"`
			Status      string `json:"status"`
			Priority    string `json:"priority"`
			Recall      int    `json:"recall"`
			Project     string `json:"project"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if maxLen := f.taskDescriptionMax(); utf8.RuneCountInString(body.Description) > maxLen {
			writePBError(w, http.StatusBadRequest, "Failed to create record.", map[string]map[string]any{
				"description": {"code": "validation_max_text_constraint"},
			})
			return
		}
		for _, existing := range f.tasks {
			if existing.Seq == body.Seq {
				writePBError(w, http.StatusBadRequest, "Failed to create record.", map[string]map[string]any{
					"seq": {"code": "validation_not_unique"},
				})
				return
			}
		}
		ts := time.Now().UTC().Format("2006-01-02 15:04:05.000Z")
		rec := taskRecord{
			ID:          f.newID("tsk"),
			Seq:         body.Seq,
			Title:       body.Title,
			Description: body.Description,
			Type:        body.Type,
			Status:      body.Status,
			Priority:    body.Priority,
			Recall:      body.Recall,
			Project:     body.Project,
			Created:     ts,
			Updated:     ts,
		}
		f.tasks[rec.ID] = rec
		writeJSON(w, http.StatusOK, f.expandTask(rec, expand))
	}
}

func (f *fakePB) handleTaskByID(w http.ResponseWriter, r *http.Request, id string) {
	rec, ok := f.tasks[id]
	if !ok {
		writePBError(w, http.StatusNotFound, "not found", nil)
		return
	}
	switch r.Method {
	case http.MethodPatch:
		f.patchTaskCalls++
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if v, ok := body["title"].(string); ok {
			rec.Title = v
		}
		if v, ok := body["description"].(string); ok {
			if maxLen := f.taskDescriptionMax(); utf8.RuneCountInString(v) > maxLen {
				writePBError(w, http.StatusBadRequest, "Failed to update record.", map[string]map[string]any{
					"description": {"code": "validation_max_text_constraint"},
				})
				return
			}
			rec.Description = v
		}
		if v, ok := body["type"].(string); ok {
			rec.Type = v
		}
		if v, ok := body["status"].(string); ok {
			rec.Status = v
		}
		if v, ok := body["priority"].(string); ok {
			rec.Priority = v
		}
		if v, ok := body["recall"].(float64); ok {
			rec.Recall = int(v)
		}
		if v, ok := body["project"].(string); ok {
			rec.Project = v
		}
		rec.Updated = time.Now().UTC().Format("2006-01-02 15:04:05.000Z")
		f.tasks[id] = rec
		writeJSON(w, http.StatusOK, f.expandTask(rec, r.URL.Query().Get("expand")))
	case http.MethodDelete:
		delete(f.tasks, id)
		w.WriteHeader(http.StatusNoContent)
	}
}

func matchesTaskFilter(t taskRecord, filter string) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return true
	}
	if strings.HasPrefix(filter, "seq = ") {
		want, _ := strconv.ParseInt(strings.TrimPrefix(filter, "seq = "), 10, 64)
		return t.Seq == want
	}
	if strings.HasPrefix(filter, `status = "`) && strings.HasSuffix(filter, `"`) {
		want := strings.TrimSuffix(strings.TrimPrefix(filter, `status = "`), `"`)
		return t.Status == want
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writePBError(w http.ResponseWriter, status int, msg string, data map[string]map[string]any) {
	writeJSON(w, status, pbError{Status: status, Message: msg, Data: data})
}

// -----------------------------------------------------------------------------
// Tests
// -----------------------------------------------------------------------------

func TestLazyAutoSetup(t *testing.T) {
	pb := newFakePB("super-token", false)
	srv := httptest.NewServer(pb)
	defer srv.Close()

	s, err := Open(srv.URL, "super-token")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// First operation triggers lazy auto-setup for both collections.
	projects, err := s.ListProjects()
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if len(projects) != 0 {
		t.Fatalf("expected 0 projects, got %d", len(projects))
	}
	if len(pb.createdCols) != 2 || pb.createdCols[0] != projectsCollection || pb.createdCols[1] != tasksCollection {
		t.Fatalf("created collections = %v, want [projects tasks]", pb.createdCols)
	}
	if !s.schemaEnsured {
		t.Fatalf("expected schemaEnsured = true")
	}

	// Verify projects auto-setup schema includes code field.
	projSchema := pb.collectionSchema[projectsCollection]
	rawFields, _ := projSchema["fields"].([]any)
	hasCode := false
	for _, f := range rawFields {
		fm, _ := f.(map[string]any)
		if fm["name"] == "code" {
			hasCode = true
			if fm["min"] != float64(5) || fm["max"] != float64(5) || fm["pattern"] != "^[A-Z]{5}$" {
				t.Fatalf("unexpected code field schema: %#v", fm)
			}
		}
	}
	if !hasCode {
		t.Fatalf("expected code field in projects schema: %#v", rawFields)
	}
}

func TestLazyAutoSetupRequiresSuperuser(t *testing.T) {
	pb := newFakePB("regular-token", false)
	pb.allowSetup = false
	srv := httptest.NewServer(pb)
	defer srv.Close()

	s, err := Open(srv.URL, "regular-token")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	_, err = s.ListProjects()
	if err == nil || !strings.Contains(err.Error(), "superuser token") {
		t.Fatalf("expected superuser error, got %v", err)
	}
}

func TestProjectsCRUD(t *testing.T) {
	pb := newFakePB("tok", true)
	srv := httptest.NewServer(pb)
	defer srv.Close()

	s, _ := Open(srv.URL, "tok")

	if _, err := s.AddProject("wrk", "Work", ""); !errors.Is(err, store.ErrInvalidProjectCode) {
		t.Fatalf("expected ErrInvalidProjectCode, got %v", err)
	}
	if _, err := s.AddProject("WORKP", ".hidden", ""); !errors.Is(err, store.ErrInvalidProjectName) {
		t.Fatalf("expected ErrInvalidProjectName, got %v", err)
	}

	p, err := s.AddProject("workp", "Work", "Daily tasks")
	if err != nil {
		t.Fatalf("AddProject: %v", err)
	}
	if p.Code != "WORKP" || p.Name != "Work" || p.Description != "Daily tasks" {
		t.Fatalf("unexpected project: %+v", p)
	}

	// Case-insensitive duplicate name rejected.
	if _, err := s.AddProject("OTHER", "work", ""); !errors.Is(err, store.ErrProjectExists) {
		t.Fatalf("expected ErrProjectExists, got %v", err)
	}
	// Case-insensitive duplicate code rejected.
	if _, err := s.AddProject("WORKP", "Other", ""); !errors.Is(err, store.ErrProjectCodeExists) {
		t.Fatalf("expected ErrProjectCodeExists, got %v", err)
	}

	// Case-insensitive lookup by name and by code.
	got, err := s.GetProject("WORK")
	if err != nil || got.Name != "Work" || got.Code != "WORKP" {
		t.Fatalf("GetProject by name: %+v, %v", got, err)
	}
	gotByCode, err := s.GetProject("workp")
	if err != nil || gotByCode.Name != "Work" || gotByCode.Code != "WORKP" {
		t.Fatalf("GetProject by code: %+v, %v", gotByCode, err)
	}

	// Case-only rename allowed.
	renamed, err := s.RenameProject("Work", "work")
	if err != nil || renamed.Name != "work" {
		t.Fatalf("RenameProject case-only: %+v, %v", renamed, err)
	}

	// Update code (normalized to uppercase).
	recoded, err := s.SetProjectCode("workp", "wrkit")
	if err != nil || recoded.Code != "WRKIT" {
		t.Fatalf("SetProjectCode: %+v, %v", recoded, err)
	}

	// Update description by code.
	updated, err := s.SetProjectDescription("WRKIT", "Updated desc")
	if err != nil || updated.Description != "Updated desc" {
		t.Fatalf("SetProjectDescription: %+v, %v", updated, err)
	}

	// Sorting & duplicate code check on update.
	_, _ = s.AddProject("ALPHA", "Alpha", "")
	if _, err := s.SetProjectCode("work", "alpha"); !errors.Is(err, store.ErrProjectCodeExists) {
		t.Fatalf("expected ErrProjectCodeExists on SetProjectCode, got %v", err)
	}
	list, err := s.ListProjects()
	if err != nil || len(list) != 2 || list[0].Name != "Alpha" || list[0].Code != "ALPHA" || list[1].Name != "work" || list[1].Code != "WRKIT" {
		t.Fatalf("ListProjects: %+v, %v", list, err)
	}
}

func TestTasksCRUDAndSeq(t *testing.T) {
	pb := newFakePB("tok", false) // also exercises lazy setup on Add
	srv := httptest.NewServer(pb)
	defer srv.Close()

	s, _ := Open(srv.URL, "tok")

	if _, err := s.AddProject("BCKND", "Backend", "API"); err != nil {
		t.Fatalf("AddProject: %v", err)
	}

	t1, err := s.Add("First task", "Details", "bcknd", store.PriorityHigh, store.TypeTask)
	if err != nil {
		t.Fatalf("Add t1: %v", err)
	}
	if t1.ID != 1 || t1.ProjectName != "Backend" || t1.Priority != store.PriorityHigh || t1.Status != store.StatusPending || t1.Type != store.TypeTask || t1.Recall != 0 {
		t.Fatalf("unexpected t1: %+v", t1)
	}

	// Simulate a seq conflict on the first attempt to verify retry logic.
	pb.seqConflictRem = 1
	t2, err := s.Add("Root task", "", "", "", "")
	if err != nil {
		t.Fatalf("Add t2 with retry: %v", err)
	}
	if t2.ID != 2 || t2.ProjectName != "" || t2.Priority != store.PriorityMedium || t2.Type != store.TypeTask {
		t.Fatalf("unexpected t2: %+v", t2)
	}

	// Rename project -> tasks automatically show new project name via relation expand.
	if _, err := s.RenameProject("Backend", "Core"); err != nil {
		t.Fatalf("RenameProject: %v", err)
	}
	got1, err := s.GetTask(1)
	if err != nil || got1.ProjectName != "Core" {
		t.Fatalf("GetTask after project rename: %+v, %v", got1, err)
	}

	// Status change & list filtering (by name and by code).
	if _, err := s.SetStatus(1, store.StatusInProgress); err != nil {
		t.Fatalf("SetStatus: %v", err)
	}
	inProg, err := s.List("in-progress", "", "")
	if err != nil || len(inProg) != 1 || inProg[0].ID != 1 {
		t.Fatalf("List in-progress: %+v, %v", inProg, err)
	}
	byProj, err := s.List("", "core", "")
	if err != nil || len(byProj) != 1 || byProj[0].ID != 1 {
		t.Fatalf("List by project name: %+v, %v", byProj, err)
	}
	byCode, err := s.List("", "BCKND", "")
	if err != nil || len(byCode) != 1 || byCode[0].ID != 1 {
		t.Fatalf("List by project code: %+v, %v", byCode, err)
	}

	// UpdateTask: move to root and update title.
	upd, err := s.UpdateTask(1, func(tk *store.Task) error {
		tk.Title = "Renamed task"
		tk.ProjectName = ""
		return nil
	})
	if err != nil || upd.Title != "Renamed task" || upd.ProjectName != "" {
		t.Fatalf("UpdateTask: %+v, %v", upd, err)
	}

	// Hard delete permanently removes the record.
	if err := s.Delete(2); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(pb.tasks) != 1 {
		t.Fatalf("expected 1 task remaining in PocketBase, got %d", len(pb.tasks))
	}
	if _, err := s.GetTask(2); !errors.Is(err, store.ErrTaskNotFound) {
		t.Fatalf("GetTask deleted: expected ErrTaskNotFound, got %v", err)
	}
	if _, err := s.SetStatus(2, store.StatusDone); !errors.Is(err, store.ErrTaskNotFound) {
		t.Fatalf("SetStatus deleted: expected ErrTaskNotFound, got %v", err)
	}
	if err := s.Delete(2); !errors.Is(err, store.ErrTaskNotFound) {
		t.Fatalf("Delete twice: expected ErrTaskNotFound, got %v", err)
	}

	// Next task gets max(seq)+1 (2, since task 1 is the highest remaining).
	t3, err := s.Add("Third task", "", "", store.PriorityLow, store.TypeTask)
	if err != nil || t3.ID != 2 {
		t.Fatalf("Add t3: %+v, %v", t3, err)
	}
}

func TestMemoryTypeAndRecall(t *testing.T) {
	pb := newFakePB("tok", false)
	srv := httptest.NewServer(pb)
	defer srv.Close()

	s, _ := Open(srv.URL, "tok")

	tk, err := s.Add("Normal task", "", "", store.PriorityMedium, store.TypeTask)
	if err != nil {
		t.Fatalf("Add task: %v", err)
	}
	mem, err := s.Add("Decision log", "ADR", "", store.PriorityHigh, store.TypeMemory)
	if err != nil {
		t.Fatalf("Add memory: %v", err)
	}
	if mem.Type != store.TypeMemory || mem.Recall != 0 {
		t.Fatalf("unexpected memory: %+v", mem)
	}

	// Verify auto-setup schema includes type and recall fields.
	tasksSchema := pb.collectionSchema[tasksCollection]
	rawFields, _ := tasksSchema["fields"].([]any)
	hasType, hasRecall := false, false
	for _, f := range rawFields {
		fm, _ := f.(map[string]any)
		switch fm["name"] {
		case "type":
			hasType = true
		case "recall":
			hasRecall = true
		}
	}
	if !hasType || !hasRecall {
		t.Fatalf("expected type and recall fields in tasks schema: %#v", rawFields)
	}

	// Legacy record with empty type defaults to task.
	pb.mu.Lock()
	pb.tasks["tsk_legacy"] = taskRecord{
		ID: "tsk_legacy", Seq: 99, Title: "Legacy", Status: "pending", Priority: "medium",
	}
	pb.mu.Unlock()

	tasksOnly, err := s.List("", "", "task")
	if err != nil || len(tasksOnly) != 2 {
		t.Fatalf("List(task) should include normal + legacy: %+v, %v", tasksOnly, err)
	}
	memoriesOnly, err := s.List("", "", "memory")
	if err != nil || len(memoriesOnly) != 1 || memoriesOnly[0].ID != mem.ID {
		t.Fatalf("List(memory): %+v, %v", memoriesOnly, err)
	}

	// IncrementRecall on task does not send a PATCH.
	patchesBefore := pb.patchTaskCalls
	gotTask, err := s.IncrementRecall(tk.ID)
	if err != nil || gotTask.Recall != 0 || pb.patchTaskCalls != patchesBefore {
		t.Fatalf("IncrementRecall(task): got=%+v err=%v patches=%d->%d", gotTask, err, patchesBefore, pb.patchTaskCalls)
	}

	// IncrementRecall on memory increments via PATCH.
	gotMem, err := s.IncrementRecall(mem.ID)
	if err != nil || gotMem.Recall != 1 {
		t.Fatalf("IncrementRecall(memory) #1: got=%+v err=%v", gotMem, err)
	}
	gotMem, err = s.IncrementRecall(mem.ID)
	if err != nil || gotMem.Recall != 2 {
		t.Fatalf("IncrementRecall(memory) #2: got=%+v err=%v", gotMem, err)
	}

	// Converting memory -> task preserves recall and stops incrementing.
	upd, err := s.UpdateTask(mem.ID, func(tk *store.Task) error {
		tk.Type = store.TypeTask
		return nil
	})
	if err != nil || upd.Type != store.TypeTask || upd.Recall != 2 {
		t.Fatalf("UpdateTask convert to task: %+v, %v", upd, err)
	}
	patchesBefore = pb.patchTaskCalls
	gotConverted, err := s.IncrementRecall(mem.ID)
	if err != nil || gotConverted.Recall != 2 || pb.patchTaskCalls != patchesBefore {
		t.Fatalf("IncrementRecall after convert: %+v, err=%v", gotConverted, err)
	}
}

func TestDescriptionMaxAutoSetupAndLazySync(t *testing.T) {
	// 1. Auto-setup sets configured description max on tasks collection.
	pb := newFakePB("tok", false)
	srv := httptest.NewServer(pb)
	defer srv.Close()

	s, err := Open(srv.URL, "tok", WithDescriptionMax(20000))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	longDesc := strings.Repeat("a", 8000)
	created, err := s.Add("Long task", longDesc, "", store.PriorityMedium, store.TypeTask)
	if err != nil || len(created.Description) != 8000 {
		t.Fatalf("Add long task: got len=%d err=%v", len(created.Description), err)
	}
	if pb.taskDescriptionMax() != 20000 {
		t.Fatalf("expected tasks description max=20000 in schema, got %d", pb.taskDescriptionMax())
	}

	// 2. Existing collection with default 5000 limit lazily upgrades via PATCH on Add/Update.
	pbLegacy := newFakePB("tok", true) // pre-created with max: 0 (effective 5000)
	srvLegacy := httptest.NewServer(pbLegacy)
	defer srvLegacy.Close()

	sLegacy, _ := Open(srvLegacy.URL, "tok", WithDescriptionMax(12000))
	tk, err := sLegacy.Add("Short", "ok", "", store.PriorityMedium, store.TypeTask)
	if err != nil {
		t.Fatalf("Add short task: %v", err)
	}
	if pbLegacy.patchColCalls != 0 {
		t.Fatalf("expected 0 collection PATCHes for short description, got %d", pbLegacy.patchColCalls)
	}

	// Updating to 7000 chars triggers lazy PATCH of tasks collection and succeeds.
	desc7k := strings.Repeat("b", 7000)
	upd, err := sLegacy.UpdateTask(tk.ID, func(task *store.Task) error {
		task.Description = desc7k
		return nil
	})
	if err != nil || len(upd.Description) != 7000 {
		t.Fatalf("UpdateTask 7k: got len=%d err=%v", len(upd.Description), err)
	}
	if pbLegacy.patchColCalls != 1 || pbLegacy.taskDescriptionMax() != 12000 {
		t.Fatalf("expected 1 collection PATCH raising max to 12000, got patches=%d max=%d", pbLegacy.patchColCalls, pbLegacy.taskDescriptionMax())
	}
	// Existing fields (seq, title) must be preserved on PATCH.
	if len(pbLegacy.collections[tasksCollection].Fields) != 3 {
		t.Fatalf("expected all 3 collection fields preserved, got %#v", pbLegacy.collections[tasksCollection].Fields)
	}

	// Description exceeding configured limit (12000) returns error without another collection PATCH.
	desc15k := strings.Repeat("c", 15000)
	if _, err := sLegacy.Add("Too long", desc15k, "", store.PriorityMedium, store.TypeTask); err == nil {
		t.Fatal("expected error for description > configured descriptionMax")
	}
	if pbLegacy.patchColCalls != 1 {
		t.Fatalf("expected no extra collection PATCH when exceeding configured limit, got %d", pbLegacy.patchColCalls)
	}

	// 3. Without superuser permission, lazy sync reports a clear error.
	pbNoSuper := newFakePB("tok", true)
	pbNoSuper.allowSetup = false
	srvNoSuper := httptest.NewServer(pbNoSuper)
	defer srvNoSuper.Close()

	sNoSuper, _ := Open(srvNoSuper.URL, "tok", WithDescriptionMax(12000))
	if _, err := sNoSuper.Add("Long", desc7k, "", store.PriorityMedium, store.TypeTask); err == nil || !strings.Contains(err.Error(), "superuser token") {
		t.Fatalf("expected superuser error when lazy sync fails, got %v", err)
	}
}
