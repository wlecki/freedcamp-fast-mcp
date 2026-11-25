package freedcamp

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Bulk create posts every row, then checks them with a bounded read of the
// project's recent tasks and single reads for the ones still missing, at
// most one GET per row in all.

// creator answers POST tasks with ids 2000, 2001, ... and keeps each new
// task (as the list returns it) in tasks. edit, if set, changes the stored
// task, to play a field that didn't stick.
type creator struct {
	mu    sync.Mutex
	tasks []map[string]any
	edit  func(task map[string]any)
}

func (c *creator) post(r *recorded) (int, any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	task := map[string]any{"id": strconv.Itoa(2000 + len(c.tasks)), "title": r.Body["title"], "project_id": "305", "list_id": "272", "status": 0}
	for _, k := range []string{"priority", "h_parent_id", "ms_id", "assigned_to_id"} {
		if v, ok := r.Body[k]; ok {
			task[k] = v
		}
	}
	if c.edit != nil {
		c.edit(task)
	}
	c.tasks = append(c.tasks, task)
	return 200, ok(map[string]any{"tasks": []any{map[string]any{"id": task["id"]}}})
}

// list answers GET tasks with every created task on one page.
func (c *creator) list(*recorded) (int, any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]any, len(c.tasks))
	for i, t := range c.tasks {
		out[i] = t
	}
	return 200, okMore(map[string]any{"tasks": out}, false)
}

// single answers GET tasks/<id> with the stored task, or 404.
func (c *creator) single(r *recorded) (int, any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := strings.TrimPrefix(r.Path, "tasks/")
	for _, t := range c.tasks {
		if t["id"] == id {
			return 200, ok(map[string]any{"tasks": []any{t}})
		}
	}
	return 404, `{"http_code":404,"msg":"Task not found","error_id":0,"data":{}}`
}

// onSingles routes GET tasks/2000 .. tasks/<2000+n-1> to h.
func onSingles(f *fakeAPI, n int, h func(*recorded) (int, any)) {
	for i := range n {
		f.on("GET tasks/"+strconv.Itoa(2000+i), h)
	}
}

// bigList answers GET tasks like a server that ignores created_date[from]:
// old tasks first, 200 a page, and the new ones on the last page.
func (c *creator) bigList(old int) func(*recorded) (int, any) {
	return func(r *recorded) (int, any) {
		c.mu.Lock()
		all := make([]any, 0, old+len(c.tasks))
		for i := range old {
			all = append(all, map[string]any{"id": strconv.Itoa(100 + i), "title": "old", "project_id": "305", "list_id": "1"})
		}
		for _, t := range c.tasks {
			all = append(all, t)
		}
		c.mu.Unlock()
		off, _ := strconv.Atoi(r.Query.Get("offset"))
		end := min(off+pageSize, len(all))
		return 200, okMore(map[string]any{"tasks": all[off:end]}, end < len(all))
	}
}

// gets counts the GET requests the fake received.
func (f *fakeAPI) gets() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if r.Method == "GET" {
			n++
		}
	}
	return n
}

func titles(n int) []NewTask {
	out := make([]NewTask, n)
	for i := range out {
		out[i] = NewTask{Title: fmt.Sprintf("t%d", i)}
	}
	return out
}

func TestBulkCreateChecksWithOneListRead(t *testing.T) {
	f := newFake(t)
	cr := &creator{}
	f.on("POST tasks", cr.post)
	f.on("GET tasks", cr.list)
	rep, err := f.client(t).CreateTasks(ctx, "305", titles(MaxBulkRows))
	if err != nil {
		t.Fatal(err)
	}
	if *rep.Created != MaxBulkRows || rep.Failed != 0 {
		t.Fatalf("counts: created %d failed %d", *rep.Created, rep.Failed)
	}
	if n := len(f.calls("POST tasks")); n != MaxBulkRows {
		t.Fatalf("POST calls = %d, want %d", n, MaxBulkRows)
	}
	gets := f.calls("GET tasks")
	if len(gets) != 1 || gets[0].Query.Get("project_id") != "305" || gets[0].Query.Get("offset") != "0" {
		t.Fatalf("list reads = %d (%v), want 1 for project 305", len(gets), gets)
	}
	f.mu.Lock()
	for _, r := range f.requests {
		if r.Method == "GET" && strings.HasPrefix(r.Path, "tasks/") {
			t.Errorf("read a single task: %s", r.Path)
		}
	}
	f.mu.Unlock()
	for i, r := range rep.Results {
		if r.TaskID != strconv.Itoa(2000+i) || r.Task == nil || r.Task.Title != fmt.Sprintf("t%d", i) || len(r.Task.Warnings) != 0 {
			t.Fatalf("row %d = %+v", i, r)
		}
	}
}

