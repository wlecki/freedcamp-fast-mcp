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
package freedcamp

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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

func liveClient(t *testing.T) *Client {
	t.Helper()
	creds, _, err := LoadCredentials()
	if err != nil {
		t.Skipf("no credentials: %v", err)
	}
	cfg := Config{APIKey: creds.APIKey, APISecret: creds.APISecret, MinInterval: time.Second}
	if dir := os.Getenv("FC_E2E_RECORD"); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second, Transport: &recordingTransport{dir: dir}}
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c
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
	c := liveClient(t)
	ctx := context.Background()

	name := "ZZ e2e " + time.Now().Format("2006-01-02 15:04:05")
	p, err := c.CreateProject(ctx, name, group, "throwaway project from the freedcamp-mcp e2e suite")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	t.Cleanup(func() {
		// A cleanup that fails quietly leaves junk in a real workspace, so
		// this one fails the test.
		if _, err := c.ArchiveProject(context.Background(), p.ProjectID); err != nil {
			t.Errorf("CLEANUP FAILED: project %s (%q) is still active: %v", p.ProjectID, name, err)
		}
	})
	if p.GroupID != group {
		t.Fatalf("project landed in group %s, want %s", p.GroupID, group)
	}

	list, err := c.CreateList(ctx, p.ProjectID, "e2e list")
	if err != nil {
		t.Fatalf("create list: %v", err)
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
	if len(task.Warnings) > 0 {
		t.Errorf("create task warnings: %v", task.Warnings)
	}
	if task.ListID != list.ID || task.DueDate == nil || *task.DueDate != "2030-01-15" {
		t.Errorf("task as read back: %+v", task)
	}

	sub, err := c.CreateTask(ctx, p.ProjectID, TaskFields{Title: str("e2e subtask"), ListID: &list.ID, ParentID: &task.ID})
	if err != nil {
		t.Errorf("create subtask: %v", err)
	} else if sub.ParentID == nil || *sub.ParentID != task.ID {
		t.Errorf("subtask parent: %+v", sub)
	}

	upd, err := c.UpdateTask(ctx, task.ID, TaskFields{Title: str("e2e task renamed"), ListID: &list2.ID})
	if err != nil || len(upd.Warnings) > 0 {
		t.Errorf("update task: %v %v", err, upd.Warnings)
	}
	cleared, err := c.UpdateTask(ctx, task.ID, TaskFields{DueDate: str("")})
	if err != nil || cleared.DueDate != nil {
		t.Errorf("clearing due date: %v %+v", err, cleared.DueDate)
	}
	for _, s := range []string{"in_progress", "completed", "todo"} {
		if got, err := c.UpdateTask(ctx, task.ID, TaskFields{Status: &s}); err != nil || len(got.Warnings) > 0 {
			t.Errorf("status %s: %v %v", s, err, got.Warnings)
		}
	}
	if got, err := c.UpdateTask(ctx, task.ID, TaskFields{AssignedTo: &me.UserID}); err != nil || len(got.Warnings) > 0 {
		t.Errorf("assign: %v %v", err, got.Warnings)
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
	}
	if len(ids) == 2 {
		rep, err = c.UpdateTasks(ctx, []TaskUpdate{
			{TaskID: ids[0], Fields: TaskFields{Priority: num(3)}},
			{TaskID: ids[1], Fields: TaskFields{Priority: num(3)}},
		})
		if err != nil || rep.Failed != 0 {
			t.Errorf("bulk update (POST /tasks/batch): %v %+v", err, rep)
		}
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
		if m, err = c.UpdateMilestone(ctx, m.ID, sandbox, MilestoneFields{Title: str("ZZ e2e milestone renamed")}); err != nil || len(m.Warnings) > 0 {
			t.Errorf("update milestone: %v %v", err, m.Warnings)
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
		unpin := false
		if d, err = c.UpdateDiscussion(ctx, d.ID, DiscussionFields{Title: str("ZZ e2e discussion renamed"), Pinned: &unpin}); err != nil || len(d.Warnings) > 0 {
			t.Errorf("update discussion: %v %v", err, d.Warnings)
		}
		if d, err = c.ReplyToDiscussion(ctx, d.ID, "e2e reply"); err != nil || len(d.Comments) == 0 {
			t.Errorf("reply: %v", err)
		}
	})
}
