package freedcamp

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

var ctx = context.Background()

func str(s string) *string { return &s }
func num(n int) *int       { return &n }

func TestTasksFilters(t *testing.T) {
	f := newFake(t)
	f.json("GET tasks", fixture(t, "tasks_page"))
	c := f.client(t)

	got, err := c.findTasks(ctx, TaskFilter{ProjectID: "305", Status: "open"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	q := f.calls("GET tasks")[0].Query
	if q.Get("project_id") != "305" || strings.Join(q["status[]"], ",") != "0,2" {
		t.Fatalf("query = %v", q)
	}
	// The fake ignores the filter and returns the completed task too; it
	// must still be filtered out locally.
	if len(got) != 2 || got[0].ID != "1524" || got[1].ID != "1525" {
		t.Fatalf("got %+v", got)
	}
	if got[1].ParentID == nil || *got[1].ParentID != "1524" {
		t.Fatalf("parent not mapped: %+v", got[1])
	}
	if got[0].AssignedTo == nil || *got[0].AssignedTo != "Kate I." || got[0].ListName != "new" {
		t.Fatalf("mapping: %+v", got[0])
	}

	got, err = c.findTasks(ctx, TaskFilter{ProjectID: "305", ListID: "276"}, 0)
	if err != nil || len(got) != 1 || got[0].ID != "1530" {
		t.Fatalf("list filter: %+v %v", got, err)
	}
	if got[0].AssignedToID != nil {
		t.Fatalf("assigned_to_id 0 means nobody, got %v", *got[0].AssignedToID)
	}

	got, err = c.findTasks(ctx, TaskFilter{ProjectID: "305", Query: "CHANGELOG"}, 5)
	if err != nil || len(got) != 1 || got[0].ID != "1525" {
		t.Fatalf("query filter: %+v %v", got, err)
	}

	got, err = c.findTasks(ctx, TaskFilter{ProjectID: "305", AssignedTo: "13"}, 0)
	if err != nil || len(got) != 1 || got[0].ID != "1524" {
		t.Fatalf("assignee filter: %+v %v", got, err)
	}
	if last := f.calls("GET tasks"); last[len(last)-1].Query.Get("assigned_to_id[]") != "13" {
		t.Fatalf("assignee not sent server-side: %v", last[len(last)-1].Query)
	}

	if _, err := c.findTasks(ctx, TaskFilter{ProjectID: "305", Status: "nope"}, 0); err == nil {
		t.Fatal("bad status should fail")
	}
}

func TestTasksLimitStopsPaging(t *testing.T) {
	f := newFake(t)
	page := fixture(t, "tasks_page")
	page["meta"] = map[string]any{"has_more": true, "total_count": 999}
	f.json("GET tasks", page)
	got, err := f.client(t).FindTasks(ctx, TaskFilter{ProjectID: "305", Limit: 2})
	if err != nil || len(got.Tasks) != 2 || !got.Truncated {
		t.Fatalf("got %+v, %v", got, err)
	}
	if n := len(f.calls("GET tasks")); n != 1 {
		t.Fatalf("made %d calls, want 1", n)
	}
}

func TestTaskGetStripsCommentHTML(t *testing.T) {
	f := newFake(t)
	f.json("GET tasks/1528", fixture(t, "task_1528"))
	task, err := f.client(t).Task(ctx, "1528")
	if err != nil {
		t.Fatal(err)
	}
	if len(task.Comments) != 1 || task.Comments[0].Text != "ghngfhnf & more" || task.Comments[0].Author != "Kate I." || task.Comments[0].AuthorID != "167" {
		t.Fatalf("comments = %+v", task.Comments)
	}
	if task.StatusTitle != "No Progress" || task.Priority != 1 {
		t.Fatalf("task = %+v", task)
	}
}

func TestTaskNotFound(t *testing.T) {
	f := newFake(t)
	f.json("GET tasks/9", ok(map[string]any{"tasks": []any{}}))
	if _, err := f.client(t).Task(ctx, "9"); !IsNotFound(err) {
		t.Fatalf("err = %v", err)
	}
}

func TestCreateTaskBodyAndWarnings(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks", ok(map[string]any{"tasks": []any{map[string]any{"id": "1528"}}}))
	f.json("GET tasks/1528", fixture(t, "task_1528"))
	task, err := f.client(t).CreateTask(ctx, "305", TaskFields{
		Title: str("tngfng"), ListID: str("272"), DueDate: str("2026-12-31"), MilestoneID: str("318"), Priority: num(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	b := f.calls("POST tasks")[0].Body
	if b["project_id"] != "305" || b["list_id"] != "272" || b["ms_id"] != "318" || b["due_date"] != "2026-12-31" {
		t.Fatalf("body = %v", b)
	}
	if _, ok := b["task_group_id"]; ok {
		t.Fatal("task_group_id sent, the docs use list_id")
	}
	// The fixture has no due date and no milestone: both must be flagged.
	joined := strings.Join(task.Warnings, "\n")
	if !strings.Contains(joined, "due_date") || !strings.Contains(joined, "milestone_id") || strings.Contains(joined, "title") {
		t.Fatalf("warnings = %v", task.Warnings)
	}
}

func TestCreateTaskRejectsBadDate(t *testing.T) {
	f := newFake(t)
	_, err := f.client(t).CreateTask(ctx, "1", TaskFields{Title: str("x"), DueDate: str("31/12/2026")})
	var v *ValidationError
	if !errors.As(err, &v) {
		t.Fatalf("err = %v", err)
	}
	if len(f.calls("POST tasks")) != 0 {
		t.Fatal("nothing should be sent")
	}
}

func TestUpdateStatusFailsWhenItDoesNotStick(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks/1528", ok(map[string]any{}))
	f.json("GET tasks/1528", fixture(t, "task_1528")) // still status 0
	_, err := f.client(t).UpdateTask(ctx, "1528", TaskFields{Status: str("completed")})
	if err == nil || !strings.Contains(err.Error(), "status not saved") || !strings.Contains(err.Error(), `status was sent as "completed"`) {
		t.Fatalf("err = %v", err)
	}
	if got := f.calls("POST tasks/1528")[0].Body["status"]; got != float64(1) {
		t.Fatalf("completed must be sent as 1, got %v", got)
	}
}

func TestDeleteTaskChecksItIsGone(t *testing.T) {
	f := newFake(t)
	f.on("DELETE tasks/5", func(*recorded) (int, any) { return 200, "" }) // empty body
	f.on("GET tasks/5", func(*recorded) (int, any) {
		return 404, `{"http_code":404,"msg":"Not found","error_id":0,"data":{}}`
	})
	res, err := f.client(t).DeleteTask(ctx, "5")
	if err != nil || !res.Deleted {
		t.Fatalf("%+v %v", res, err)
	}
}

// Only a 404 proves the task is gone. Other read errors keep the delete
// (it was accepted) but say it wasn't confirmed.
func TestDeleteTaskUnconfirmedIsAWarning(t *testing.T) {
	for _, status := range []int{401, 403, 410, 429} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			f := newFake(t)
			f.on("DELETE tasks/5", func(*recorded) (int, any) { return 200, "" })
			f.on("GET tasks/5", func(*recorded) (int, any) {
				return status, fmt.Sprintf(`{"http_code":%d,"msg":"nope","error_id":0,"data":{}}`, status)
			})
			res, err := f.client(t).DeleteTask(ctx, "5")
			if err != nil || !res.Deleted || len(res.Warnings) != 1 ||
				!strings.Contains(res.Warnings[0], "not confirmed") || !strings.Contains(res.Warnings[0], "before retrying") {
				t.Fatalf("%+v %v", res, err)
			}
			if n := len(f.calls("DELETE tasks/5")); n != 1 {
				t.Fatalf("DELETE sent %d times", n)
			}
		})
	}
}

func TestDeleteTaskStillThereIsAnError(t *testing.T) {
	f := newFake(t)
	f.on("DELETE tasks/1528", func(*recorded) (int, any) { return 200, "" })
	f.json("GET tasks/1528", fixture(t, "task_1528"))
	if _, err := f.client(t).DeleteTask(ctx, "1528"); err == nil || !strings.Contains(err.Error(), "still exists") {
		t.Fatalf("err = %v", err)
	}
}

func TestCreateSubtaskWarnsWhenParentDidNotStick(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks", fixture(t, "task_1528")) // h_parent_id is empty
	task, err := f.client(t).CreateTask(ctx, "305", TaskFields{Title: str("tngfng"), ParentID: str("1524")})
	if err != nil {
		t.Fatal(err)
	}
	if f.calls("POST tasks")[0].Body["h_parent_id"] != "1524" {
		t.Fatalf("body = %v", f.calls("POST tasks")[0].Body)
	}
	if task.ID != "1528" || len(task.Warnings) != 1 || !strings.Contains(task.Warnings[0], `parent_id was sent as "1524"`) {
		t.Fatalf("task = %+v", task)
	}
}

func TestCreateSubtaskParentMatches(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks", ok(map[string]any{"tasks": []any{
		map[string]any{"id": "1525", "title": "sub", "h_parent_id": "1524", "list_id": "272"},
	}}))
	task, err := f.client(t).CreateTask(ctx, "305", TaskFields{Title: str("sub"), ParentID: str("1524")})
	if err != nil || len(task.Warnings) != 0 || task.ParentID == nil || *task.ParentID != "1524" {
		t.Fatalf("%+v %v", task, err)
	}
}

