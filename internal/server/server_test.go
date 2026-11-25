package server

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	fc "github.com/wlecki/freedcamp-fast-mcp/internal/freedcamp"
)

// fakeAPI implements API. Methods a test doesn't override panic through
// the nil embedded interface.
type fakeAPI struct {
	API
	gotFilter  fc.TaskFilter
	gotFields  fc.TaskFields
	gotHTML    bool
	gotProject string
	gotRows    []fc.NewTask
	calls      int
}

func (f *fakeAPI) Lists(_ context.Context, _ int, projectID string) ([]fc.List, error) {
	f.calls++
	f.gotProject = projectID
	return []fc.List{}, nil
}

func (f *fakeAPI) CreateTask(_ context.Context, projectID string, fields fc.TaskFields) (fc.Task, error) {
	f.calls++
	f.gotProject = projectID
	f.gotFields = fields
	return fc.Task{ID: "1"}, nil
}

func (f *fakeAPI) CreateTasks(_ context.Context, projectID string, rows []fc.NewTask) (fc.BulkReport, error) {
	f.calls++
	f.gotProject = projectID
	f.gotRows = rows
	return fc.BulkReport{}, nil
}

func (f *fakeAPI) FindTasks(_ context.Context, filter fc.TaskFilter) (fc.TaskResult, error) {
	f.calls++
	f.gotFilter = filter
	return fc.TaskResult{Tasks: []fc.TaskRow{{ID: "1", Title: "a <b>"}}}, nil
}

func (f *fakeAPI) UpdateTask(_ context.Context, id string, fields fc.TaskFields) (fc.Task, error) {
	f.calls++
	f.gotFields = fields
	return fc.Task{ID: id}, nil
}

func (f *fakeAPI) TaskGet(_ context.Context, id string, html bool) (fc.Task, error) {
	f.calls++
	f.gotHTML = html
	if id == "9" {
		return fc.Task{}, errors.New("HTTP 404: task 9 not found")
	}
	return fc.Task{ID: id}, nil
}

func connect(t *testing.T, getAPI func() (API, error)) *mcp.ClientSession {
	t.Helper()
	return connectCfg(t, Config{}, getAPI)
}

func connectCfg(t *testing.T, cfg Config, getAPI func() (API, error)) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	s := New("test", cfg, getAPI)
	ss, err := s.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := c.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

// Argument names of the 20 core tools. Don't change them, prompts and
// client configs depend on them.
var coreTools = map[string][]string{
	"fc_whoami":            {},
	"fc_projects":          {"include_archived"},
	"fc_groups":            {},
	"fc_lists":             {"project_id"},
	"fc_tasks":             {"assigned_to", "limit", "list_id", "milestone_id", "project_id", "query", "status"},
	"fc_task_get":          {"html", "task_id"},
	"fc_milestones":        {"project_id"},
	"fc_users":             {"project_id"},
	"fc_task_create":       {"assigned_to", "description", "due_date", "list_id", "milestone_id", "parent_id", "priority", "project_id", "start_date", "title"},
	"fc_task_update":       {"assigned_to", "description", "due_date", "list_id", "milestone_id", "priority", "start_date", "status", "task_id", "title"},
	"fc_task_delete":       {"task_id"},
	"fc_tasks_create_bulk": {"project_id", "tasks"},
	"fc_tasks_update_bulk": {"updates"},
	"fc_list_create":       {"project_id", "title"},
	"fc_list_archive":      {"list_id"},
	"fc_milestone_create":  {"description", "due_date", "priority", "project_id", "title"},
	"fc_milestone_update":  {"description", "due_date", "milestone_id", "priority", "project_id", "title"},
	"fc_comment_add":       {"task_id", "text"},
	"fc_project_create":    {"description", "group_id", "name"},
	"fc_project_archive":   {"project_id"},
}

var discussionTools = []string{"fc_discussions", "fc_discussion_get", "fc_discussion_create", "fc_discussion_update", "fc_discussion_reply"}

