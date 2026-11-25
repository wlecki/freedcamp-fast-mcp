//go:build e2e

// Live tests against the real Freedcamp API. They only run with the e2e
// build tag:
//
//	go test -tags e2e -run E2E -v -timeout 60m ./internal/freedcamp
//
// Environment:
//
//	FREEDCAMP_API_KEY, FREEDCAMP_API_SECRET  (or the credentials file)
//	FC_E2E_READONLY=1      only run GET requests, nothing is written
//	FC_TEST_GROUP_ID       sandbox group for the throwaway project (required for writes)
//	FC_TEST_PROJECT_ID     existing sandbox project with the Milestones and
//	                       Discussions apps enabled (optional; those tests skip
//	                       without it, because apps can't be enabled through the API)
//	FC_E2E_RECORD=dir      save every response body to dir, to refresh fixtures.
//	                       They hold real names and emails: don't commit them as is.
//
// Writes go into a project named "ZZ e2e <time>" in the sandbox group. It is
// archived at the end. Projects can't be deleted through the API, so archived
// test projects stay in the sandbox group. Don't use Freedcamp in that group
// while the suite runs.
//
// After each write the suite logs how the POST response differs from a GET
// of the same item ("write response check" in the -v output). If they match
// for every write, Config.TrustWriteResponse can be turned on.
package freedcamp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type recordingTransport struct {
	dir string
	n   atomic.Int64
}

var unsafeChars = regexp.MustCompile(`[^a-zA-Z0-9]+`)

func (rt *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return resp, err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	name := fmt.Sprintf("%03d_%s_%s.json", rt.n.Add(1), req.Method,
		strings.Trim(unsafeChars.ReplaceAllString(strings.TrimPrefix(req.URL.Path, "/api/v1/"), "_"), "_"))
	os.WriteFile(filepath.Join(rt.dir, name), body, 0o600)
	return resp, nil
}

// postCapture keeps the body of the last POST response, so a write can be
// compared with a GET of the same item.
type postCapture struct {
	next http.RoundTripper
	mu   sync.Mutex
	last []byte
}

func (pc *postCapture) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := pc.next.RoundTrip(req)
	if err != nil || req.Method != http.MethodPost {
		return resp, err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	pc.mu.Lock()
	pc.last = body
	pc.mu.Unlock()
	return resp, nil
}

// env returns the last POST response.
func (pc *postCapture) env(t *testing.T) *envelope {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	var env envelope
	if err := json.Unmarshal(pc.last, &env); err != nil {
		t.Logf("last POST response is not JSON: %v", err)
	}
	return &env
}

func liveClient(t *testing.T) *Client {
	c, _ := liveWriteClient(t)
	return c
}

// liveWriteClient is liveClient that also keeps the last POST response.
func liveWriteClient(t *testing.T) (*Client, *postCapture) {
	t.Helper()
	creds, _, err := LoadCredentials()
	if err != nil {
		t.Skipf("no credentials: %v", err)
	}
	cfg := Config{APIKey: creds.APIKey, APISecret: creds.APISecret, MinInterval: time.Second}
	pc := &postCapture{next: http.DefaultTransport}
	if dir := os.Getenv("FC_E2E_RECORD"); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		pc.next = &recordingTransport{dir: dir}
	}
	cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second, Transport: pc}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c, pc
}

// compareWrite logs how the item in the last POST response differs from
// the same item read with a GET, field by field. idKey is the id field
// (project_id for projects). The first live run shows whether
// TrustWriteResponse can be turned on.
func compareWrite(t *testing.T, c *Client, pc *postCapture, what, key, idKey, id, getPath string, q url.Values) {
	t.Helper()
	post := findItem(t, pc.env(t), key, idKey, id)
	env, err := c.get(context.Background(), getPath, q)
	if err != nil {
		t.Logf("%s: GET %s failed: %v", what, getPath, err)
		return
	}
	get := findItem(t, env, key, idKey, id)
	switch {
	case post == nil:
		t.Logf("%s: POST response has no %s item with %s %s", what, key, idKey, id)
	case get == nil:
		t.Logf("%s: GET %s has no item with %s %s", what, getPath, idKey, id)
	default:
		logDiff(t, what+" (raw fields)", diffItems(post, get))
	}
}