func TestBulkCreateWarnsWhenParentDidNotStick(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks", fixture(t, "task_1528"))
	rep, err := f.client(t).CreateTasks(ctx, "305", []NewTask{{Title: "tngfng", Fields: TaskFields{ParentID: str("1524")}}})
	if err != nil {
		t.Fatal(err)
	}
	r := rep.Results[0]
	if r.Status != "created" || r.TaskID != "1528" || r.Task == nil || len(r.Task.Warnings) != 1 ||
		!strings.Contains(r.Task.Warnings[0], "parent_id") {
		t.Fatalf("row = %+v", r)
	}
}

func TestProjects(t *testing.T) {
	f := newFake(t)
	f.json("GET projects", fixture(t, "projects"))
	c := f.client(t)
	ps, err := c.Projects(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 1 || ps[0].GroupID != "267229" || ps[0].GroupName != "Clients" || len(ps[0].Apps) != 3 {
		t.Fatalf("got %+v", ps)
	}
	ps, _ = c.Projects(ctx, true)
	if len(ps) != 2 || ps[1].Active || len(ps[1].Apps) != 1 || ps[1].Apps[0] != 2 {
		t.Fatalf("with archived: %+v", ps)
	}
}

func TestCreateProjectNeverSendsGroupName(t *testing.T) {
	f := newFake(t)
	f.json("POST projects", ok(map[string]any{"projects": []any{map[string]any{"project_id": "415078"}}}))
	f.json("GET projects/415078", fixture(t, "projects"))
	p, err := f.client(t).CreateProject(ctx, "Website", "267229", "Main site")
	if err != nil {
		t.Fatal(err)
	}
	b := f.calls("POST projects")[0].Body
	if _, ok := b["group_name"]; ok {
		t.Fatal("group_name must never be sent: it creates a duplicate group")
	}
	if b["group_id"] != "267229" || b["project_name"] != "Website" || b["project_description"] != "Main site" {
		t.Fatalf("body = %v", b)
	}
	if p.ProjectID != "415078" {
		t.Fatalf("p = %+v", p)
	}
}

func TestCreateProjectWrongGroup(t *testing.T) {
	f := newFake(t)
	f.json("POST projects", ok(map[string]any{"projects": []any{map[string]any{"project_id": "415078"}}}))
	f.json("GET projects/415078", fixture(t, "projects"))
	if _, err := f.client(t).CreateProject(ctx, "Website", "999", ""); err == nil {
		t.Fatal("a project that landed in another group must be reported")
	}
}

func TestArchiveProject(t *testing.T) {
	f := newFake(t)
	active := true
	f.on("GET projects/415078", func(*recorded) (int, any) {
		p := fixture(t, "projects")
		proj := p["data"].(map[string]any)["projects"].([]any)[0].(map[string]any)
		proj["f_active"] = active
		return 200, p
	})
	f.on("POST projects/415078", func(*recorded) (int, any) { active = false; return 200, ok(map[string]any{}) })
	res, err := f.client(t).ArchiveProject(ctx, "415078")
	if err != nil || !res.Archived {
		t.Fatalf("%+v %v", res, err)
	}
	b := f.calls("POST projects/415078")[0].Body
	if b["f_active"] != false || b["project_name"] != "Website" || b["project_color"] != "A86D54" || b["group_id"] != "267229" {
		t.Fatalf("body = %v", b)
	}
	if _, ok := b["group_name"]; ok {
		t.Fatal("group_name must never be sent")
	}
}

func TestArchiveProjectNoOpIsAnError(t *testing.T) {
	f := newFake(t)
	f.json("GET projects/415078", fixture(t, "projects"))
	f.json("POST projects/415078", ok(map[string]any{}))
	if _, err := f.client(t).ArchiveProject(ctx, "415078"); err == nil || !strings.Contains(err.Error(), "still active") {
		t.Fatalf("err = %v", err)
	}
}

func TestUsersOfProjectWithoutMemberList(t *testing.T) {
	f := newFake(t)
	f.json("GET projects/1", ok(map[string]any{"projects": []any{map[string]any{"project_id": "1", "project_name": "x"}}}))
	if _, err := f.client(t).Users(ctx, "1"); err == nil {
		t.Fatal("a missing member list must be an error, not an empty result")
	}
}

func TestMetaInsideData(t *testing.T) {
	f := newFake(t)
	f.on("GET milestones", func(r *recorded) (int, any) {
		more := r.Query.Get("offset") == "0"
		return 200, ok(map[string]any{"milestones": []any{map[string]any{"id": r.Query.Get("offset")}}, "meta": map[string]any{"has_more": more}})
	})
	ms, err := f.client(t).Milestones(ctx, "5")
	if err != nil || len(ms) != 2 {
		t.Fatalf("%+v %v", ms, err)
	}
}

func TestUsersOfProject(t *testing.T) {
	f := newFake(t)
	f.json("GET projects/415079", fixture(t, "projects"))
	f.json("GET users", ok(map[string]any{"users": []any{
		map[string]any{"user_id": "132942", "first_name": "F", "last_name": "L", "email": "f@x"},
		map[string]any{"user_id": "309953", "first_name": "", "last_name": "", "full_name": "Other", "email": nil},
	}}))
	us, err := f.client(t).Users(ctx, "415079")
	if err != nil || len(us) != 1 || us[0].Name != "F L" {
		t.Fatalf("%+v %v", us, err)
	}
}

func TestListsAppInPath(t *testing.T) {
	f := newFake(t)
	f.json("GET lists/3", ok(map[string]any{"lists": []any{map[string]any{"id": "27", "title": "General", "project_id": "561", "app_id": "3"}}}))
	ls, err := f.client(t).Lists(ctx, AppDiscussions, "561")
	if err != nil || len(ls) != 1 || ls[0].Title != "General" {
		t.Fatalf("%+v %v", ls, err)
	}
	if f.calls("GET lists/3")[0].Query.Get("project_id") != "561" {
		t.Fatal("project_id missing")
	}
}

func TestArchiveListReportsNoOp(t *testing.T) {
	f := newFake(t)
	f.json("POST lists/2/1409", ok(map[string]any{}))
	f.json("GET lists/2", ok(map[string]any{"lists": []any{map[string]any{"id": "1409", "title": "x"}}}))
	if _, err := f.client(t).ArchiveList(ctx, "1409"); err == nil || !strings.Contains(err.Error(), "still active") {
		t.Fatalf("err = %v", err)
	}
}

func TestMilestoneAppHint(t *testing.T) {
	f := newFake(t)
	f.on("GET milestones", func(*recorded) (int, any) {
		return 400, `{"http_code":400,"msg":"You have no access to this application","error_id":0,"data":{}}`
	})
	_, err := f.client(t).Milestones(ctx, "5")
	if err == nil || !strings.Contains(err.Error(), "Project Settings > Apps") {
		t.Fatalf("err = %v", err)
	}
}

func TestCreateMilestoneDefaultsPriority(t *testing.T) {
	f := newFake(t)
	f.json("POST milestones", ok(map[string]any{"milestones": []any{map[string]any{"id": "318"}}}))
	f.json("GET milestones/318", ok(map[string]any{"milestones": []any{map[string]any{"id": "318", "project_id": "561", "title": "M", "priority": 1, "status": 2}}}))
	m, err := f.client(t).CreateMilestone(ctx, "561", MilestoneFields{Title: str("M")})
	if err != nil {
		t.Fatal(err)
	}
	if f.calls("POST milestones")[0].Body["priority"] != float64(1) {
		t.Fatal("priority is required by the API and should default to 1")
	}
	if m.StatusTitle != "In Progress" || len(m.Warnings) != 0 {
		t.Fatalf("m = %+v", m)
	}
}

func TestDiscussionGet(t *testing.T) {
	f := newFake(t)
	f.json("GET discussions/9", fixture(t, "discussion_9"))
	f.json("GET lists/3", ok(map[string]any{"lists": []any{map[string]any{"id": "27", "title": "Planning"}}}))
	d, err := f.client(t).Discussion(ctx, "9")
	if err != nil {
		t.Fatal(err)
	}
	if d.Body != "Agenda:\n- scope\n- dates" {
		t.Fatalf("body = %q", d.Body)
	}
	if len(d.Comments) != 2 || d.Comments[0].ID != "601" || d.Comments[0].Text != "First <3" {
		t.Fatalf("comments should be oldest first: %+v", d.Comments)
	}
	if d.Author != "Kate I." || d.Topic != "Planning" || !d.Pinned {
		t.Fatalf("d = %+v", d)
	}
}

func TestDiscussionsFilters(t *testing.T) {
	f := newFake(t)
	f.json("GET discussions", ok(map[string]any{"discussions": []any{
		map[string]any{"id": "1", "list_id": "27", "title": "Sprint kickoff", "description": "<p>agenda</p>"},
		map[string]any{"id": "2", "list_id": "28", "title": "Lunch", "description": "<p>pizza</p>"},
	}}))
	f.json("GET lists/3", ok(map[string]any{"lists": []any{map[string]any{"id": "28", "title": "Random"}}}))
	c := f.client(t)
	ds, err := c.Discussions(ctx, DiscussionFilter{ProjectID: "561", Query: "PIZZA"})
	if err != nil || len(ds) != 1 || ds[0].ID != "2" || ds[0].Topic != "Random" || ds[0].Excerpt != "pizza" {
		t.Fatalf("%+v %v", ds, err)
	}
	ds, _ = c.Discussions(ctx, DiscussionFilter{ProjectID: "561", TopicID: "27"})
	if len(ds) != 1 || ds[0].ID != "1" {
		t.Fatalf("topic filter: %+v", ds)
	}
}

func TestCreateDiscussion(t *testing.T) {
	f := newFake(t)
	f.json("POST discussions", ok(map[string]any{"discussions": []any{map[string]any{"id": "9"}}}))
	f.json("GET discussions/9", fixture(t, "discussion_9"))
	f.json("GET lists/3", ok(map[string]any{"lists": []any{map[string]any{"id": "27", "title": "Planning"}}}))
	c := f.client(t)

	if _, err := c.CreateDiscussion(ctx, "561", DiscussionFields{Title: str("x")}); err == nil {
		t.Fatal("topic_id or new_topic is required")
	}
	if _, err := c.CreateDiscussion(ctx, "561", DiscussionFields{Title: str("x"), TopicID: str("1"), NewTopic: str("y")}); err == nil {
		t.Fatal("topic_id and new_topic together must fail")
	}

	d, err := c.CreateDiscussion(ctx, "561", DiscussionFields{
		Title: str("Sprint kickoff"), Body: str("<p>Agenda</p>"), NewTopic: str("Planning"), Pinned: func() *bool { b := true; return &b }(), Notify: []string{"202"},
	})
	if err != nil {
		t.Fatal(err)
	}
	b := f.calls("POST discussions")[0].Body
	if b["list_title"] != "Planning" || b["f_sticky"] != float64(1) || b["project_id"] != "561" || b["description"] != "<p>Agenda</p>" {
		t.Fatalf("body = %v", b)
	}
	if _, ok := b["list_id"]; ok {
		t.Fatal("list_id must not be sent with list_title")
	}
	if len(d.Warnings) != 0 {
		t.Fatalf("warnings = %v", d.Warnings)
	}
}

func TestReplyUsesDiscussionsApp(t *testing.T) {
	f := newFake(t)
	f.json("POST comments", ok(map[string]any{"comments": []any{}}))
	f.json("GET discussions/9", fixture(t, "discussion_9"))
	f.json("GET lists/3", ok(map[string]any{"lists": []any{}}))
	if _, err := f.client(t).ReplyToDiscussion(ctx, "9", "hi"); err != nil {
		t.Fatal(err)
	}
	b := f.calls("POST comments")[0].Body
	if b["app_id"] != "3" || b["item_id"] != "9" {
		t.Fatalf("body = %v", b)
	}
}

func TestUpdateDiscussionWarnsOnNoOp(t *testing.T) {
	f := newFake(t)
	f.json("POST discussions/9", ok(map[string]any{}))
	f.json("GET discussions/9", fixture(t, "discussion_9"))
	f.json("GET lists/3", ok(map[string]any{"lists": []any{}}))
	d, err := f.client(t).UpdateDiscussion(ctx, "9", DiscussionFields{Title: str("New title")})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Warnings) != 1 || !strings.Contains(d.Warnings[0], "title") {
		t.Fatalf("warnings = %v", d.Warnings)
	}
}

