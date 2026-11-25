package freedcamp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A write whose response holds the item uses it and sends no GET. The
// fake fails the test on any request without a handler.

func TestCreateTaskUsesPostResponse(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks", fixture(t, "task_1528"))
	task, err := f.client(t).CreateTask(ctx, "305", TaskFields{Title: str("tngfng"), Priority: num(3)})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(f.calls("GET tasks/1528")); n != 0 {
		t.Fatalf("read back %d times, the POST response had the task", n)
	}
	// The fixture has priority 1: the warning comes from the POST response.
	if task.ID != "1528" || task.ListID != "272" || len(task.Warnings) != 1 || !strings.Contains(task.Warnings[0], "priority") {
		t.Fatalf("task = %+v", task)
	}
}

func TestUpdateTaskUsesPostResponse(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks/1528", fixture(t, "task_1528"))
	task, err := f.client(t).UpdateTask(ctx, "1528", TaskFields{Title: str("tngfng"), Status: str("todo")})
	if err != nil || task.ID != "1528" || len(task.Warnings) != 0 {
		t.Fatalf("task = %+v, %v", task, err)
	}
	if n := len(f.calls("GET tasks/1528")); n != 0 {
		t.Fatalf("read back %d times", n)
	}
}

func TestTaskWriteFallsBackToGet(t *testing.T) {
	f := newFake(t)
	// Only the id, or another task: not enough to check the fields.
	f.json("POST tasks", ok(map[string]any{"tasks": []any{map[string]any{"id": "1528"}}}))
	f.json("POST tasks/1528", ok(map[string]any{"tasks": []any{map[string]any{"id": "1", "title": "other"}}}))
	f.json("GET tasks/1528", fixture(t, "task_1528"))
	c := f.client(t)
	if _, err := c.CreateTask(ctx, "305", TaskFields{Title: str("tngfng")}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateTask(ctx, "1528", TaskFields{Title: str("tngfng")}); err != nil {
		t.Fatal(err)
	}
	if n := len(f.calls("GET tasks/1528")); n != 2 {
		t.Fatalf("GET calls = %d, want 2", n)
	}
}

func TestTaskWriteWithMilestoneAlwaysReadsBack(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks", fixture(t, "task_1528"))
	f.json("POST tasks/1528", fixture(t, "task_1528"))
	f.json("GET tasks/1528", fixture(t, "task_1528"))
	c := f.client(t)
	if _, err := c.CreateTask(ctx, "305", TaskFields{Title: str("tngfng"), MilestoneID: str("318")}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateTask(ctx, "1528", TaskFields{MilestoneID: str("318")}); err != nil {
		t.Fatal(err)
	}
	if n := len(f.calls("GET tasks/1528")); n != 2 {
		t.Fatalf("GET calls = %d, want 2 (ms_id is always read back)", n)
	}
}

func TestMilestoneWritesUsePostResponse(t *testing.T) {
	f := newFake(t)
	m := ok(map[string]any{"milestones": []any{map[string]any{"id": "318", "project_id": "561", "title": "M", "priority": 1}}})
	f.json("POST milestones", m)
	f.json("POST milestones/318", m)
	c := f.client(t)
	got, err := c.CreateMilestone(ctx, "561", MilestoneFields{Title: str("M")})
	if err != nil || got.ID != "318" || len(got.Warnings) != 0 {
		t.Fatalf("create: %+v %v", got, err)
	}
	got, err = c.UpdateMilestone(ctx, "318", "", MilestoneFields{Title: str("New")})
	if err != nil || len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "title") {
		t.Fatalf("update: %+v %v", got, err)
	}
}

func TestCreateDiscussionUsesPostResponse(t *testing.T) {
	f := newFake(t)
	f.json("POST discussions", fixture(t, "discussion_9"))
	// Topic names still come from the lists, the discussion doesn't have them.
	f.json("GET lists/3", ok(map[string]any{"lists": []any{map[string]any{"id": "27", "title": "Planning"}}}))
	d, err := f.client(t).CreateDiscussion(ctx, "561", DiscussionFields{Title: str("Sprint kickoff"), NewTopic: str("Planning")})
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != "9" || d.Topic != "Planning" || d.Author != "Kate I." || len(d.Warnings) != 0 {
		t.Fatalf("d = %+v", d)
	}
	if n := len(f.calls("GET discussions/9")); n != 0 {
		t.Fatalf("read back %d times", n)
	}
}

func TestCreateProjectUsesPostResponse(t *testing.T) {
	f := newFake(t)
	f.json("POST projects", fixture(t, "projects"))
	p, err := f.client(t).CreateProject(ctx, "Website", "267229", "Main site")
	if err != nil || p.ProjectID != "415078" || p.GroupID != "267229" {
		t.Fatalf("p = %+v, %v", p, err)
	}
	if n := len(f.calls("GET projects/415078")); n != 0 {
		t.Fatalf("read back %d times", n)
	}
}

func TestArchiveProjectUsesPostResponse(t *testing.T) {
	f := newFake(t)
	f.json("GET projects/415078", fixture(t, "projects"))
	f.json("POST projects/415078", ok(map[string]any{"projects": []any{map[string]any{"project_id": "415078", "project_name": "Website", "f_active": false}}}))
	res, err := f.client(t).ArchiveProject(ctx, "415078")
	if err != nil || !res.Archived {
		t.Fatalf("%+v %v", res, err)
	}
	// One GET before the edit for the current values, none after.
	if n := len(f.calls("GET projects/415078")); n != 1 {
		t.Fatalf("GET calls = %d, want 1", n)
	}
}

func TestCreateListUsesPostResponse(t *testing.T) {
	f := newFake(t)
	f.json("POST lists/2", ok(map[string]any{"lists": []any{map[string]any{"id": "1409", "title": "Backlog"}}}))
	l, err := f.client(t).CreateList(ctx, "305", "Backlog")
	if err != nil || l.ID != "1409" || l.ProjectID != "305" {
		t.Fatalf("l = %+v, %v", l, err)
	}
	if n := len(f.calls("GET lists/2")); n != 0 {
		t.Fatalf("read back %d times", n)
	}
}

func TestArchiveProjectStillActiveInPostResponse(t *testing.T) {
	f := newFake(t)
	f.json("GET projects/415078", fixture(t, "projects"))
	f.json("POST projects/415078", ok(map[string]any{"projects": []any{map[string]any{"project_id": "415078", "project_name": "Website", "f_active": true}}}))
	if _, err := f.client(t).ArchiveProject(ctx, "415078"); err == nil || !strings.Contains(err.Error(), "still active") {
		t.Fatalf("err = %v", err)
	}
	if n := len(f.calls("GET projects/415078")); n != 1 {
		t.Fatalf("GET calls = %d, want 1", n)
	}
}

func TestCreateListFallsBackToGet(t *testing.T) {
	f := newFake(t)
	f.json("POST lists/2", ok(map[string]any{"lists": []any{map[string]any{"id": "1409"}}}))
	f.json("GET lists/2", ok(map[string]any{"lists": []any{map[string]any{"id": "1409", "title": "Backlog", "project_id": "305"}}}))
	l, err := f.client(t).CreateList(ctx, "305", "Backlog")
	if err != nil || l.Title != "Backlog" || len(l.Warnings) != 0 || len(f.calls("GET lists/2")) != 1 {
		t.Fatalf("l = %+v, %v", l, err)
	}

	f.on("GET lists/2", func(*recorded) (int, any) { return 429, tooMany })
	l, err = f.client(t).CreateList(ctx, "305", "Backlog")
	if err != nil || l.ID != "1409" || len(l.Warnings) != 1 || !strings.Contains(l.Warnings[0], "created, but reading it back failed") {
		t.Fatalf("l = %+v, %v", l, err)
	}
}

func TestArchiveListAlwaysReadsBack(t *testing.T) {
	f := newFake(t)
	f.json("POST lists/2/1409", ok(map[string]any{"lists": []any{map[string]any{"id": "1409", "title": "x", "f_archived": 1}}}))
	f.json("GET lists/2", ok(map[string]any{"lists": []any{}}))
	res, err := f.client(t).ArchiveList(ctx, "1409")
	if err != nil || !res.Archived {
		t.Fatalf("%+v %v", res, err)
	}
	if n := len(f.calls("GET lists/2")); n != 1 {
		t.Fatalf("GET calls = %d, want 1 (f_archived is not documented)", n)
	}
}

// A create that went through is a success even when the read-back fails,
// so a caller doesn't retry it and make a duplicate.

func TestCreateTaskReadBackFailureIsAWarning(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks", ok(map[string]any{"tasks": []any{map[string]any{"id": "1528"}}}))
	f.on("GET tasks/1528", func(*recorded) (int, any) { return 429, tooMany })
	task, err := f.client(t).CreateTask(ctx, "305", TaskFields{Title: str("x")})
	if err != nil {
		t.Fatal(err)
	}
	if task.ID != "1528" || task.Title != "x" || len(task.Warnings) != 1 ||
		!strings.HasPrefix(task.Warnings[0], "created, but reading it back failed: HTTP 429: rate limited") {
		t.Fatalf("task = %+v", task)
	}
}

func TestCreateMilestoneReadBackFailureIsAWarning(t *testing.T) {
	f := newFake(t)
	f.json("POST milestones", ok(map[string]any{"milestones": []any{map[string]any{"id": "318"}}}))
	f.on("GET milestones/318", func(*recorded) (int, any) { return 500, `{"http_code":500,"msg":"oops","error_id":0,"data":{}}` })
	m, err := f.client(t).CreateMilestone(ctx, "561", MilestoneFields{Title: str("M")})
	if err != nil || m.ID != "318" || len(m.Warnings) != 1 || !strings.Contains(m.Warnings[0], "created, but reading it back failed") {
		t.Fatalf("m = %+v, %v", m, err)
	}
}

func TestBulkCreateReadBackFailureIsCreated(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks", ok(map[string]any{"tasks": []any{map[string]any{"id": "1528"}}}))
	f.on("GET tasks/1528", func(*recorded) (int, any) { return 429, tooMany })
	rep, err := f.client(t).CreateTasks(ctx, "305", []NewTask{{Title: "a"}, {Title: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	r := rep.Results[0]
	if r.Status != "created" || r.TaskID != "1528" || r.Task == nil || len(r.Task.Warnings) != 1 {
		t.Fatalf("row 0 = %+v", r)
	}
	if r := rep.Results[1]; r.Status != "error" || !strings.HasPrefix(r.Error, "not attempted: rate limited") {
		t.Fatalf("row 1 = %+v", r)
	}
	if n := len(f.calls("POST tasks")); n != 1 {
		t.Fatalf("POST calls = %d, want 1", n)
	}
	if *rep.Created != 1 || rep.Failed != 1 {
		t.Fatalf("counts: created %d failed %d", *rep.Created, rep.Failed)
	}
}

func TestAddCommentReadBackFailureIsAWarning(t *testing.T) {
	f := newFake(t)
	f.json("POST comments", ok(map[string]any{"comments": []any{}}))
	f.on("GET tasks/7", func(*recorded) (int, any) { return 429, tooMany })
	task, err := f.client(t).AddTaskComment(ctx, "7", "hi")
	if err != nil || task.ID != "7" || len(task.Warnings) != 1 || !strings.HasPrefix(task.Warnings[0], "comment added") {
		t.Fatalf("task = %+v, %v", task, err)
	}
}

// After a 429 that outlived the retries, calls fail at once without a
// request until the wait is over.

func Test429BlocksLaterCalls(t *testing.T) {
	f := newFake(t)
	f.on("GET tasks/1", func(*recorded) (int, any) { return 429, tooMany })
	c := f.client(t)
	c.Task(ctx, "1")
	_, err := c.Task(ctx, "2")
	if n := len(f.calls("GET tasks/2")); n != 0 {
		t.Fatal("a request was sent while blocked")
	}
	e := rateLimited(err)
	if e == nil || e.RetryAfter <= 0 || e.RetryAfter > time.Minute || !strings.Contains(e.Message, "retry in about 60 s") {
		t.Fatalf("err = %v", err)
	}
}

func Test429BlockEnds(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(429)
			w.Write([]byte(tooMany))
			return
		}
		w.Write([]byte(`{"http_code":200,"msg":"OK","error_id":0,"data":{}}`))
	}))
	defer srv.Close()
	now := time.Now()
	c, err := New(Config{APIKey: "k", APISecret: "s", BaseURL: srv.URL, MinInterval: time.Millisecond,
		Backoff: []time.Duration{time.Millisecond}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	c.get(ctx, "x", nil)
	now = now.Add(20 * time.Second)
	if _, err := c.get(ctx, "x", nil); n != 1 || !strings.Contains(err.Error(), "retry in about 10 s") {
		t.Fatalf("calls = %d, err = %v", n, err)
	}
	now = now.Add(11 * time.Second)
	if _, err := c.get(ctx, "x", nil); err != nil || n != 2 {
		t.Fatalf("calls = %d, err = %v", n, err)
	}
}