func TestToolCatalogue(t *testing.T) {
	cs := connect(t, func() (API, error) { return &fakeAPI{}, nil })
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*mcp.Tool{}
	for _, tool := range res.Tools {
		byName[tool.Name] = tool
	}
	if len(byName) != len(coreTools)+len(discussionTools) {
		t.Errorf("got %d tools", len(byName))
	}
	for name, args := range coreTools {
		tool := byName[name]
		if tool == nil {
			t.Errorf("missing tool %s", name)
			continue
		}
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		b, _ := json.Marshal(tool.InputSchema)
		json.Unmarshal(b, &schema)
		for _, a := range args {
			if _, ok := schema.Properties[a]; !ok {
				t.Errorf("%s lost argument %s", name, a)
			}
		}
		if name == "fc_lists" {
			continue // gained an optional "app" argument
		}
		if len(schema.Properties) != len(args) {
			got := make([]string, 0)
			for k := range schema.Properties {
				got = append(got, k)
			}
			sort.Strings(got)
			t.Errorf("%s arguments = %v, want %v", name, got, args)
		}
	}
	for _, name := range discussionTools {
		if byName[name] == nil {
			t.Errorf("missing tool %s", name)
		}
	}
	if !byName["fc_tasks"].Annotations.ReadOnlyHint {
		t.Error("read tools should be marked read-only")
	}
	if d := byName["fc_task_create"].Annotations.DestructiveHint; d == nil || *d {
		t.Error("creates should not be marked destructive")
	}
	if d := byName["fc_task_delete"].Annotations.DestructiveHint; d == nil || !*d {
		t.Error("delete must be marked destructive")
	}
	if strings.Contains(mustJSON(byName["fc_task_update"].InputSchema), "null") {
		t.Error("schemas should not carry null types")
	}
	// project_id falls back to the default project, except for archiving.
	for _, name := range []string{"fc_lists", "fc_tasks", "fc_milestones", "fc_task_create", "fc_tasks_create_bulk",
		"fc_list_create", "fc_milestone_create", "fc_milestone_update", "fc_discussions", "fc_discussion_create"} {
		if slices.Contains(required(byName[name]), "project_id") {
			t.Errorf("%s: project_id should be optional", name)
		}
	}
	if !slices.Contains(required(byName["fc_project_archive"]), "project_id") {
		t.Error("fc_project_archive: project_id must stay required")
	}
}

func required(tool *mcp.Tool) []string {
	var schema struct {
		Required []string `json:"required"`
	}
	json.Unmarshal([]byte(mustJSON(tool.InputSchema)), &schema)
	return schema.Required
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestCallPassesArguments(t *testing.T) {
	api := &fakeAPI{}
	cs := connect(t, func() (API, error) { return api, nil })
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "fc_tasks", Arguments: map[string]any{
		"project_id": "5", "status": "open", "limit": 3,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("error result: %v", res.Content)
	}
	if api.gotFilter.ProjectID != "5" || api.gotFilter.Status != "open" || api.gotFilter.Limit != 3 {
		t.Fatalf("filter = %+v", api.gotFilter)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, `"title":"a <b>"`) {
		t.Fatalf("result should be plain JSON without HTML escaping: %s", text)
	}

	// Ids may come as numbers too.
	res, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "fc_tasks", Arguments: map[string]any{"project_id": 42, "list_id": 7}})
	if err != nil || res.IsError {
		t.Fatalf("numeric ids: %v %+v", err, res)
	}
	if api.gotFilter.ProjectID != "42" || api.gotFilter.ListID != "7" {
		t.Fatalf("filter = %+v", api.gotFilter)
	}

	// An empty due_date must reach the client as "" (it clears the date).
	_, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "fc_task_update", Arguments: map[string]any{"task_id": "1", "due_date": ""}})
	if err != nil {
		t.Fatal(err)
	}
	if api.gotFields.DueDate == nil || *api.gotFields.DueDate != "" || api.gotFields.Title != nil {
		t.Fatalf("fields = %+v", api.gotFields)
	}

	// Same for start_date.
	_, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "fc_task_update", Arguments: map[string]any{"task_id": "1", "start_date": ""}})
	if err != nil {
		t.Fatal(err)
	}
	if api.gotFields.StartDate == nil || *api.gotFields.StartDate != "" || api.gotFields.DueDate != nil {
		t.Fatalf("fields = %+v", api.gotFields)
	}

	// html is off unless asked for.
	for _, args := range []map[string]any{{"task_id": "1"}, {"task_id": "1", "html": true}} {
		res, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "fc_task_get", Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("task_get: %v %+v", err, res)
		}
		if api.gotHTML != (args["html"] == true) {
			t.Fatalf("args %v: html = %v", args, api.gotHTML)
		}
	}

	// Status and assignee go through fc_task_update; 0 unassigns.
	res, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "fc_task_update", Arguments: map[string]any{
		"task_id": "1", "status": "completed", "assigned_to": 0,
	}})
	if err != nil || res.IsError {
		t.Fatalf("update: %v %+v", err, res)
	}
	f := api.gotFields
	if f.Status == nil || *f.Status != "completed" || f.AssignedTo == nil || *f.AssignedTo != "0" || f.DueDate != nil {
		t.Fatalf("fields = %+v", f)
	}
}