func TestBulkCreateWarnsOnlyForRowThatDidNotStick(t *testing.T) {
	f := newFake(t)
	cr := &creator{edit: func(task map[string]any) {
		if task["title"] == "wrong" {
			task["priority"] = 0
			task["h_parent_id"] = ""
		}
	}}
	f.on("POST tasks", cr.post)
	f.on("GET tasks", cr.list)
	rows := []NewTask{
		{Title: "ok", Fields: TaskFields{Priority: num(3), ParentID: str("1524")}},
		{Title: "wrong", Fields: TaskFields{Priority: num(3), ParentID: str("1524")}},
	}
	rep, err := f.client(t).CreateTasks(ctx, "305", rows)
	if err != nil {
		t.Fatal(err)
	}
	if r := rep.Results[0]; r.Status != "created" || len(r.Task.Warnings) != 0 {
		t.Fatalf("row 0 = %+v", r.Task)
	}
	r := rep.Results[1]
	joined := strings.Join(r.Task.Warnings, "\n")
	if r.Status != "created" || len(r.Task.Warnings) != 2 || !strings.Contains(joined, `priority was sent as "3"`) ||
		!strings.Contains(joined, `parent_id was sent as "1524"`) {
		t.Fatalf("row 1 = %+v", r.Task)
	}
}

// A task missing from the list and then from its single read too.
func TestBulkCreateTaskMissingEverywhereIsUnverified(t *testing.T) {
	f := newFake(t)
	cr := &creator{}
	f.on("POST tasks", cr.post)
	f.on("GET tasks", func(r *recorded) (int, any) {
		_, body := cr.list(r)
		tasks := body.(map[string]any)["data"].(map[string]any)["tasks"].([]any)
		body.(map[string]any)["data"].(map[string]any)["tasks"] = tasks[1:] // drop 2000
		return 200, body
	})
	f.on("GET tasks/2000", func(*recorded) (int, any) {
		return 404, `{"http_code":404,"msg":"Task not found","error_id":0,"data":{}}`
	})
	rep, err := f.client(t).CreateTasks(ctx, "305", titles(2))
	if err != nil {
		t.Fatal(err)
	}
	if n := f.gets(); n != 2 {
		t.Fatalf("GETs = %d, want 2 (one list page, one single read)", n)
	}
	r := rep.Results[0]
	if r.Status != "created" || r.TaskID != "2000" || r.Task == nil || r.Task.Title != "t0" || len(r.Task.Warnings) != 1 ||
		!strings.Contains(r.Task.Warnings[0], "created but not verified") || !strings.Contains(r.Task.Warnings[0], "Task not found") ||
		!strings.Contains(r.Task.Warnings[0], "check with fc_task_get before retrying") {
		t.Fatalf("row 0 = %+v %+v", r, r.Task)
	}
	if r := rep.Results[1]; r.Status != "created" || len(r.Task.Warnings) != 0 {
		t.Fatalf("row 1 = %+v", r.Task)
	}
	if *rep.Created != 2 || rep.Failed != 0 {
		t.Fatalf("counts: created %d failed %d", *rep.Created, rep.Failed)
	}
}

func TestBulkCreateListReadFailsAllUnverified(t *testing.T) {
	f := newFake(t)
	cr := &creator{}
	f.on("POST tasks", cr.post)
	f.on("GET tasks", func(*recorded) (int, any) {
		return 400, `{"http_code":400,"msg":"Bad request","error_id":0,"data":{}}`
	})
	rep, err := f.client(t).CreateTasks(ctx, "305", titles(3))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rep.Results {
		if r.Status != "created" || r.Task == nil || len(r.Task.Warnings) != 1 ||
			!strings.Contains(r.Task.Warnings[0], "created but not verified, reading it back failed: ") ||
			!strings.Contains(r.Task.Warnings[0], "Bad request") {
			t.Fatalf("row %d = %+v %+v", r.Index, r, r.Task)
		}
	}
	if *rep.Created != 3 || rep.Failed != 0 || len(f.calls("GET tasks")) != 1 {
		t.Fatalf("created %d failed %d list reads %d", *rep.Created, rep.Failed, len(f.calls("GET tasks")))
	}
}