func TestBulkCreateKeepsGoing(t *testing.T) {
	f := newFake(t)
	n := 0
	f.on("POST tasks", func(r *recorded) (int, any) {
		n++
		if r.Body["title"] == "boom" {
			return 400, `{"http_code":400,"msg":"Bad request","error_id":0,"data":{}}`
		}
		return 200, ok(map[string]any{"tasks": []any{map[string]any{"id": "1528"}}})
	})
	f.json("GET tasks/1528", fixture(t, "task_1528"))
	rep, err := f.client(t).CreateTasks(ctx, "305", []NewTask{{Title: "tngfng"}, {Title: ""}, {Title: "boom"}, {Title: "tngfng"}})
	if err != nil {
		t.Fatal(err)
	}
	if *rep.Created != 2 || rep.Failed != 2 || rep.Results[1].Error == "" || rep.Results[2].Status != "error" || rep.Results[3].Status != "created" {
		t.Fatalf("report = %+v", rep)
	}
}

func TestBulkUpdateGroupsIntoBatches(t *testing.T) {
	f := newFake(t)
	f.on("POST tasks/batch", func(r *recorded) (int, any) {
		ids := r.Body["batch_ids"].([]any)
		var tasks []any
		errs := map[string]any{}
		for _, n := range ids {
			id := strconv.Itoa(int(n.(float64)))
			if id == "3" {
				errs["3"] = "no access"
				continue
			}
			task := map[string]any{"id": id, "title": "t", "status": 0, "priority": 0}
			if p, ok := r.Body["priority"]; ok {
				task["priority"] = p
			}
			if s, ok := r.Body["status_id"]; ok {
				task["status"] = s
			}
			tasks = append(tasks, task)
		}
		return 200, ok(map[string]any{"tasks": tasks, "errors": errs})
	})
	f.json("POST tasks/5", ok(map[string]any{}))
	f.json("GET tasks/5", ok(map[string]any{"tasks": []any{map[string]any{"id": "5", "title": "t", "list_id": "99"}}}))

	rep, err := f.client(t).UpdateTasks(ctx, []TaskUpdate{
		{TaskID: "1", Fields: TaskFields{Priority: num(3)}},
		{TaskID: "2", Fields: TaskFields{Priority: num(3)}},
		{TaskID: "3", Fields: TaskFields{Priority: num(3)}},
		{TaskID: "4", Fields: TaskFields{Status: str("completed")}},
		{TaskID: "5", Fields: TaskFields{ListID: str("99")}},
		{TaskID: "", Fields: TaskFields{Priority: num(1)}},
		{TaskID: "6", Fields: TaskFields{Status: str("done")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	batches := f.calls("POST tasks/batch")
	if len(batches) != 2 {
		t.Fatalf("want 2 batch calls (priority=3, status=completed), got %d", len(batches))
	}
	if ids := batches[0].Body["batch_ids"].([]any); len(ids) != 3 {
		t.Fatalf("first batch ids = %v", ids)
	}
	if batches[1].Body["status_id"] != float64(1) {
		t.Fatalf("batch status must be status_id=1, body = %v", batches[1].Body)
	}
	if len(f.calls("POST tasks/5")) != 1 {
		t.Fatal("a list change must go through a single edit")
	}
	want := []string{"updated", "updated", "error", "updated", "updated", "error", "error"}
	for i, w := range want {
		if rep.Results[i].Status != w {
			t.Errorf("row %d: status %s (%s), want %s", i, rep.Results[i].Status, rep.Results[i].Error, w)
		}
	}
	if rep.Results[2].Error != "no access" {
		t.Errorf("row 2 error = %q", rep.Results[2].Error)
	}
	if *rep.Updated != 4 || rep.Failed != 3 {
		t.Errorf("counts: updated %d failed %d", *rep.Updated, rep.Failed)
	}
}

func TestBulkUpdateFlagsSilentNoOp(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks/batch", ok(map[string]any{"tasks": []any{map[string]any{"id": "1", "title": "old"}}}))
	rep, _ := f.client(t).UpdateTasks(ctx, []TaskUpdate{
		{TaskID: "1", Fields: TaskFields{Title: str("new")}},
		{TaskID: "abc", Fields: TaskFields{Title: str("new")}},
	})
	// Same shape as a single edit: updated, with a warning.
	r := rep.Results[0]
	if r.Status != "updated" || r.Task == nil || len(r.Task.Warnings) != 1 || !strings.Contains(r.Task.Warnings[0], "title") {
		t.Fatalf("row = %+v", r)
	}
	if rep.Results[1].Status != "error" || !strings.Contains(rep.Results[1].Error, "number") {
		t.Fatalf("non-numeric id row = %+v", rep.Results[1])
	}
	if ids := f.calls("POST tasks/batch")[0].Body["batch_ids"].([]any); len(ids) != 1 || ids[0] != float64(1) {
		t.Fatalf("batch_ids must be numbers, got %v", ids)
	}
}

func TestBulkUpdateFailsRowWhenStatusOrAssigneeDoesNotStick(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks/batch", ok(map[string]any{"tasks": []any{
		map[string]any{"id": "1", "title": "a", "status": 0},
		map[string]any{"id": "2", "title": "b", "status": 0, "assigned_to_id": "7"},
		map[string]any{"id": "3", "title": "old", "status": 0},
	}}))
	rep, _ := f.client(t).UpdateTasks(ctx, []TaskUpdate{
		{TaskID: "1", Fields: TaskFields{Status: str("completed")}},
		{TaskID: "2", Fields: TaskFields{AssignedTo: str("9")}},
		{TaskID: "3", Fields: TaskFields{Title: str("new")}},
	})
	if r := rep.Results[0]; r.Status != "error" || !strings.Contains(r.Error, "status not saved") {
		t.Errorf("row 0 = %+v", r)
	}
	if r := rep.Results[1]; r.Status != "error" || !strings.Contains(r.Error, "assigned_to not saved") {
		t.Errorf("row 1 = %+v", r)
	}
	// Other fields that didn't stick are still only warnings.
	if r := rep.Results[2]; r.Status != "updated" || r.Task == nil || len(r.Task.Warnings) != 1 {
		t.Errorf("row 2 = %+v", r)
	}
	if *rep.Updated != 1 || rep.Failed != 2 {
		t.Errorf("counts: updated %d failed %d", *rep.Updated, rep.Failed)
	}
}