func TestUnknownArgumentIsRejected(t *testing.T) {
	calls := []struct {
		tool string
		args map[string]any
		want string
	}{
		{"fc_task_update", map[string]any{"task_id": "1", "titel": "x"},
			`unknown argument "titel" (valid: assigned_to, description, due_date, list_id, milestone_id, priority, start_date, status, task_id, title)`},
		{"fc_tasks", map[string]any{"project_id": "5", "unknown": "x"}, `unknown argument "unknown"`},
		{"fc_whoami", map[string]any{"x": 1}, `unknown argument "x" (valid: none)`},
		{"fc_tasks_update_bulk", map[string]any{"updates": []any{map[string]any{"task_id": "1", "state": "completed"}}},
			`unknown argument "updates[0].state" (valid: `},
		{"fc_tasks_create_bulk", map[string]any{"project_id": "5", "tasks": []any{
			map[string]any{"title": "a"},
			map[string]any{"title": "b", "assignee": "7"},
		}}, `unknown argument "tasks[1].assignee" (valid: `},
	}
	for _, c := range calls {
		api := &fakeAPI{}
		cs := connect(t, func() (API, error) { return api, nil })
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
		if err != nil {
			t.Fatalf("%s: want an error result, got protocol error %v", c.tool, err)
		}
		msg := res.Content[0].(*mcp.TextContent).Text
		if !res.IsError || !strings.Contains(msg, c.want) {
			t.Errorf("%s: unknown argument not rejected: %s", c.tool, msg)
		}
		if api.calls != 0 {
			t.Errorf("%s: the API was called", c.tool)
		}
	}
}

// Unknown keys are rejected at call time, so the catalogue doesn't need
// additionalProperties.
func TestNoAdditionalPropertiesInToolsList(t *testing.T) {
	cs := connect(t, nil)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(mustJSON(res), "additionalProperties") {
		t.Error("tools/list should not carry additionalProperties")
	}
}

func TestStatusEnumOnUpdate(t *testing.T) {
	cs := connect(t, func() (API, error) { return &fakeAPI{}, nil })
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "fc_task_update", Arguments: map[string]any{"task_id": "1", "status": "done"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("status=done should be rejected by the schema")
	}
}

func TestBadEnumIsRejected(t *testing.T) {
	cs := connect(t, func() (API, error) { return &fakeAPI{}, nil })
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "fc_tasks", Arguments: map[string]any{"project_id": "5", "status": "done"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("status=done should be rejected by the schema")
	}
}

