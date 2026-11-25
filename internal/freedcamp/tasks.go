package freedcamp

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

type rawComment struct {
	ID           FlexString `json:"id"`
	Description  string     `json:"description"`
	CreatedByID  FlexString `json:"created_by_id"`
	UserID       FlexString `json:"user_id"`
	UserFullName string     `json:"user_full_name"`
	CreatedTS    FlexInt    `json:"created_ts"`
}

// Comment is a comment on a task or a discussion, as plain text.
type Comment struct {
	ID       string  `json:"id"`
	Text     string  `json:"text"`
	AuthorID string  `json:"author_id"`
	Author   string  `json:"author,omitempty"`
	Created  *string `json:"created"`
}

func (r rawComment) comment() Comment {
	author := r.CreatedByID
	if author == "" {
		author = r.UserID
	}
	return Comment{
		ID:       string(r.ID),
		Text:     htmlToText(r.Description),
		AuthorID: string(author),
		Author:   r.UserFullName,
		Created:  tsToTime(r.CreatedTS),
	}
}

func comments(raws []rawComment) []Comment {
	out := make([]Comment, 0, len(raws))
	for _, r := range raws {
		out = append(out, r.comment())
	}
	return out
}

type rawTask struct {
	ID                 FlexString   `json:"id"`
	Title              string       `json:"title"`
	Description        string       `json:"description"`
	Status             FlexInt      `json:"status"`
	StatusTitle        string       `json:"status_title"`
	ProjectID          FlexString   `json:"project_id"`
	ListID             FlexString   `json:"list_id"`
	ListTitle          string       `json:"list_title"`
	AssignedToID       FlexString   `json:"assigned_to_id"`
	AssignedToFullname string       `json:"assigned_to_fullname"`
	DueTS              FlexInt      `json:"due_ts"`
	StartTS            FlexInt      `json:"start_ts"`
	MsID               FlexString   `json:"ms_id"`
	HParentID          FlexString   `json:"h_parent_id"`
	Priority           FlexInt      `json:"priority"`
	PriorityTitle      string       `json:"priority_title"`
	CommentsCount      FlexInt      `json:"comments_count"`
	URL                string       `json:"url"`
	Comments           []rawComment `json:"comments"`
}

// Task is a task as the tools return it.
type Task struct {
	ID            string    `json:"id"`
	Title         string    `json:"title"`
	Description   string    `json:"description"`
	Status        int       `json:"status"`
	StatusTitle   string    `json:"status_title"`
	ProjectID     string    `json:"project_id"`
	ListID        string    `json:"list_id"`
	ListName      string    `json:"list_name"`
	AssignedToID  *string   `json:"assigned_to_id"`
	AssignedTo    *string   `json:"assigned_to"`
	DueDate       *string   `json:"due_date"`
	StartDate     *string   `json:"start_date"`
	MilestoneID   *string   `json:"milestone_id"`
	ParentID      *string   `json:"parent_id"`
	Priority      int       `json:"priority"`
	PriorityTitle string    `json:"priority_title,omitempty"`
	CommentsCount int       `json:"comments_count"`
	URL           string    `json:"url,omitempty"`
	Comments      []Comment `json:"comments,omitempty"`
	// Warnings lists fields that were sent but didn't stick, found by
	// checking the task after a write.
	Warnings []string `json:"warnings,omitempty"`
	// DescriptionHTML is the description as Freedcamp stores it. Only
	// TaskGet with html set fills it.
	DescriptionHTML string `json:"description_html,omitempty"`
}

func (r rawTask) task(date func(FlexInt) *string) Task {
	t := Task{
		ID:            string(r.ID),
		Title:         r.Title,
		Description:   htmlToText(r.Description),
		Status:        int(r.Status),
		StatusTitle:   r.StatusTitle,
		ProjectID:     string(r.ProjectID),
		ListID:        string(r.ListID),
		ListName:      r.ListTitle,
		AssignedToID:  assignee(r.AssignedToID),
		DueDate:       date(r.DueTS),
		StartDate:     date(r.StartTS),
		MilestoneID:   assignee(r.MsID),
		ParentID:      assignee(r.HParentID),
		Priority:      int(r.Priority),
		PriorityTitle: r.PriorityTitle,
		CommentsCount: int(r.CommentsCount),
		URL:           r.URL,
	}
	if t.StatusTitle == "" {
		t.StatusTitle = statusLabel(t.Status)
	}
	if t.AssignedToID != nil && r.AssignedToFullname != "" {
		name := r.AssignedToFullname
		t.AssignedTo = &name
	}
	if r.Comments != nil {
		t.Comments = comments(r.Comments)
	}
	return t
}