// compareTyped logs how what TrustWriteResponse would return differs from
// what the default client returned after its GET.
func compareTyped(t *testing.T, what string, trusted, fromGet any) {
	t.Helper()
	toMap := func(v any) map[string]any {
		var m map[string]any
		b, _ := json.Marshal(v)
		json.Unmarshal(b, &m)
		delete(m, "warnings")
		return m
	}
	logDiff(t, what+" (TrustWriteResponse result vs default result)", diffItems(toMap(trusted), toMap(fromGet)))
}

func logDiff(t *testing.T, what string, diff []string) {
	t.Helper()
	if len(diff) == 0 {
		t.Logf("write response check, %s: no differences", what)
		return
	}
	t.Logf("write response check, %s: differences:\n  %s", what, strings.Join(diff, "\n  "))
}

// compareTask runs both checks for a task write. tc is a client with
// TrustWriteResponse on: its writtenTask shows what that mode would return.
func compareTask(t *testing.T, c, tc *Client, pc *postCapture, what string, got Task, f TaskFields) {
	t.Helper()
	env := pc.env(t)
	compareWrite(t, c, pc, what, "tasks", "id", got.ID, "tasks/"+got.ID, nil)
	if _, ok := taskIn(env, got.ID, c.dater(context.Background())); !ok {
		t.Logf("%s: POST response has no full task, TrustWriteResponse would read it back", what)
	}
	if trusted, err := tc.writtenTask(context.Background(), env, got.ID, f); err == nil {
		compareTyped(t, what, trusted, got)
	}
}

func findItem(t *testing.T, env *envelope, key, idKey, id string) map[string]any {
	raws, err := items[map[string]any](env, key)
	if err != nil {
		t.Logf("decoding %s: %v", key, err)
	}
	for _, r := range raws {
		if fmt.Sprint(r[idKey]) == id {
			return r
		}
	}
	return nil
}

func readOnly() bool { return os.Getenv("FC_E2E_READONLY") == "1" }

// TestE2ERead runs only GET requests. It is safe on a real account.
func TestE2ERead(t *testing.T) {
	c := liveClient(t)
	ctx := context.Background()

	me, err := c.WhoAmI(ctx)
	if err != nil {
		t.Fatalf("whoami: %v", err)
	}
	t.Logf("authenticated as user %s", me.UserID)

	projects, err := c.Projects(ctx, true)
	if err != nil {
		t.Fatalf("projects: %v", err)
	}
	if len(projects) == 0 {
		t.Skip("no projects on this account")
	}
	for _, p := range projects {
		if p.ProjectID == "" || p.Name == "" {
			t.Errorf("project with empty id or name: %+v", p)
		}
	}
	groups, err := c.Groups(ctx)
	if err != nil {
		t.Fatalf("groups: %v", err)
	}
	t.Logf("%d projects, %d groups", len(projects), len(groups))

	pid := os.Getenv("FC_TEST_PROJECT_ID")
	if pid == "" {
		pid = projects[0].ProjectID
	}
	p, err := c.Project(ctx, pid)
	if err != nil {
		t.Fatalf("project %s: %v", pid, err)
	}
	if p.GroupID == "" {
		t.Errorf("project %s has no group id: the docs vs live shape of /projects differs", pid)
	}

	if _, err := c.Users(ctx, pid); err != nil {
		t.Errorf("users: %v", err)
	}
	lists, err := c.Lists(ctx, AppTasks, pid)
	if err != nil {
		t.Errorf("lists: %v", err)
	}
	all, err := c.FindTasks(ctx, TaskFilter{ProjectID: pid, Limit: maxTaskLimit})
	if err != nil {
		t.Fatalf("tasks: %v", err)
	}
	open, err := c.FindTasks(ctx, TaskFilter{ProjectID: pid, Status: "open", Limit: maxTaskLimit})
	if err != nil {
		t.Fatalf("open tasks: %v", err)
	}
	t.Logf("project %s: %d lists, %d tasks (truncated %v), %d open", pid, len(lists), len(all.Tasks), all.Truncated, len(open.Tasks))
	for _, task := range all.Tasks {
		if task.ListID == "" {
			t.Errorf("task %s has no list_id: the docs vs live field name differs", task.ID)
			break
		}
	}
	if len(all.Tasks) > 0 {
		if _, err := c.Task(ctx, all.Tasks[0].ID); err != nil {
			t.Errorf("task get: %v", err)
		}
	}
	if _, err := c.Milestones(ctx, pid); err != nil {
		t.Logf("milestones: %v", err)
	}
	ds, err := c.Discussions(ctx, DiscussionFilter{ProjectID: pid, Limit: 5})
	if err != nil {
		t.Logf("discussions: %v", err)
	} else if len(ds) > 0 {
		if _, err := c.Discussion(ctx, ds[0].ID); err != nil {
			t.Errorf("discussion get: %v", err)
		}
	}
}

