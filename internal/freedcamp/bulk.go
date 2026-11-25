package freedcamp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// The bulk operations don't stop at the first error: each row gets its own
// result so the caller knows exactly what went through and where to resume.
// The one exception is a 429 that survived the retries. Sending more rows
// would only get more 429s, so the rest are reported as not attempted.

// MaxBulkRows caps the rows of one bulk call. At about one request per
// second a bigger call can outlast the MCP client's timeout, and a rerun
// would create the same tasks again.
const MaxBulkRows = 40

func checkBulkSize(n int, what string) error {
	switch {
	case n == 0:
		return invalid("%s must be a non-empty list", what)
	case n > MaxBulkRows:
		return invalid("too many rows (%d); send at most %d per call and split the rest", n, MaxBulkRows)
	}
	return nil
}

// BulkRow is one line of a bulk report.
type BulkRow struct {
	Index  int    `json:"index"`
	Status string `json:"status"` // created, updated or error
	TaskID string `json:"task_id,omitempty"`
	Title  string `json:"title,omitempty"`
	Task   *Task  `json:"task,omitempty"`
	Error  string `json:"error,omitempty"`
}

// BulkReport is returned by the bulk operations.
type BulkReport struct {
	Requested int       `json:"requested"`
	Created   *int      `json:"created,omitempty"`
	Updated   *int      `json:"updated,omitempty"`
	Failed    int       `json:"failed"`
	Results   []BulkRow `json:"results"`
	Warnings  []string  `json:"warnings,omitempty"`
}

// notAttempted is the row error once a 429 has stopped the run.
func notAttempted(rl *Error) string {
	return "not attempted: " + rl.Message
}

func (r *BulkReport) count(okStatus string) {
	ok := 0
	r.Failed = 0
	for _, row := range r.Results {
		switch row.Status {
		case okStatus:
			ok++
		case "error":
			r.Failed++
		}
	}
	if okStatus == "created" {
		r.Created = &ok
	} else {
		r.Updated = &ok
	}
}

// NewTask is one row of a bulk create.
type NewTask struct {
	Title  string
	Fields TaskFields
}

// CreateTasks creates tasks one by one. The API has no batch create.
func (c *Client) CreateTasks(ctx context.Context, projectID string, tasks []NewTask) (BulkReport, error) {
	if projectID == "" {
		return BulkReport{}, invalid("project_id is required")
	}
	if err := checkBulkSize(len(tasks), "tasks"); err != nil {
		return BulkReport{}, err
	}
	rep := BulkReport{Requested: len(tasks)}
	var rl *Error
	for i, spec := range tasks {
		if ctx.Err() != nil {
			rep.Results = append(rep.Results, BulkRow{Index: i, Status: "error", Title: spec.Title, Error: "not attempted: " + ctx.Err().Error()})
			continue
		}
		if rl != nil {
			rep.Results = append(rep.Results, BulkRow{Index: i, Status: "error", Title: spec.Title, Error: notAttempted(rl)})
			continue
		}
		if spec.Title == "" {
			rep.Results = append(rep.Results, BulkRow{Index: i, Status: "error", Error: "title is required"})
			continue
		}
		f := spec.Fields
		title := spec.Title
		f.Title = &title
		t, readErr, err := c.createTask(ctx, projectID, f)
		if err != nil {
			rl = rateLimited(err)
			rep.Results = append(rep.Results, BulkRow{Index: i, Status: "error", Title: spec.Title, Error: err.Error()})
			continue
		}
		// Created even if the read-back failed (the task has a warning
		// then), but a 429 there still stops the run.
		rl = rateLimited(readErr)
		rep.Results = append(rep.Results, BulkRow{Index: i, Status: "created", TaskID: t.ID, Task: &t})
	}
	rep.count("created")
	return rep, nil
}

// TaskUpdate is one row of a bulk update.
type TaskUpdate struct {
	TaskID string
	Fields TaskFields
}

// batchMax is the documented maximum of batch_ids per /tasks/batch call.
const batchMax = 500