// TaskFilter selects tasks in one project.
type TaskFilter struct {
	ProjectID   string
	Status      string // todo, in_progress, completed, open, all
	AssignedTo  string // user id, or "0" for unassigned
	ListID      string
	MilestoneID string
	Query       string
	Limit       int
}

// Limits of FindTasks.
const (
	defaultTaskLimit = 50
	maxTaskLimit     = 200
)

// TaskRow is the short form of a task used in lists.
type TaskRow struct {
	ID            string  `json:"id"`
	Title         string  `json:"title"`
	Status        string  `json:"status"`
	ListID        string  `json:"list_id"`
	AssignedToID  *string `json:"assigned_to_id,omitempty"`
	MilestoneID   *string `json:"milestone_id,omitempty"`
	DueDate       *string `json:"due_date,omitempty"`
	StartDate     *string `json:"start_date,omitempty"`
	ParentID      *string `json:"parent_id,omitempty"`
	CommentsCount int     `json:"comments_count,omitempty"`
}

// TaskResult is what FindTasks returns. Truncated is set when more tasks
// match than the limit.
type TaskResult struct {
	Tasks     []TaskRow `json:"tasks"`
	Truncated bool      `json:"truncated"`
	Hint      string    `json:"hint,omitempty"`
}

func (t Task) row() TaskRow {
	return TaskRow{
		ID: t.ID, Title: t.Title, Status: statusName(t.Status), ListID: t.ListID,
		AssignedToID: t.AssignedToID, MilestoneID: t.MilestoneID, DueDate: t.DueDate,
		StartDate: t.StartDate, ParentID: t.ParentID, CommentsCount: t.CommentsCount,
	}
}

// statusName is the name used by the tools (todo, in_progress, completed)
// for a status code.
func statusName(code int) string {
	for name, c := range statusCodes {
		if c == code {
			return name
		}
	}
	return strconv.Itoa(code)
}

// FindTasks lists tasks for the fc_tasks tool: short rows, a limit of 50
// by default and 200 at most, and a flag when more tasks match.
func (c *Client) FindTasks(ctx context.Context, f TaskFilter) (TaskResult, error) {
	limit := f.Limit
	switch {
	case limit < 0:
		return TaskResult{}, invalid("limit must be positive")
	case limit == 0:
		limit = defaultTaskLimit
	case limit > maxTaskLimit:
		limit = maxTaskLimit
	}
	// One more than the limit tells whether there are more.
	tasks, err := c.findTasks(ctx, f, limit+1)
	if err != nil {
		return TaskResult{}, err
	}
	res := TaskResult{Tasks: make([]TaskRow, 0, min(len(tasks), limit))}
	if len(tasks) > limit {
		tasks = tasks[:limit]
		res.Truncated = true
		res.Hint = "more tasks match; raise limit (max 200) or add filters"
		if limit == maxTaskLimit {
			res.Hint = "more tasks match; add filters"
		}
	}
	for _, t := range tasks {
		res.Tasks = append(res.Tasks, t.row())
	}
	return res, nil
}