// Rows of one task could be split over batch calls, so the final value
// would depend on send order. They are rejected before anything is sent.
func TestBulkUpdateRejectsRepeatedTaskID(t *testing.T) {
	f := newFake(t) // no handlers: any request fails the test
	c := f.client(t)
	cases := [][]TaskUpdate{
		{
			{TaskID: "7", Fields: TaskFields{Priority: num(1)}},
			{TaskID: "7", Fields: TaskFields{Priority: num(2)}},
			{TaskID: "7", Fields: TaskFields{Priority: num(1)}},
		},
		{
			{TaskID: "7", Fields: TaskFields{Priority: num(1)}},
			{TaskID: "07", Fields: TaskFields{Title: str("x")}},
		},
	}
	for _, rows := range cases {
		_, err := c.UpdateTasks(ctx, rows)
		var v *ValidationError
		if !errors.As(err, &v) || !strings.Contains(err.Error(), "appears more than once; merge the rows") {
			t.Errorf("err = %v", err)
		}
	}
	if len(f.requests) != 0 {
		t.Errorf("sent %d requests", len(f.requests))
	}
}

func TestBulkRejectsTooManyRows(t *testing.T) {
	f := newFake(t) // no handlers: any request fails the test
	c := f.client(t)
	news := make([]NewTask, MaxBulkRows+1)
	updates := make([]TaskUpdate, MaxBulkRows+1)
	want := "too many rows (41); send at most 40 per call and split the rest"
	if _, err := c.CreateTasks(ctx, "5", news); err == nil || err.Error() != want {
		t.Errorf("create: err = %v", err)
	}
	if _, err := c.UpdateTasks(ctx, updates); err == nil || err.Error() != want {
		t.Errorf("update: err = %v", err)
	}
	if len(f.requests) != 0 {
		t.Errorf("sent %d requests", len(f.requests))
	}
}

func TestTsToDateUsesLocalZone(t *testing.T) {
	old := time.Local
	defer func() { time.Local = old }()
	time.Local = time.FixedZone("UTC+2", 2*3600)
	// Midnight 2026-03-10 in UTC+2 is 22:00 the day before in UTC.
	ts := time.Date(2026, 3, 10, 0, 0, 0, 0, time.Local).Unix()
	if got := tsToDate(FlexInt(ts)); got == nil || *got != "2026-03-10" {
		t.Fatalf("got %v", got)
	}
	if tsToDate(0) != nil || tsToDate(-3600) != nil {
		t.Fatal("zero and negative timestamps mean no date")
	}
}