// batchBody builds the /tasks/batch body for a row, or returns false if the
// row needs a single edit instead. The batch docs don't list list_id, and
// they call the status field status_id.
func batchBody(f TaskFields) (map[string]any, bool) {
	if f.ListID != nil {
		return nil, false
	}
	b := f.body()
	if v, ok := b["status"]; ok {
		delete(b, "status")
		b["status_id"] = v
	}
	return b, true
}

// UpdateTasks edits many tasks. Rows that set the same fields to the same
// values share one POST /tasks/batch call (up to 500 ids each). Rows that
// move a task to another list go through a single edit, since the batch
// call can't change the list.
func (c *Client) UpdateTasks(ctx context.Context, updates []TaskUpdate) (BulkReport, error) {
	if err := checkBulkSize(len(updates), "updates"); err != nil {
		return BulkReport{}, err
	}
	// Rows of one task could land in different batch calls in any order,
	// so the final value would be a guess. Reject them up front.
	seen := map[string]bool{}
	for _, u := range updates {
		key := u.TaskID
		if n, err := strconv.ParseInt(key, 10, 64); err == nil {
			key = strconv.FormatInt(n, 10) // "05" and "5" are the same task
		}
		if key == "" {
			continue
		}
		if seen[key] {
			return BulkReport{}, invalid("task_id %s appears more than once; merge the rows", u.TaskID)
		}
		seen[key] = true
	}
	rep := BulkReport{Requested: len(updates), Results: make([]BulkRow, len(updates))}

	type group struct {
		body map[string]any
		rows []int
	}
	groups := map[string]*group{}
	var order []string
	var singles []int

	for i, u := range updates {
		rep.Results[i] = BulkRow{Index: i, TaskID: u.TaskID}
		switch {
		case u.TaskID == "":
			rep.Results[i].Status, rep.Results[i].Error = "error", "task_id is required"
			continue
		case !isNumeric(u.TaskID):
			rep.Results[i].Status, rep.Results[i].Error = "error", fmt.Sprintf("task_id must be a number, got %q", u.TaskID)
			continue
		case u.Fields.empty():
			rep.Results[i].Status, rep.Results[i].Error = "error", "nothing to update: pass at least one field besides task_id"
			continue
		}
		if err := u.Fields.validate(); err != nil {
			rep.Results[i].Status, rep.Results[i].Error = "error", err.Error()
			continue
		}
		body, ok := batchBody(u.Fields)
		if !ok {
			singles = append(singles, i)
			continue
		}
		key, _ := json.Marshal(body) // map keys are sorted, so equal bodies give equal keys
		g := groups[string(key)]
		if g == nil {
			g = &group{body: body}
			groups[string(key)] = g
			order = append(order, string(key))
		}
		g.rows = append(g.rows, i)
	}

	var rl *Error
	skip := func(rows []int) {
		for _, i := range rows {
			rep.Results[i].Status, rep.Results[i].Error = "error", notAttempted(rl)
		}
	}
	for _, key := range order {
		g := groups[key]
		for start := 0; start < len(g.rows); start += batchMax {
			end := min(start+batchMax, len(g.rows))
			if rl != nil {
				skip(g.rows[start:end])
				continue
			}
			var warn string
			rl, warn = c.runBatch(ctx, updates, g.body, g.rows[start:end], rep.Results)
			if warn != "" {
				rep.Warnings = append(rep.Warnings, warn)
			}
		}
	}

	for _, i := range singles {
		if rl != nil {
			skip([]int{i})
			continue
		}
		u := updates[i]
		t, err := c.UpdateTask(ctx, u.TaskID, u.Fields)
		if err != nil {
			rl = rateLimited(err)
			rep.Results[i].Status, rep.Results[i].Error = "error", err.Error()
			continue
		}
		rep.Results[i].Status, rep.Results[i].Task = "updated", &t
	}

	rep.count("updated")
	return rep, nil
}

type batchResponse struct {
	Tasks  []rawTask       `json:"tasks"`
	Errors json.RawMessage `json:"errors"`
}