// findTasks returns up to upTo matching tasks, or all of them if upTo is 0.
// It stops paging as soon as it has enough.
//
// Status and assignee are sent as the documented server-side filters
// (status[] and assigned_to_id[]) and applied again locally, so the result
// is right either way. The docs have no filter for list, milestone or text,
// so those are local only, and the limit applies after them.
//
// Tasks come back in the API's order: grouped by task list, then by the
// order set in the UI, with subtasks after their parent.
func (c *Client) findTasks(ctx context.Context, f TaskFilter, upTo int) ([]Task, error) {
	if f.ProjectID == "" {
		return nil, invalid("project_id is required")
	}
	var codes []int
	switch f.Status {
	case "", "all":
	case "open":
		codes = []int{statusCodes["todo"], statusCodes["in_progress"]}
	default:
		code, ok := statusCodes[f.Status]
		if !ok {
			return nil, invalid("status must be one of todo, in_progress, completed, open, all (got %q)", f.Status)
		}
		codes = []int{code}
	}

	q := url.Values{"project_id": {f.ProjectID}}
	for _, code := range codes {
		q.Add("status[]", strconv.Itoa(code))
	}
	// "0" (unassigned) is filtered locally only: the docs don't say the
	// server filter takes it.
	if f.AssignedTo != "" && f.AssignedTo != "0" {
		q.Add("assigned_to_id[]", f.AssignedTo)
	}

	needle := strings.ToLower(f.Query)
	keep := func(t Task) bool {
		if codes != nil && !containsInt(codes, t.Status) {
			return false
		}
		switch {
		case f.AssignedTo == "":
		case f.AssignedTo == "0":
			if t.AssignedToID != nil {
				return false
			}
		case t.AssignedToID == nil || *t.AssignedToID != f.AssignedTo:
			return false
		}
		if f.ListID != "" && t.ListID != f.ListID {
			return false
		}
		if f.MilestoneID != "" && (t.MilestoneID == nil || *t.MilestoneID != f.MilestoneID) {
			return false
		}
		if needle != "" && !strings.Contains(strings.ToLower(t.Title), needle) && !strings.Contains(strings.ToLower(t.Description), needle) {
			return false
		}
		return true
	}

	var out []Task
	seen := 0
	date := c.dater(ctx)
	enough := func(raws []rawTask) bool {
		for _, r := range raws[seen:] {
			if t := r.task(date); keep(t) {
				out = append(out, t)
			}
		}
		seen = len(raws)
		return upTo > 0 && len(out) >= upTo
	}
	if _, err := getAll(ctx, c, "tasks", q, "tasks", enough); err != nil {
		return nil, err
	}
	if upTo > 0 && len(out) > upTo {
		out = out[:upTo]
	}
	if out == nil {
		out = []Task{}
	}
	return out, nil
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Task returns one task with its comments.
func (c *Client) Task(ctx context.Context, taskID string) (Task, error) {
	return c.TaskGet(ctx, taskID, false)
}

// TaskGet is Task for the fc_task_get tool. With html set it also returns
// the description's original HTML, so it can be edited and written back
// without losing formatting.
func (c *Client) TaskGet(ctx context.Context, taskID string, html bool) (Task, error) {
	if taskID == "" {
		return Task{}, invalid("task_id is required")
	}
	env, err := c.get(ctx, "tasks/"+url.PathEscape(taskID), nil)
	if err != nil {
		return Task{}, err
	}
	raws, err := items[rawTask](env, "tasks")
	if err != nil {
		return Task{}, err
	}
	if len(raws) == 0 {
		return Task{}, &Error{Status: 404, Message: fmt.Sprintf("task %s not found", taskID)}
	}
	t := raws[0].task(c.dater(ctx))
	if html {
		t.DescriptionHTML = raws[0].Description
	}
	if t.Comments == nil {
		t.Comments = []Comment{}
	}
	return t, nil
}

// taskIn returns the task with this id from a write response, if the
// response has it in full. A response with only the id doesn't count.
func taskIn(env *envelope, id string, date func(FlexInt) *string) (Task, bool) {
	raws, err := items[rawTask](env, "tasks")
	if err != nil || len(raws) == 0 || string(raws[0].ID) != id || raws[0].Title == "" {
		return Task{}, false
	}
	return raws[0].task(date), true
}

// writtenTask returns the task after a write and lists the fields that
// didn't stick. The task is read back with a GET. With TrustWriteResponse
// the write response is used instead when it has the task (the docs say it
// answers like a GET).
func (c *Client) writtenTask(ctx context.Context, env *envelope, id string, f TaskFields) (Task, error) {
	t, ok := c.fromResponse(ctx, env, id, f)
	if !ok {
		var err error
		if t, err = c.Task(ctx, id); err != nil {
			return Task{}, err
		}
	}
	t.Warnings = f.mismatches(t)
	return t, nil
}

// fromResponse returns the task from a write response, if
// TrustWriteResponse is on and the response has it. ms_id is not in the
// single-task docs, so a write that sets it never trusts the response.
func (c *Client) fromResponse(ctx context.Context, env *envelope, id string, f TaskFields) (Task, bool) {
	if !c.trustWrites || f.MilestoneID != nil {
		return Task{}, false
	}
	return taskIn(env, id, c.dater(ctx))
}

// TaskFields are the editable fields of a task. Nil means "don't change".
type TaskFields struct {
	Title       *string
	Description *string
	DueDate     *string
	StartDate   *string
	Priority    *int
	ListID      *string
	MilestoneID *string
	ParentID    *string
	AssignedTo  *string
	Status      *string // todo, in_progress, completed
}

func (f TaskFields) empty() bool {
	return f.Title == nil && f.Description == nil && f.DueDate == nil && f.StartDate == nil && f.Priority == nil &&
		f.ListID == nil && f.MilestoneID == nil && f.ParentID == nil && f.AssignedTo == nil && f.Status == nil
}

func (f TaskFields) validate() error {
	if f.DueDate != nil {
		if err := checkDate("due_date", *f.DueDate); err != nil {
			return err
		}
	}
	if f.StartDate != nil {
		if err := checkDate("start_date", *f.StartDate); err != nil {
			return err
		}
	}
	if f.Priority != nil && (*f.Priority < 0 || *f.Priority > 3) {
		return invalid("priority must be 0 (none) to 3 (high), got %d", *f.Priority)
	}
	if f.Status != nil {
		if _, ok := statusCodes[*f.Status]; !ok {
			return invalid("status must be one of todo, in_progress, completed (got %q)", *f.Status)
		}
	}
	if f.AssignedTo != nil && *f.AssignedTo == "" {
		return invalid("assigned_to must be a user id, 0 for nobody or -1 for everyone")
	}
	return nil
}

// body builds the request body for /tasks add and edit.
//
// The milestone field is ms_id. The single-task add/edit docs don't list
// it, but the batch edit docs do, and milestone_id is silently ignored.
func (f TaskFields) body() map[string]any {
	b := map[string]any{}
	if f.Title != nil {
		b["title"] = *f.Title
	}
	if f.Description != nil {
		b["description"] = *f.Description
	}
	if f.DueDate != nil {
		// Always a YYYY-MM-DD string: an integer is accepted with 200 OK
		// and wipes the date.
		b["due_date"] = *f.DueDate
	}
	if f.StartDate != nil {
		b["start_date"] = *f.StartDate // same as due_date
	}
	if f.Priority != nil {
		b["priority"] = *f.Priority
	}
	if f.ListID != nil {
		b["list_id"] = *f.ListID
	}
	if f.MilestoneID != nil {
		b["ms_id"] = *f.MilestoneID
	}
	if f.ParentID != nil {
		b["h_parent_id"] = *f.ParentID
	}
	if f.AssignedTo != nil {
		b["assigned_to_id"] = *f.AssignedTo
	}
	if f.Status != nil {
		b["status"] = statusCodes[*f.Status]
	}
	return b
}

// mismatches compares what was asked with what the task looks like after
// the write. The API answers 200 OK to writes that change nothing, so this
// is the only way to know.
func (f TaskFields) mismatches(t Task) []string {
	var w []string
	add := func(field, want, got string) {
		w = append(w, fmt.Sprintf("%s was sent as %q but the task has %q", field, want, got))
	}
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	if f.Title != nil && *f.Title != t.Title {
		add("title", *f.Title, t.Title)
	}
	if f.Status != nil && statusCodes[*f.Status] != t.Status {
		add("status", *f.Status, t.StatusTitle)
	}
	if f.Priority != nil && *f.Priority != t.Priority {
		add("priority", strconv.Itoa(*f.Priority), strconv.Itoa(t.Priority))
	}
	if f.ListID != nil && *f.ListID != "" && *f.ListID != t.ListID {
		add("list_id", *f.ListID, t.ListID)
	}
	if f.MilestoneID != nil && *f.MilestoneID != deref(t.MilestoneID) && !(*f.MilestoneID == "0" && t.MilestoneID == nil) {
		add("milestone_id", *f.MilestoneID, deref(t.MilestoneID))
	}
	if f.AssignedTo != nil && *f.AssignedTo != deref(t.AssignedToID) && !(*f.AssignedTo == "0" && t.AssignedToID == nil) {
		add("assigned_to", *f.AssignedTo, deref(t.AssignedToID))
	}
	if f.DueDate != nil && *f.DueDate != deref(t.DueDate) {
		add("due_date", *f.DueDate, deref(t.DueDate))
	}
	if f.StartDate != nil && *f.StartDate != deref(t.StartDate) {
		add("start_date", *f.StartDate, deref(t.StartDate))
	}
	if f.ParentID != nil && *f.ParentID != deref(t.ParentID) && !(*f.ParentID == "0" && t.ParentID == nil) {
		add("parent_id", *f.ParentID, deref(t.ParentID))
	}
	return w
}

// unverified is the warning for an item that was created but couldn't be
// read back. check is the tool that shows the item.
func unverified(err error, check string) string {
	return "created but not verified, reading it back failed: " + err.Error() + "; check with " + check + " before retrying"
}

// mayExist adds a hint to a failed create when the request may still have
// gone through. Retrying without checking could make a duplicate.
func mayExist(err error, what, check string) error {
	if !mayHaveWorked(err) {
		return err
	}
	return fmt.Errorf("%w; the %s may have been created anyway, check with %s before retrying", err, what, check)
}

// mayBePosted is mayExist for comments and replies.
func mayBePosted(err error, what, check string) error {
	if !mayHaveWorked(err) {
		return err
	}
	return fmt.Errorf("%w; the %s may have been posted anyway, check with %s before retrying", err, what, check)
}

// mayHaveWorked reports whether a failed write may still have been saved:
// a timeout, a dropped connection, an answer we couldn't read or a server
// error (a gateway can lose the answer to a write that worked). Not when
// the request was never sent, or the API refused it with a 4xx.
func mayHaveWorked(err error) bool {
	if wasNotSent(err) {
		return false
	}
	var e *Error
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return true
	case !errors.As(err, &e):
		return false
	case e.Status == 0:
		return strings.HasPrefix(e.Message, "network error: ")
	case e.Status < 400:
		return true
	}
	switch e.Status {
	case 500, 502, 503, 504, 416:
		return true // the statuses retryable() resends for a GET
	}
	return false
}