func TestErrorsBecomeToolErrors(t *testing.T) {
	cs := connect(t, func() (API, error) { return &fakeAPI{}, nil })
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "fc_task_get", Arguments: map[string]any{"task_id": "9"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "not found") {
		t.Fatalf("res = %+v", res)
	}
}

func TestMissingCredentials(t *testing.T) {
	cs := connect(t, func() (API, error) { return nil, errors.New("no credentials: set FREEDCAMP_API_KEY") })
	if _, err := cs.ListTools(context.Background(), nil); err != nil {
		t.Fatal("tools/list must work without credentials")
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "fc_whoami"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "FREEDCAMP_API_KEY") {
		t.Fatalf("res = %+v", res)
	}
}

func TestStartDateReachesClient(t *testing.T) {
	api := &fakeAPI{}
	cs := connect(t, func() (API, error) { return api, nil })
	call := func(name string, args map[string]any) {
		t.Helper()
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", name, err, res)
		}
	}
	call("fc_task_create", map[string]any{"project_id": "5", "title": "a", "start_date": "2026-03-01"})
	if f := api.gotFields; f.StartDate == nil || *f.StartDate != "2026-03-01" {
		t.Fatalf("create fields = %+v", f)
	}
	call("fc_tasks_create_bulk", map[string]any{"project_id": "5", "tasks": []any{map[string]any{"title": "a", "start_date": "2026-03-02"}}})
	if f := api.gotRows[0].Fields; f.StartDate == nil || *f.StartDate != "2026-03-02" {
		t.Fatalf("bulk create fields = %+v", f)
	}
}

func TestStartDateInBulkUpdate(t *testing.T) {
	api := &bulkUpdateAPI{}
	cs := connect(t, func() (API, error) { return api, nil })
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "fc_tasks_update_bulk", Arguments: map[string]any{
		"updates": []any{map[string]any{"task_id": "1", "start_date": ""}},
	}})
	if err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	if f := api.got[0].Fields; f.StartDate == nil || *f.StartDate != "" {
		t.Fatalf("fields = %+v", f)
	}
}

type bulkUpdateAPI struct {
	API
	got []fc.TaskUpdate
}

func (b *bulkUpdateAPI) UpdateTasks(_ context.Context, rows []fc.TaskUpdate) (fc.BulkReport, error) {
	b.got = rows
	return fc.BulkReport{}, nil
}

func TestDefaultProject(t *testing.T) {
	calls := []struct {
		tool string
		args map[string]any
	}{
		{"fc_lists", map[string]any{}},
		{"fc_task_create", map[string]any{"title": "a"}},
		{"fc_tasks_create_bulk", map[string]any{"tasks": []any{map[string]any{"title": "a"}}}},
	}
	for _, c := range calls {
		// Omitted: the default is used.
		api := &fakeAPI{}
		cs := connectCfg(t, Config{DefaultProject: "77"}, func() (API, error) { return api, nil })
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", c.tool, err, res)
		}
		if api.gotProject != "77" {
			t.Errorf("%s: project = %q, want the default", c.tool, api.gotProject)
		}

		// Explicit wins.
		args := maps.Clone(c.args)
		args["project_id"] = 5
		if res, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: c.tool, Arguments: args}); err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", c.tool, err, res)
		}
		if api.gotProject != "5" {
			t.Errorf("%s: project = %q, want the explicit one", c.tool, api.gotProject)
		}

		// No default: a clear error and no API call.
		api = &fakeAPI{}
		cs = connect(t, func() (API, error) { return api, nil })
		res, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
		if err != nil {
			t.Fatal(err)
		}
		msg := res.Content[0].(*mcp.TextContent).Text
		if !res.IsError || msg != "project_id is required (or set FREEDCAMP_DEFAULT_PROJECT)" {
			t.Errorf("%s: res = %s", c.tool, msg)
		}
		if api.calls != 0 {
			t.Errorf("%s: the API was called", c.tool)
		}
	}
}