// runBatch sends one /tasks/batch call and fills in the rows it covers.
// The response holds the updated tasks and an errors map keyed by task id.
// Each returned task is checked against what was asked; a task missing from
// both is read back on its own.
//
// It returns the 429 error if it hit one (the caller stops there), and a
// warning for the report if the response had a general error.
func (c *Client) runBatch(ctx context.Context, updates []TaskUpdate, body map[string]any, rows []int, results []BulkRow) (*Error, string) {
	// The docs example sends batch_ids as numbers. Rows were checked to be
	// numeric before grouping.
	ids := make([]int64, 0, len(rows))
	for _, i := range rows {
		id, _ := strconv.ParseInt(updates[i].TaskID, 10, 64)
		ids = append(ids, id)
	}
	req := map[string]any{"batch_ids": ids}
	for k, v := range body {
		req[k] = v
	}

	env, err := c.post(ctx, "tasks/batch", req)
	if err != nil {
		for _, i := range rows {
			results[i].Status, results[i].Error = "error", "batch edit failed: "+err.Error()
		}
		return rateLimited(err), ""
	}

	var resp batchResponse
	if len(env.Data) > 0 && env.Data[0] == '{' {
		if err := json.Unmarshal(env.Data, &resp); err != nil {
			for _, i := range rows {
				results[i].Status, results[i].Error = "error", "batch edit sent but the response could not be read: "+err.Error()
			}
			return nil, ""
		}
	}
	errs, general := batchErrors(resp.Errors)
	byID := map[string]Task{}
	date := c.dater(ctx)
	for _, r := range resp.Tasks {
		byID[string(r.ID)] = r.task(date)
	}

	var warn string
	if general != "" {
		warn = fmt.Sprintf("batch edit of task_ids %v returned a general error: %s", ids, general)
	}
	var rl *Error
	for _, i := range rows {
		u := updates[i]
		if msg, ok := errs[u.TaskID]; ok {
			results[i].Status, results[i].Error = "error", msg
			continue
		}
		t, ok := byID[u.TaskID]
		switch {
		case ok:
		case general != "":
			// The general error may be about this task, and the read-back
			// can't check every field (description), so don't claim it was
			// updated.
			results[i].Status, results[i].Error = "error", "batch edit returned a general error and this task is not in the updated list: "+general
			continue
		case rl != nil:
			results[i].Status, results[i].Error = "error", "batch edit sent but the task was not read back: "+rl.Message
			continue
		default:
			// Not in the response: read it back to know what happened.
			var err error
			if t, err = c.Task(ctx, u.TaskID); err != nil {
				rl = rateLimited(err)
				results[i].Status, results[i].Error = "error", "batch edit sent but reading the task back failed: "+err.Error()
				continue
			}
		}
		// Same as a single edit: a status or assignee that didn't stick is
		// an error, anything else that didn't stick is a warning.
		t.Comments = nil
		t.Warnings = u.Fields.mismatches(t)
		if err := notSaved(t); err != nil {
			results[i].Status, results[i].Error = "error", err.Error()
			continue
		}
		results[i].Status, results[i].Task = "updated", &t
	}
	return rl, warn
}

func isNumeric(s string) bool {
	_, err := strconv.ParseInt(s, 10, 64)
	return err == nil
}

// batchErrors reads the errors field of a batch response. The docs show an
// object keyed by task id. Other keys (like "general") can't be tied to a
// row, so they are joined into one general message.
func batchErrors(raw json.RawMessage) (byID map[string]string, general string) {
	byID = map[string]string{}
	if len(raw) == 0 || string(raw) == "null" || string(raw) == "[]" || string(raw) == "{}" {
		return byID, ""
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		// Not an object: still don't drop it.
		return byID, truncate(string(raw), 300)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var other []string
	for _, k := range keys {
		var s string
		if json.Unmarshal(m[k], &s) != nil {
			s = string(m[k])
		}
		if _, err := strconv.Atoi(k); err != nil {
			other = append(other, fmt.Sprintf("%s: %s", k, s))
			continue
		}
		byID[k] = s
	}
	return byID, strings.Join(other, "; ")
}