// noID is the error for a create that Freedcamp accepted but whose
// response has no id we can read. err is the decoding error, if any.
func noID(what, check string, err error) error {
	msg := "Freedcamp accepted the " + what + " but returned no " + what + " id"
	if err != nil {
		msg += " (" + err.Error() + ")"
	}
	return &Error{Message: msg + "; check with " + check + " before retrying"}
}

// CreateTask creates a task and returns it as the API has it.
//
// If the task was created but reading it back failed, it is still a
// success: the task has the id and a warning. An error there would make a
// caller retry and create the task twice.
func (c *Client) CreateTask(ctx context.Context, projectID string, f TaskFields) (Task, error) {
	id, env, err := c.postTask(ctx, projectID, f)
	if err != nil {
		return Task{}, err
	}
	t, err := c.writtenTask(ctx, env, id, f)
	if err != nil {
		return notVerified(id, projectID, f, err), nil
	}
	return t, nil
}

// postTask sends the create and returns the new task id and the response.
// Bulk create checks the tasks itself, at the end (see checkCreated).
func (c *Client) postTask(ctx context.Context, projectID string, f TaskFields) (string, *envelope, error) {
	if projectID == "" {
		return "", nil, invalid("project_id is required")
	}
	if f.Title == nil || *f.Title == "" {
		return "", nil, invalid("title is required")
	}
	if f.Status != nil {
		return "", nil, invalid("status can't be set when creating a task")
	}
	if err := f.validate(); err != nil {
		return "", nil, err
	}
	body := f.body()
	body["project_id"] = projectID
	env, err := c.post(ctx, "tasks", body)
	if err != nil {
		return "", nil, mayExist(err, "task", "fc_tasks")
	}
	created, err := items[rawTask](env, "tasks")
	if err != nil || len(created) == 0 || created[0].ID == "" {
		return "", nil, noID("task", "fc_tasks", err)
	}
	return string(created[0].ID), env, nil
}