// TestE2EWrite creates a throwaway project in the sandbox group and runs
// every write against it.
func TestE2EWrite(t *testing.T) {
	if readOnly() {
		t.Skip("FC_E2E_READONLY=1")
	}
	group := os.Getenv("FC_TEST_GROUP_ID")
	if group == "" {
		t.Skip("FC_TEST_GROUP_ID is not set: refusing to create projects outside a sandbox group")
	}
	c, pc := liveWriteClient(t)
	ctx := context.Background()
	// tc returns what TrustWriteResponse would, from the same POST response.
	tc := *c
	tc.trustWrites = true

	name := "ZZ e2e " + time.Now().Format("2006-01-02 15:04:05")
	p, err := c.CreateProject(ctx, name, group, "throwaway project from the freedcamp-mcp e2e suite")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	compareWrite(t, c, pc, "create project", "projects", "project_id", p.ProjectID, "projects/"+p.ProjectID, nil)
	if ps, err := projectsFrom(pc.env(t)); err == nil && len(ps) > 0 {
		compareTyped(t, "create project", ps[0], p)
	}
	t.Cleanup(func() {
		// A cleanup that fails quietly leaves junk in a real workspace, so
		// this one fails the test.
		if _, err := c.ArchiveProject(context.Background(), p.ProjectID); err != nil {
			t.Errorf("CLEANUP FAILED: project %s (%q) is still active: %v", p.ProjectID, name, err)
		}
		compareWrite(t, c, pc, "archive project", "projects", "project_id", p.ProjectID, "projects/"+p.ProjectID, nil)
	})
	if p.GroupID != group {
		t.Fatalf("project landed in group %s, want %s", p.GroupID, group)
	}

	list, err := c.CreateList(ctx, p.ProjectID, "e2e list")
	if err != nil {
		t.Fatalf("create list: %v", err)
	}
	compareWrite(t, c, pc, "create list", "lists", "id", list.ID, "lists/2", url.Values{"project_id": {p.ProjectID}})
	if ls, err := items[rawList](pc.env(t), "lists"); err == nil && len(ls) > 0 {
		l := ls[0].list()
		l.ProjectID = p.ProjectID // CreateList fills it in the same way
		compareTyped(t, "create list", l, list)
	}
	list2, err := c.CreateList(ctx, p.ProjectID, "e2e list 2")
	if err != nil {
		t.Fatalf("create list 2: %v", err)
	}

	me, err := c.WhoAmI(ctx)
	if err != nil {
		t.Fatal(err)
	}

	task, err := c.CreateTask(ctx, p.ProjectID, TaskFields{
		Title: str("e2e task"), ListID: &list.ID, Description: str("<p>hello</p>"), DueDate: str("2030-01-15"), Priority: num(2),
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	compareTask(t, c, &tc, pc, "create task", task, TaskFields{Title: str("e2e task")})
	if len(task.Warnings) > 0 {
		t.Errorf("create task warnings: %v", task.Warnings)
	}
	if task.ListID != list.ID || task.DueDate == nil || *task.DueDate != "2030-01-15" {
		t.Errorf("task as read back: %+v", task)
	}
	// Due dates should be stored as midnight in the account zone.
	if env, err := c.get(ctx, "tasks/"+task.ID, nil); err == nil {
		if raws, _ := items[rawTask](env, "tasks"); len(raws) > 0 {
			loc := c.dateZone(ctx)
			want := time.Date(2030, 1, 15, 0, 0, 0, 0, loc).Unix()
			if int64(raws[0].DueTS) != want {
				t.Errorf("due_ts is %d, midnight in %s is %d", raws[0].DueTS, loc, want)
			}
		}
	}

	subFields := TaskFields{Title: str("e2e subtask"), ListID: &list.ID, ParentID: &task.ID}
	sub, err := c.CreateTask(ctx, p.ProjectID, subFields)
	if err != nil {
		t.Errorf("create subtask: %v", err)
	} else {
		compareTask(t, c, &tc, pc, "create subtask", sub, subFields)
		if sub.ParentID == nil || *sub.ParentID != task.ID {
			t.Errorf("subtask parent: %+v", sub)
		}
	}

	updFields := TaskFields{Title: str("e2e task renamed"), ListID: &list2.ID}
	upd, err := c.UpdateTask(ctx, task.ID, updFields)
	if err != nil || len(upd.Warnings) > 0 {
		t.Errorf("update task: %v %v", err, upd.Warnings)
	} else {
		compareTask(t, c, &tc, pc, "update task", upd, updFields)
	}
	clearFields := TaskFields{DueDate: str("")}
	cleared, err := c.UpdateTask(ctx, task.ID, clearFields)
	if err != nil || cleared.DueDate != nil {
		t.Errorf("clearing due date: %v %+v", err, cleared.DueDate)
	} else {
		compareTask(t, c, &tc, pc, "clear due date", cleared, clearFields)
	}
	// The docs say plans without start dates store an empty one.
	startFields := TaskFields{StartDate: str("2030-01-10")}
	started, err := c.UpdateTask(ctx, task.ID, startFields)
	if err != nil || len(started.Warnings) > 0 || started.StartDate == nil || *started.StartDate != "2030-01-10" {
		t.Errorf("setting start date: %v %v %+v", err, started.Warnings, started.StartDate)
	} else {
		compareTask(t, c, &tc, pc, "set start date", started, startFields)
	}
	clearStart := TaskFields{StartDate: str("")}
	if cleared, err := c.UpdateTask(ctx, task.ID, clearStart); err != nil || cleared.StartDate != nil {
		t.Errorf("clearing start date: %v %+v", err, cleared.StartDate)
	} else {
		compareTask(t, c, &tc, pc, "clear start date", cleared, clearStart)
	}
	for _, s := range []string{"in_progress", "completed", "todo"} {
		f := TaskFields{Status: &s}
		if got, err := c.UpdateTask(ctx, task.ID, f); err != nil || len(got.Warnings) > 0 {
			t.Errorf("status %s: %v %v", s, err, got.Warnings)
		} else {
			compareTask(t, c, &tc, pc, "status "+s, got, f)
		}
	}
	assignFields := TaskFields{AssignedTo: &me.UserID}
	if got, err := c.UpdateTask(ctx, task.ID, assignFields); err != nil || len(got.Warnings) > 0 {
		t.Errorf("assign: %v %v", err, got.Warnings)
	} else {
		compareTask(t, c, &tc, pc, "assign", got, assignFields)
	}
	if got, err := c.AddTaskComment(ctx, task.ID, "e2e comment"); err != nil || len(got.Comments) == 0 {
		t.Errorf("comment: %v", err)
	}

	open, err := c.FindTasks(ctx, TaskFilter{ProjectID: p.ProjectID, Status: "open"})
	if err != nil {
		t.Errorf("tasks open: %v", err)
	} else if len(open.Tasks) == 0 {
		t.Error("expected open tasks")
	}

	rep, err := c.CreateTasks(ctx, p.ProjectID, []NewTask{{Title: "bulk 1", Fields: TaskFields{ListID: &list.ID}}, {Title: "bulk 2", Fields: TaskFields{ListID: &list.ID}}, {Title: ""}})
	if err != nil || *rep.Created != 2 || rep.Failed != 1 {
		t.Errorf("bulk create: %v %+v", err, rep)
	}
	var ids []string
	for _, r := range rep.Results {
		if r.TaskID != "" {
			ids = append(ids, r.TaskID)
		}
		// The check reads tasks with created_date[from]. If it hid the new
		// tasks or was refused, the rows come back with a warning.
		if r.Task != nil && len(r.Task.Warnings) > 0 {
			t.Errorf("bulk create row %d has warnings: %v", r.Index, r.Task.Warnings)
		}
	}
	// Does the server honour created_date[from]? Bulk create stays within
	// its request budget either way, but it finds new tasks faster if so.
	if env, err := c.get(ctx, "tasks", url.Values{"project_id": {p.ProjectID}, "created_date[from]": {"2100-01-01"}}); err != nil {
		t.Errorf("tasks with created_date[from]: %v", err)
	} else if got, _ := items[rawTask](env, "tasks"); len(got) > 0 {
		t.Logf("created_date[from] is ignored: a filter from 2100 returned %d tasks", len(got))
	} else {
		t.Log("created_date[from] is honoured")
	}
	if len(ids) == 2 {
		rep, err = c.UpdateTasks(ctx, []TaskUpdate{
			{TaskID: ids[0], Fields: TaskFields{Priority: num(3)}},
			{TaskID: ids[1], Fields: TaskFields{Priority: num(3)}},
		})
		if err != nil || rep.Failed != 0 {
			t.Errorf("bulk update (POST /tasks/batch): %v %+v", err, rep)
		}
		// The batch edit still uses its response by default.
		compareWrite(t, c, pc, "batch update", "tasks", "id", ids[0], "tasks/"+ids[0], nil)
		// A second call, since one call can't name the same task twice.
		rep, err = c.UpdateTasks(ctx, []TaskUpdate{
			{TaskID: ids[1], Fields: TaskFields{Status: str("completed")}},
		})
		if err != nil || rep.Failed != 0 {
			t.Errorf("bulk update status: %v %+v", err, rep)
		}
		// Only a 404 on the read back confirms a delete. A warning here means
		// Freedcamp answers something else for a deleted task.
		if res, err := c.DeleteTask(ctx, ids[0]); err != nil {
			t.Errorf("delete task: %v", err)
		} else if len(res.Warnings) > 0 {
			t.Errorf("delete task not confirmed: %v", res.Warnings)
		}
	}

	if _, err := c.ArchiveList(ctx, list2.ID); err != nil {
		t.Logf("archive list (not in the public docs): %v", err)
	}

	sandbox := os.Getenv("FC_TEST_PROJECT_ID")
	if sandbox == "" {
		t.Log("FC_TEST_PROJECT_ID not set: skipping milestones and discussions writes")
		return
	}
	t.Run("milestones", func(t *testing.T) {
		m, err := c.CreateMilestone(ctx, sandbox, MilestoneFields{Title: str("ZZ e2e milestone"), DueDate: str("2030-02-01")})
		if err != nil {
			t.Fatalf("create milestone: %v", err)
		}
		if len(m.Warnings) > 0 {
			t.Errorf("warnings: %v", m.Warnings)
		}
		compareMilestone := func(what string, m Milestone, f MilestoneFields) {
			compareWrite(t, c, pc, what, "milestones", "id", m.ID, "milestones/"+m.ID, nil)
			if raws, _ := items[rawMilestone](pc.env(t), "milestones"); len(raws) == 0 || string(raws[0].ID) != m.ID || raws[0].Title == "" {
				t.Logf("%s: POST response has no full milestone, TrustWriteResponse would read it back", what)
			}
			if trusted, err := tc.writtenMilestone(ctx, pc.env(t), m.ID, f); err == nil {
				compareTyped(t, what, trusted, m)
			}
		}
		compareMilestone("create milestone", m, MilestoneFields{})
		if m, err = c.UpdateMilestone(ctx, m.ID, sandbox, MilestoneFields{Title: str("ZZ e2e milestone renamed")}); err != nil || len(m.Warnings) > 0 {
			t.Errorf("update milestone: %v %v", err, m.Warnings)
		} else {
			compareMilestone("update milestone", m, MilestoneFields{})
		}
	})
	t.Run("discussions", func(t *testing.T) {
		pin := true
		d, err := c.CreateDiscussion(ctx, sandbox, DiscussionFields{Title: str("ZZ e2e discussion"), Body: str("<p>body</p>"), NewTopic: str("ZZ e2e topic"), Pinned: &pin})
		if err != nil {
			t.Fatalf("create discussion: %v", err)
		}
		if len(d.Warnings) > 0 {
			t.Errorf("warnings: %v", d.Warnings)
		}
		compareDiscussion := func(what string, d Discussion) {
			compareWrite(t, c, pc, what, "discussions", "id", d.ID, "discussions/"+d.ID, nil)
			if raws, _ := items[rawDiscussion](pc.env(t), "discussions"); len(raws) == 0 || string(raws[0].ID) != d.ID || raws[0].Title == "" || raws[0].ProjectID == "" {
				t.Logf("%s: POST response has no full discussion, TrustWriteResponse would read it back", what)
			}
			if trusted, err := tc.writtenDiscussion(ctx, pc.env(t), d.ID, DiscussionFields{}); err == nil {
				compareTyped(t, what, trusted, d)
			}
		}
		compareDiscussion("create discussion", d)
		unpin := false
		if d, err = c.UpdateDiscussion(ctx, d.ID, DiscussionFields{Title: str("ZZ e2e discussion renamed"), Pinned: &unpin}); err != nil || len(d.Warnings) > 0 {
			t.Errorf("update discussion: %v %v", err, d.Warnings)
		} else {
			compareDiscussion("update discussion", d)
		}
		if d, err = c.ReplyToDiscussion(ctx, d.ID, "e2e reply"); err != nil || len(d.Comments) == 0 {
			t.Errorf("reply: %v", err)
		}
	})
}