// After a 429 the limiter blocks requests for a while, so the final read
// fails without being sent and the rows created so far are unverified.
func TestBulkCreateRateLimitedLeavesCreatedUnverified(t *testing.T) {
	f := newFake(t)
	cr := &creator{}
	f.on("POST tasks", func(r *recorded) (int, any) {
		if r.Body["title"] == "t2" {
			return 429, tooMany
		}
		return cr.post(r)
	})
	f.on("GET tasks", cr.list)
	rep, err := f.client(t).CreateTasks(ctx, "305", titles(4))
	if err != nil {
		t.Fatal(err)
	}
	checkRateLimitedRun(t, rep)
	if n := len(f.calls("GET tasks")); n != 0 {
		t.Fatalf("list reads = %d, want 0 during the block", n)
	}
	for _, r := range rep.Results[:2] {
		if len(r.Task.Warnings) != 1 || !strings.Contains(r.Task.Warnings[0], "created but not verified") ||
			!strings.Contains(r.Task.Warnings[0], "rate limited") {
			t.Fatalf("row %d = %+v", r.Index, r.Task)
		}
	}
}

// Once the block is over, the final read checks the rows created before
// the 429.
func TestBulkCreateRateLimitedChecksCreatedAfterBlock(t *testing.T) {
	f := newFake(t)
	cr := &creator{}
	// The clock jumps 61 s on every reading after the first 429, so the
	// 60 s block is over by the time the list read waits for its turn.
	var mu sync.Mutex
	now, limited := time.Now(), false
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		if limited {
			now = now.Add(61 * time.Second)
		}
		return now
	}
	f.on("POST tasks", func(r *recorded) (int, any) {
		if r.Body["title"] == "t2" {
			mu.Lock()
			limited = true
			mu.Unlock()
			return 429, tooMany
		}
		return cr.post(r)
	})
	f.on("GET tasks", cr.list)
	c, err := New(Config{APIKey: "k", APISecret: "s", BaseURL: f.srv.URL + "/api/v1", MinInterval: time.Millisecond,
		Backoff: []time.Duration{time.Millisecond, time.Millisecond}, Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := c.CreateTasks(ctx, "305", titles(4))
	if err != nil {
		t.Fatal(err)
	}
	checkRateLimitedRun(t, rep)
	if n := len(f.calls("GET tasks")); n != 1 {
		t.Fatalf("list reads = %d, want 1", n)
	}
	for _, r := range rep.Results[:2] {
		if len(r.Task.Warnings) != 0 || r.Task.ListID != "272" {
			t.Fatalf("row %d = %+v", r.Index, r.Task)
		}
	}
}

// checkRateLimitedRun checks a run of t0..t3 where t2 got a 429: two rows
// created, t2 failed, t3 not attempted.
func checkRateLimitedRun(t *testing.T, rep BulkReport) {
	t.Helper()
	if *rep.Created != 2 || rep.Failed != 2 {
		t.Fatalf("counts: created %d failed %d", *rep.Created, rep.Failed)
	}
	for _, r := range rep.Results[:2] {
		if r.Status != "created" || r.Task == nil {
			t.Fatalf("row %d = %+v", r.Index, r)
		}
	}
	if r := rep.Results[2]; r.Status != "error" || !strings.Contains(r.Error, "rate limited") {
		t.Fatalf("row 2 = %+v", r)
	}
	if r := rep.Results[3]; r.Status != "error" || !strings.HasPrefix(r.Error, "not attempted: rate limited") {
		t.Fatalf("row 3 = %+v", r)
	}
}

func TestBulkCreatePagesUntilAllFound(t *testing.T) {
	f := newFake(t)
	cr := &creator{}
	f.on("POST tasks", cr.post)
	others := make([]any, pageSize)
	for i := range others {
		others[i] = map[string]any{"id": strconv.Itoa(100 + i), "title": "old", "project_id": "305", "list_id": "1"}
	}
	f.on("GET tasks", func(r *recorded) (int, any) {
		switch r.Query.Get("offset") {
		case "0":
			return 200, okMore(map[string]any{"tasks": others}, true)
		case strconv.Itoa(pageSize):
			_, body := cr.list(r)
			body.(map[string]any)["meta"] = map[string]any{"has_more": true}
			return 200, body
		}
		t.Errorf("read past the page with the new tasks: offset %s", r.Query.Get("offset"))
		return 200, okMore(map[string]any{"tasks": []any{}}, false)
	})
	rep, err := f.client(t).CreateTasks(ctx, "305", titles(3))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(f.calls("GET tasks")); n != 2 {
		t.Fatalf("list reads = %d, want 2", n)
	}
	for _, r := range rep.Results {
		if r.Status != "created" || len(r.Task.Warnings) != 0 || r.Task.ListID != "272" {
			t.Fatalf("row %d = %+v", r.Index, r.Task)
		}
	}
}

func TestBulkCreateTrustedRowsSkipTheRead(t *testing.T) {
	f := newFake(t)
	n := 0
	f.on("POST tasks", func(r *recorded) (int, any) {
		n++
		task := map[string]any{"id": strconv.Itoa(2000 + n), "title": r.Body["title"], "list_id": "272", "priority": 1}
		if v, ok := r.Body["ms_id"]; ok {
			task["ms_id"] = v
		}
		return 200, ok(map[string]any{"tasks": []any{task}})
	})
	f.on("GET tasks", func(*recorded) (int, any) {
		return 200, ok(map[string]any{"tasks": []any{
			map[string]any{"id": "2003", "title": "m", "list_id": "272", "ms_id": "318"},
		}})
	})
	c := trusting(t, f)
	// All rows trusted: no read at all. The POST response has priority 1.
	rep, err := c.CreateTasks(ctx, "305", []NewTask{{Title: "a"}, {Title: "b", Fields: TaskFields{Priority: num(3)}}})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(f.calls("GET tasks")); n != 0 {
		t.Fatalf("list reads = %d, want 0", n)
	}
	if w := rep.Results[1].Task.Warnings; len(w) != 1 || !strings.Contains(w[0], "priority") {
		t.Fatalf("row 1 warnings = %v", w)
	}
	// A row that sets a milestone is always read back.
	rep, err = c.CreateTasks(ctx, "305", []NewTask{{Title: "m", Fields: TaskFields{MilestoneID: str("318")}}})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(f.calls("GET tasks")); n != 1 {
		t.Fatalf("list reads = %d, want 1", n)
	}
	if r := rep.Results[0]; r.TaskID != "2003" || len(r.Task.Warnings) != 0 || r.Task.MilestoneID == nil {
		t.Fatalf("row = %+v %+v", r, r.Task)
	}
}

func TestBulkCreateListReadSendsCreatedDateFilter(t *testing.T) {
	f := newFake(t)
	cr := &creator{}
	f.on("POST tasks", cr.post)
	f.on("GET tasks", cr.list)
	// 00:30 UTC on March 1st is still February 28th west of UTC.
	now := time.Date(2026, 3, 1, 0, 30, 0, 0, time.UTC)
	c, err := New(Config{APIKey: "k", APISecret: "s", BaseURL: f.srv.URL + "/api/v1", MinInterval: time.Millisecond,
		Backoff: []time.Duration{time.Millisecond}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateTasks(ctx, "305", titles(2)); err != nil {
		t.Fatal(err)
	}
	gets := f.calls("GET tasks")
	if len(gets) != 1 || gets[0].Query.Get("created_date[from]") != "2026-02-27" || gets[0].Query.Get("project_id") != "305" {
		t.Fatalf("list reads = %v, want one with created_date[from]=2026-02-27", gets)
	}
}

// A server that ignores the date filter, in a 5,000-task project, with the
// new tasks on the last page: the read stops after 3 pages and the rest is
// single reads, never more than one GET per row.
func TestBulkCreateBigProjectStaysInBudget(t *testing.T) {
	for _, rows := range []int{1, 2, 3, 4, 10, MaxBulkRows} {
		t.Run(strconv.Itoa(rows), func(t *testing.T) {
			f := newFake(t)
			cr := &creator{}
			f.on("POST tasks", cr.post)
			f.on("GET tasks", cr.bigList(5000))
			onSingles(f, rows, cr.single)
			rep, err := f.client(t).CreateTasks(ctx, "305", titles(rows))
			if err != nil {
				t.Fatal(err)
			}
			pages := min(rows, listPagesMax)
			if n := len(f.calls("GET tasks")); n != pages {
				t.Fatalf("list pages = %d, want %d", n, pages)
			}
			if n := f.gets(); n != rows {
				t.Fatalf("GETs = %d, want %d", n, rows)
			}
			// The single reads go to the first rows, the last ones are
			// left unverified.
			for i, r := range rep.Results {
				if r.Status != "created" || r.Task == nil {
					t.Fatalf("row %d = %+v", i, r)
				}
				verified := i < rows-pages
				if verified && (len(r.Task.Warnings) != 0 || r.Task.ListID != "272") {
					t.Fatalf("row %d = %+v, want verified", i, r.Task)
				}
				if !verified && (len(r.Task.Warnings) != 1 || !strings.Contains(r.Task.Warnings[0], "not found in the task list pages read")) {
					t.Fatalf("row %d = %+v, want not verified", i, r.Task)
				}
			}
		})
	}
}

// With the filter working, a task the list doesn't show (say a subtask)
// is read on its own.
func TestBulkCreateMissingTaskFallsBackToSingleRead(t *testing.T) {
	f := newFake(t)
	cr := &creator{}
	f.on("POST tasks", cr.post)
	f.on("GET tasks", func(r *recorded) (int, any) {
		_, body := cr.list(r)
		tasks := body.(map[string]any)["data"].(map[string]any)["tasks"].([]any)
		body.(map[string]any)["data"].(map[string]any)["tasks"] = tasks[:3] // drop 2003, 2004
		return 200, body
	})
	onSingles(f, 5, cr.single)
	rep, err := f.client(t).CreateTasks(ctx, "305", titles(5))
	if err != nil {
		t.Fatal(err)
	}
	if n, singles := len(f.calls("GET tasks")), f.gets()-1; n != 1 || singles != 2 ||
		len(f.calls("GET tasks/2003")) != 1 || len(f.calls("GET tasks/2004")) != 1 {
		t.Fatalf("list pages %d, single reads %d, want 1 and 2 (2003, 2004)", n, singles)
	}
	for i, r := range rep.Results {
		if r.Status != "created" || len(r.Task.Warnings) != 0 || r.Task.ListID != "272" || r.Task.Comments != nil {
			t.Fatalf("row %d = %+v", i, r.Task)
		}
	}
}

// A single read that fails with something other than a 404 stops the
// others: the API is failing and each one would cost time.
func TestBulkCreateSingleReadErrorStopsTheRest(t *testing.T) {
	f := newFake(t)
	cr := &creator{}
	f.on("POST tasks", cr.post)
	f.on("GET tasks", func(*recorded) (int, any) {
		return 200, okMore(map[string]any{"tasks": []any{}}, false)
	})
	onSingles(f, 4, func(*recorded) (int, any) {
		return 403, `{"http_code":403,"msg":"Forbidden","error_id":0,"data":{}}`
	})
	rep, err := f.client(t).CreateTasks(ctx, "305", titles(4))
	if err != nil {
		t.Fatal(err)
	}
	if n := f.gets(); n != 2 {
		t.Fatalf("GETs = %d, want 2 (one list page, one single read)", n)
	}
	if w := rep.Results[0].Task.Warnings; len(w) != 1 || !strings.Contains(w[0], "Forbidden") {
		t.Fatalf("row 0 warnings = %v", w)
	}
	for _, r := range rep.Results[1:] {
		if r.Status != "created" || len(r.Task.Warnings) != 1 || !strings.Contains(r.Task.Warnings[0], "not found in the task list pages read") {
			t.Fatalf("row %d = %+v", r.Index, r.Task)
		}
	}
}