// notVerified is the result for a task that was created but couldn't be
// read back. err says why.
func notVerified(id, projectID string, f TaskFields, err error) Task {
	return Task{ID: id, Title: *f.Title, ProjectID: projectID,
		Warnings: []string{unverified(err, "fc_task_get")}}
}

// UpdateTask edits a task and returns it as the API has it.
func (c *Client) UpdateTask(ctx context.Context, taskID string, f TaskFields) (Task, error) {
	if taskID == "" {
		return Task{}, invalid("task_id is required")
	}
	if f.empty() {
		return Task{}, invalid("nothing to update: pass at least one field")
	}
	if err := f.validate(); err != nil {
		return Task{}, err
	}
	env, err := c.post(ctx, "tasks/"+url.PathEscape(taskID), f.body())
	if err != nil {
		return Task{}, err
	}
	t, err := c.writtenTask(ctx, env, taskID, f)
	if err != nil {
		return Task{}, fmt.Errorf("task %s was updated but not verified, reading it back failed: %w", taskID, err)
	}
	if err := notSaved(t); err != nil {
		return Task{}, err
	}
	return t, nil
}

// notSaved returns an error when a status or assignee change didn't stick.
// Callers act on those ("it's done", "it's yours"), so a warning isn't
// enough. Other fields that didn't stick stay warnings.
func notSaved(t Task) error {
	var fields []string
	for _, w := range t.Warnings {
		for _, f := range []string{"status", "assigned_to"} {
			if strings.HasPrefix(w, f+" was sent as ") { // see mismatches
				fields = append(fields, f)
			}
		}
	}
	if len(fields) == 0 {
		return nil
	}
	return &Error{Message: fmt.Sprintf("task %s: %s not saved, Freedcamp accepted the edit but didn't apply it (%s)",
		t.ID, strings.Join(fields, " and "), strings.Join(t.Warnings, "; "))}
}

