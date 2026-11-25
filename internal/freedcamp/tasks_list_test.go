package freedcamp

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

// tasksPage is a /tasks response with n top-level tasks.
func tasksPage(n int, hasMore bool) map[string]any {
	tasks := make([]any, 0, n)
	for i := range n {
		tasks = append(tasks, map[string]any{"id": strconv.Itoa(1000 + i), "title": "t", "list_id": "1", "status": 0})
	}
	return okMore(map[string]any{"tasks": tasks}, hasMore)
}

func TestFindTasksRows(t *testing.T) {
	f := newFake(t)
	f.json("GET tasks", fixture(t, "tasks_page"))
	res, err := f.client(t).FindTasks(ctx, TaskFilter{ProjectID: "305"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Truncated || res.Hint != "" || len(res.Tasks) != 3 {
		t.Fatalf("res = %+v", res)
	}
	b, _ := json.Marshal(res)
	got := string(b)
	want := `{"tasks":[` +
		`{"id":"1524","title":"Write the release notes","status":"todo","list_id":"272","assigned_to_id":"13"},` +
		`{"id":"1525","title":"Check the changelog","status":"in_progress","list_id":"272","parent_id":"1524","comments_count":1},` +
		`{"id":"1530","title":"Ship it","status":"completed","list_id":"276"}` +
		`],"truncated":false}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestFindTasksEmptyIsArray(t *testing.T) {
	f := newFake(t)
	f.json("GET tasks", tasksPage(0, false))
	res, err := f.client(t).FindTasks(ctx, TaskFilter{ProjectID: "305"})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(res); string(b) != `{"tasks":[],"truncated":false}` {
		t.Fatalf("got %s", b)
	}
}

func TestFindTasksDefaultLimitAndTruncation(t *testing.T) {
	f := newFake(t)
	f.json("GET tasks", tasksPage(60, true))
	res, err := f.client(t).FindTasks(ctx, TaskFilter{ProjectID: "305"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tasks) != 50 || !res.Truncated || res.Hint != "more tasks match; raise limit (max 200) or add filters" {
		t.Fatalf("got %d rows, truncated=%v, hint=%q", len(res.Tasks), res.Truncated, res.Hint)
	}
	// The 51st task was on the first page, so no second page is needed.
	if n := len(f.calls("GET tasks")); n != 1 {
		t.Fatalf("made %d calls, want 1", n)
	}
}

func TestFindTasksExactLimitIsNotTruncated(t *testing.T) {
	f := newFake(t)
	f.json("GET tasks", tasksPage(3, false))
	res, err := f.client(t).FindTasks(ctx, TaskFilter{ProjectID: "305", Limit: 3})
	if err != nil || len(res.Tasks) != 3 || res.Truncated {
		t.Fatalf("res = %+v, %v", res, err)
	}
}

func TestFindTasksExactLimitWithMorePages(t *testing.T) {
	// Exactly limit tasks on the first page and has_more set: the next page
	// is empty, so nothing was cut off.
	f := newFake(t)
	f.on("GET tasks", func(r *recorded) (int, any) {
		if r.Query.Get("offset") == "0" {
			return 200, tasksPage(3, true)
		}
		return 200, tasksPage(0, false)
	})
	res, err := f.client(t).FindTasks(ctx, TaskFilter{ProjectID: "305", Limit: 3})
	if err != nil || len(res.Tasks) != 3 || res.Truncated {
		t.Fatalf("res = %+v, %v", res, err)
	}
	if n := len(f.calls("GET tasks")); n != 2 {
		t.Fatalf("made %d calls, want 2", n)
	}
}

func TestFindTasksClampsLimit(t *testing.T) {
	f := newFake(t)
	f.json("GET tasks", tasksPage(205, false))
	res, err := f.client(t).FindTasks(ctx, TaskFilter{ProjectID: "305", Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tasks) != 200 || !res.Truncated || res.Hint != "more tasks match; add filters" {
		t.Fatalf("got %d rows, truncated=%v, hint=%q", len(res.Tasks), res.Truncated, res.Hint)
	}
	if _, err := f.client(t).FindTasks(ctx, TaskFilter{ProjectID: "305", Limit: -1}); err == nil {
		t.Fatal("negative limit should fail")
	}
}

func TestTasksUnassigned(t *testing.T) {
	f := newFake(t)
	f.json("GET tasks", fixture(t, "tasks_page"))
	got, err := f.client(t).findTasks(ctx, TaskFilter{ProjectID: "305", AssignedTo: "0"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	// 1525 has assigned_to_id null, 1530 has "0": both are unassigned.
	if len(got) != 2 || got[0].ID != "1525" || got[1].ID != "1530" {
		t.Fatalf("got %+v", got)
	}
	if q := f.calls("GET tasks")[0].Query; q.Has("assigned_to_id[]") {
		t.Fatalf("0 should not be sent to the server: %v", q)
	}
}

func TestTasksQueryMatchesPlainText(t *testing.T) {
	f := newFake(t)
	f.json("GET tasks", fixture(t, "tasks_page"))
	c := f.client(t)
	got, err := c.findTasks(ctx, TaskFilter{ProjectID: "305", Query: "<p>"}, 0)
	if err != nil || len(got) != 0 {
		t.Fatalf("tag names must not match: %+v %v", got, err)
	}
	got, err = c.findTasks(ctx, TaskFilter{ProjectID: "305", Query: "for 1.0"}, 0)
	if err != nil || len(got) != 1 || got[0].ID != "1524" {
		t.Fatalf("got %+v %v", got, err)
	}
	if got[0].Description != "For 1.0" {
		t.Fatalf("description = %q", got[0].Description)
	}
}

func TestTaskGetDescriptionIsPlainText(t *testing.T) {
	f := newFake(t)
	f.json("GET tasks/1528", fixture(t, "task_1528"))
	task, err := f.client(t).Task(ctx, "1528")
	if err != nil {
		t.Fatal(err)
	}
	if task.Description != "пат" {
		t.Fatalf("description = %q", task.Description)
	}
}

func TestUpdateTaskStatusAndAssignee(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks/1528", ok(map[string]any{}))
	f.json("GET tasks/1528", fixture(t, "task_1528")) // status 0, nobody assigned
	c := f.client(t)

	// Unassign: "0" is sent and matches the null assignee read back.
	task, err := c.UpdateTask(ctx, "1528", TaskFields{AssignedTo: str("0"), Status: str("todo")})
	if err != nil || len(task.Warnings) != 0 {
		t.Fatalf("task = %+v, %v", task, err)
	}
	b := f.calls("POST tasks/1528")[0].Body
	if b["assigned_to_id"] != "0" || b["status"] != float64(0) {
		t.Fatalf("body = %v", b)
	}

	// A status or assignee that doesn't stick is an error.
	if _, err = c.UpdateTask(ctx, "1528", TaskFields{Status: str("completed")}); err == nil || !strings.Contains(err.Error(), "status not saved") {
		t.Fatalf("status: err = %v", err)
	}
	if _, err = c.UpdateTask(ctx, "1528", TaskFields{AssignedTo: str("7")}); err == nil || !strings.Contains(err.Error(), "assigned_to not saved") {
		t.Fatalf("assign: err = %v", err)
	}

	if _, err := c.UpdateTask(ctx, "1528", TaskFields{AssignedTo: str("")}); err == nil {
		t.Fatal("empty assigned_to should fail")
	}
	if n := len(f.calls("POST tasks/1528")); n != 3 {
		t.Fatalf("made %d posts, want 3", n)
	}
}
