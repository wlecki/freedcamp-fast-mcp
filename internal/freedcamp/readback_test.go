package freedcamp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

// trusting is a client with TrustWriteResponse on.
func trusting(t *testing.T, f *fakeAPI) *Client {
	t.Helper()
	c, err := New(Config{
		APIKey:             "test-key-123",
		APISecret:          "test-secret-456",
		BaseURL:            f.srv.URL + "/api/v1",
		MinInterval:        time.Millisecond,
		Backoff:            []time.Duration{time.Millisecond, time.Millisecond},
		TrustWriteResponse: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// stored is a fixture with one field of its first item changed. It plays
// the stored item when that differs from the write response.
func stored(t *testing.T, name, key, field string, v any) map[string]any {
	m := fixture(t, name)
	m["data"].(map[string]any)[key].([]any)[0].(map[string]any)[field] = v
	return m
}

// By default every write is checked with a GET, even when the write
// response has the item. The GET here differs from the response, so the
// result shows which one was used.

func TestTaskWritesReadBackByDefault(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks", fixture(t, "task_1528"))
	f.json("POST tasks/1528", fixture(t, "task_1528"))
	f.json("GET tasks/1528", stored(t, "task_1528", "tasks", "title", "stored"))
	c := f.client(t)
	task, err := c.CreateTask(ctx, "305", TaskFields{Title: str("tngfng")})
	if err != nil || task.Title != "stored" || len(task.Warnings) != 1 || !strings.Contains(task.Warnings[0], "title") {
		t.Fatalf("create: %+v %v", task, err)
	}
	task, err = c.UpdateTask(ctx, "1528", TaskFields{Title: str("tngfng")})
	if err != nil || task.Title != "stored" || len(task.Warnings) != 1 {
		t.Fatalf("update: %+v %v", task, err)
	}
	if n := len(f.calls("GET tasks/1528")); n != 2 {
		t.Fatalf("GET calls = %d, want 2", n)
	}
}

func TestMilestoneWritesReadBackByDefault(t *testing.T) {
	f := newFake(t)
	m := ok(map[string]any{"milestones": []any{map[string]any{"id": "318", "project_id": "561", "title": "M", "priority": 1}}})
	f.json("POST milestones", m)
	f.json("POST milestones/318", m)
	f.json("GET milestones/318", ok(map[string]any{"milestones": []any{map[string]any{"id": "318", "project_id": "561", "title": "stored", "priority": 1}}}))
	c := f.client(t)
	got, err := c.CreateMilestone(ctx, "561", MilestoneFields{Title: str("M")})
	if err != nil || got.Title != "stored" || len(got.Warnings) != 1 {
		t.Fatalf("create: %+v %v", got, err)
	}
	got, err = c.UpdateMilestone(ctx, "318", "", MilestoneFields{Title: str("M")})
	if err != nil || got.Title != "stored" || len(got.Warnings) != 1 {
		t.Fatalf("update: %+v %v", got, err)
	}
	if n := len(f.calls("GET milestones/318")); n != 2 {
		t.Fatalf("GET calls = %d, want 2", n)
	}
}

func TestDiscussionWritesReadBackByDefault(t *testing.T) {
	f := newFake(t)
	f.json("POST discussions", fixture(t, "discussion_9"))
	f.json("POST discussions/9", fixture(t, "discussion_9"))
	f.json("GET discussions/9", stored(t, "discussion_9", "discussions", "title", "stored"))
	f.json("GET lists/3", ok(map[string]any{"lists": []any{map[string]any{"id": "27", "title": "Planning"}}}))
	c := f.client(t)
	d, err := c.CreateDiscussion(ctx, "561", DiscussionFields{Title: str("Sprint kickoff"), NewTopic: str("Planning")})
	if err != nil || d.Title != "stored" || len(d.Warnings) != 1 {
		t.Fatalf("create: %+v %v", d, err)
	}
	d, err = c.UpdateDiscussion(ctx, "9", DiscussionFields{Title: str("Sprint kickoff")})
	if err != nil || d.Title != "stored" || len(d.Warnings) != 1 {
		t.Fatalf("update: %+v %v", d, err)
	}
	if n := len(f.calls("GET discussions/9")); n != 2 {
		t.Fatalf("GET calls = %d, want 2", n)
	}
}

func TestProjectWritesReadBackByDefault(t *testing.T) {
	f := newFake(t)
	f.json("POST projects", fixture(t, "projects"))
	f.json("GET projects/415078", stored(t, "projects", "projects", "project_name", "stored"))
	c := f.client(t)
	p, err := c.CreateProject(ctx, "Website", "267229", "Main site")
	if err != nil || p.Name != "stored" {
		t.Fatalf("create: %+v %v", p, err)
	}
	// The response says archived, the GET says still active.
	f.json("POST projects/415078", ok(map[string]any{"projects": []any{map[string]any{"project_id": "415078", "project_name": "Website", "f_active": false}}}))
	if _, err := c.ArchiveProject(ctx, "415078"); err == nil || !strings.Contains(err.Error(), "still active") {
		t.Fatalf("archive: %v", err)
	}
	// One GET after the create, and one before and one after the archive.
	if n := len(f.calls("GET projects/415078")); n != 3 {
		t.Fatalf("GET calls = %d, want 3", n)
	}
}

func TestCreateListReadsBackByDefault(t *testing.T) {
	f := newFake(t)
	f.json("POST lists/2", ok(map[string]any{"lists": []any{map[string]any{"id": "1409", "title": "Backlog"}}}))
	f.json("GET lists/2", ok(map[string]any{"lists": []any{map[string]any{"id": "1409", "title": "stored", "project_id": "305"}}}))
	l, err := f.client(t).CreateList(ctx, "305", "Backlog")
	if err != nil || l.Title != "stored" || len(f.calls("GET lists/2")) != 1 {
		t.Fatalf("l = %+v, %v", l, err)
	}
}

// With TrustWriteResponse, a write whose response holds the item uses it
// and sends no GET. The fake fails the test on any request without a
// handler.

func TestCreateTaskUsesPostResponse(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks", fixture(t, "task_1528"))
	task, err := trusting(t, f).CreateTask(ctx, "305", TaskFields{Title: str("tngfng"), Priority: num(3)})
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
	task, err := trusting(t, f).UpdateTask(ctx, "1528", TaskFields{Title: str("tngfng"), Status: str("todo")})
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
	c := trusting(t, f)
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
	c := trusting(t, f)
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
	c := trusting(t, f)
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
	d, err := trusting(t, f).CreateDiscussion(ctx, "561", DiscussionFields{Title: str("Sprint kickoff"), NewTopic: str("Planning")})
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
	p, err := trusting(t, f).CreateProject(ctx, "Website", "267229", "Main site")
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
	res, err := trusting(t, f).ArchiveProject(ctx, "415078")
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
	l, err := trusting(t, f).CreateList(ctx, "305", "Backlog")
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
	if _, err := trusting(t, f).ArchiveProject(ctx, "415078"); err == nil || !strings.Contains(err.Error(), "still active") {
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
	l, err := trusting(t, f).CreateList(ctx, "305", "Backlog")
	if err != nil || l.Title != "Backlog" || len(l.Warnings) != 0 || len(f.calls("GET lists/2")) != 1 {
		t.Fatalf("l = %+v, %v", l, err)
	}

	f.on("GET lists/2", func(*recorded) (int, any) { return 429, tooMany })
	l, err = f.client(t).CreateList(ctx, "305", "Backlog")
	if err != nil || l.ID != "1409" || len(l.Warnings) != 1 ||
		l.Warnings[0] != "created but not verified, reading it back failed: HTTP 429: rate limited by Freedcamp, retry in about 60 s; check with fc_lists before retrying" {
		t.Fatalf("l = %+v, %v", l, err)
	}
}

func TestArchiveListAlwaysReadsBack(t *testing.T) {
	f := newFake(t)
	f.json("POST lists/2/1409", ok(map[string]any{"lists": []any{map[string]any{"id": "1409", "title": "x", "f_archived": 1}}}))
	f.json("GET lists/2", ok(map[string]any{"lists": []any{}}))
	res, err := trusting(t, f).ArchiveList(ctx, "1409")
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
		!strings.HasPrefix(task.Warnings[0], "created but not verified, reading it back failed: HTTP 429: rate limited") ||
		!strings.HasSuffix(task.Warnings[0], "; check with fc_task_get before retrying") {
		t.Fatalf("task = %+v", task)
	}
}

func TestCreateMilestoneReadBackFailureIsAWarning(t *testing.T) {
	f := newFake(t)
	f.json("POST milestones", ok(map[string]any{"milestones": []any{map[string]any{"id": "318"}}}))
	f.on("GET milestones/318", func(*recorded) (int, any) { return 500, `{"http_code":500,"msg":"oops","error_id":0,"data":{}}` })
	m, err := f.client(t).CreateMilestone(ctx, "561", MilestoneFields{Title: str("M")})
	if err != nil || m.ID != "318" || len(m.Warnings) != 1 ||
		m.Warnings[0] != "created but not verified, reading it back failed: HTTP 500: oops; check with fc_milestones before retrying" {
		t.Fatalf("m = %+v, %v", m, err)
	}
}

func TestCreateDiscussionAndProjectReadBackFailureIsAWarning(t *testing.T) {
	f := newFake(t)
	fail := func(*recorded) (int, any) { return 429, tooMany }
	f.json("POST discussions", ok(map[string]any{"discussions": []any{map[string]any{"id": "9"}}}))
	f.on("GET discussions/9", fail)
	d, err := f.client(t).CreateDiscussion(ctx, "561", DiscussionFields{Title: str("x"), TopicID: str("27")})
	if err != nil || d.ID != "9" || len(d.Warnings) != 1 ||
		d.Warnings[0] != "created but not verified, reading it back failed: HTTP 429: rate limited by Freedcamp, retry in about 60 s; check with fc_discussion_get before retrying" {
		t.Fatalf("d = %+v, %v", d, err)
	}

	f = newFake(t)
	f.json("POST projects", ok(map[string]any{"projects": []any{map[string]any{"project_id": "415078"}}}))
	f.on("GET projects/415078", fail)
	p, err := f.client(t).CreateProject(ctx, "Website", "267229", "")
	if err != nil || p.ProjectID != "415078" || len(p.Warnings) != 1 ||
		p.Warnings[0] != "created but not verified, reading it back failed: HTTP 429: rate limited by Freedcamp, retry in about 60 s; check with fc_projects before retrying" {
		t.Fatalf("p = %+v, %v", p, err)
	}
}

func TestUpdateReadBackFailureSaysNotVerified(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks/1528", fixture(t, "task_1528"))
	f.on("GET tasks/1528", func(*recorded) (int, any) { return 429, tooMany })
	_, err := f.client(t).UpdateTask(ctx, "1528", TaskFields{Title: str("x")})
	if err == nil || !strings.HasPrefix(err.Error(), "task 1528 was updated but not verified, reading it back failed: HTTP 429") {
		t.Fatalf("err = %v", err)
	}
}

// failingTransport fails every request without an answer, like a dropped
// connection.
type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("connection reset by peer")
}

// hangingTransport never answers, so the request times out.
type hangingTransport struct{}

func (hangingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}

func clientWith(t *testing.T, hc *http.Client) *Client {
	t.Helper()
	c, err := New(Config{APIKey: "k", APISecret: "s", BaseURL: "http://fc.invalid", MinInterval: time.Millisecond,
		Backoff: []time.Duration{time.Millisecond}, HTTPClient: hc})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A create with no answer may still have gone through, so the error says
// to check before retrying.
func TestCreateWithoutAnswerMayExist(t *testing.T) {
	c := clientWith(t, &http.Client{Transport: failingTransport{}})
	creates := map[string]func() error{
		"fc_tasks": func() error { _, err := c.CreateTask(ctx, "1", TaskFields{Title: str("x")}); return err },
		"fc_milestones": func() error {
			_, err := c.CreateMilestone(ctx, "1", MilestoneFields{Title: str("x")})
			return err
		},
		"fc_discussions": func() error {
			_, err := c.CreateDiscussion(ctx, "1", DiscussionFields{Title: str("x"), TopicID: str("2")})
			return err
		},
		"fc_projects": func() error { _, err := c.CreateProject(ctx, "x", "1", ""); return err },
		"fc_lists":    func() error { _, err := c.CreateList(ctx, "1", "x"); return err },
	}
	for check, create := range creates {
		err := create()
		if err == nil || !strings.HasPrefix(err.Error(), "network error: ") ||
			!strings.HasSuffix(err.Error(), "may have been created anyway, check with "+check+" before retrying") {
			t.Errorf("%s: err = %v", check, err)
		}
	}
}

func TestCreateTimeoutMayExist(t *testing.T) {
	// The HTTP client's own timeout.
	c := clientWith(t, &http.Client{Transport: hangingTransport{}, Timeout: 20 * time.Millisecond})
	_, err := c.CreateTask(ctx, "1", TaskFields{Title: str("x")})
	if err == nil || !strings.Contains(err.Error(), "the task may have been created anyway, check with fc_tasks before retrying") {
		t.Fatalf("client timeout: err = %v", err)
	}

	// The caller's deadline.
	c = clientWith(t, &http.Client{Transport: hangingTransport{}})
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	_, err = c.CreateTask(short, "1", TaskFields{Title: str("x")})
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "may have been created anyway") {
		t.Fatalf("deadline: err = %v", err)
	}
}

func TestCreateRefusedHasNoHint(t *testing.T) {
	f := newFake(t)
	f.on("POST tasks", func(*recorded) (int, any) {
		return 400, `{"http_code":400,"msg":"Bad request","error_id":0,"data":{}}`
	})
	_, err := f.client(t).CreateTask(ctx, "1", TaskFields{Title: str("x")})
	if err == nil || strings.Contains(err.Error(), "may have been created") {
		t.Fatalf("err = %v", err)
	}
}

func TestBulkCreateReadBackFailureIsCreated(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks", ok(map[string]any{"tasks": []any{map[string]any{"id": "1528"}}}))
	f.on("GET tasks", func(*recorded) (int, any) { return 429, tooMany })
	rep, err := f.client(t).CreateTasks(ctx, "305", []NewTask{{Title: "a"}, {Title: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rep.Results {
		if r.Status != "created" || r.TaskID != "1528" || r.Task == nil || len(r.Task.Warnings) != 1 ||
			!strings.Contains(r.Task.Warnings[0], "created but not verified") || !strings.Contains(r.Task.Warnings[0], "rate limited") {
			t.Fatalf("row %d = %+v", r.Index, r)
		}
	}
	if n := len(f.calls("POST tasks")); n != 2 {
		t.Fatalf("POST calls = %d, want 2", n)
	}
	if *rep.Created != 2 || rep.Failed != 0 {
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

// diffItems lists the fields where an item from a write response differs
// from the same item read with a GET: missing on one side, or a different
// value. The e2e suite logs it to see if TrustWriteResponse is safe.
func diffItems(post, get map[string]any) []string {
	keys := map[string]bool{}
	for k := range post {
		keys[k] = true
	}
	for k := range get {
		keys[k] = true
	}
	var out []string
	for k := range keys {
		p, inPost := post[k]
		g, inGet := get[k]
		switch {
		case !inPost:
			out = append(out, fmt.Sprintf("%s: only in GET (%s)", k, jsonText(g)))
		case !inGet:
			out = append(out, fmt.Sprintf("%s: only in POST (%s)", k, jsonText(p)))
		case jsonText(p) != jsonText(g):
			out = append(out, fmt.Sprintf("%s: POST %s, GET %s", k, jsonText(p), jsonText(g)))
		}
	}
	sort.Strings(out)
	return out
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return truncate(string(b), 120)
}

func TestDiffItems(t *testing.T) {
	got := diffItems(
		map[string]any{"id": "1", "title": "a", "status": 0, "echo": true},
		map[string]any{"id": "1", "title": "b", "status": "0", "comments": []any{}},
	)
	want := []string{
		`comments: only in GET ([])`,
		`echo: only in POST (true)`,
		`status: POST 0, GET "0"`,
		`title: POST "a", GET "b"`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
}