// DeleteResult is returned by delete operations. Warnings is set when the
// delete was accepted but its effect couldn't be checked.
type DeleteResult struct {
	ID       string   `json:"id"`
	Deleted  bool     `json:"deleted"`
	Warnings []string `json:"warnings,omitempty"`
}

// DeleteTask deletes a task for good, then checks that it is gone. Only a
// 404 on the read back proves it. Any other read error still reports the
// delete as done, with a warning: the DELETE was accepted, and an error
// would make a caller retry it.
func (c *Client) DeleteTask(ctx context.Context, taskID string) (DeleteResult, error) {
	if taskID == "" {
		return DeleteResult{}, invalid("task_id is required")
	}
	if _, err := c.delete(ctx, "tasks/"+url.PathEscape(taskID)); err != nil {
		return DeleteResult{}, err
	}
	res := DeleteResult{ID: taskID, Deleted: true}
	if _, err := c.Task(ctx, taskID); err == nil {
		return DeleteResult{}, &Error{Message: fmt.Sprintf("Freedcamp accepted the delete but task %s still exists", taskID)}
	} else if !IsNotFound(err) {
		res.Warnings = []string{"delete accepted but not confirmed, reading the task back failed: " + err.Error() +
			"; check with fc_task_get before retrying"}
	}
	return res, nil
}

// AddTaskComment adds a comment to a task and returns the task with all
// its comments. The comment response doesn't hold the task, so the task is
// read back. If that fails the comment is still there, so it's a success
// with a warning: an error would make a caller post the comment twice.
func (c *Client) AddTaskComment(ctx context.Context, taskID, text string) (Task, error) {
	if taskID == "" {
		return Task{}, invalid("task_id is required")
	}
	if err := c.addComment(ctx, AppTasks, taskID, text); err != nil {
		return Task{}, mayBePosted(err, "comment", "fc_task_get")
	}
	t, err := c.Task(ctx, taskID)
	if err != nil {
		return Task{ID: taskID, Warnings: []string{"comment added, but reading the task back failed: " + err.Error()}}, nil
	}
	return t, nil
}

// addComment posts a comment on any item. app is the application id of
// the item: AppTasks, AppDiscussions and so on.
func (c *Client) addComment(ctx context.Context, app int, itemID, text string) error {
	if strings.TrimSpace(text) == "" {
		return invalid("text is required")
	}
	_, err := c.post(ctx, "comments", map[string]any{
		"item_id":     itemID,
		"app_id":      strconv.Itoa(app),
		"description": text,
	})
	return err
}
