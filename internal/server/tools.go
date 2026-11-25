package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	fc "github.com/wlecki/freedcamp-fast-mcp/internal/freedcamp"
)

// Inputs. Optional fields use omitempty so they are optional in the schema.
// Fields of update tools are pointers so that "" and 0 can still be sent
// (an empty due_date clears the date).

type noArgs struct{}

type projectsIn struct {
	IncludeArchived bool `json:"include_archived,omitempty" jsonschema:"include archived projects"`
}

type projectIn struct {
	ProjectID id `json:"project_id,omitempty" jsonschema:"default FREEDCAMP_DEFAULT_PROJECT"`
}

// archiveIn has no default project: archiving must name the project.
type archiveIn struct {
	ProjectID id `json:"project_id"`
}

type listsIn struct {
	ProjectID id     `json:"project_id,omitempty" jsonschema:"default FREEDCAMP_DEFAULT_PROJECT"`
	App       string `json:"app,omitempty" jsonschema:"tasks (default) for task lists, discussions for discussion topics"`
}

type tasksIn struct {
	ProjectID   id     `json:"project_id,omitempty" jsonschema:"default FREEDCAMP_DEFAULT_PROJECT"`
	Status      string `json:"status,omitempty" jsonschema:"todo, in_progress, completed, open (all but completed) or all (default)"`
	AssignedTo  id     `json:"assigned_to,omitempty" jsonschema:"filter by user_id; 0 for unassigned"`
	ListID      id     `json:"list_id,omitempty" jsonschema:"filter by task list"`
	MilestoneID id     `json:"milestone_id,omitempty" jsonschema:"filter by milestone"`
	Query       string `json:"query,omitempty" jsonschema:"text search in title and description"`
	Limit       int    `json:"limit,omitempty" jsonschema:"default 50, max 200 (higher is cut to 200)"`
}

type taskIn struct {
	TaskID id `json:"task_id"`
}

type taskGetIn struct {
	TaskID id   `json:"task_id"`
	HTML   bool `json:"html,omitempty" jsonschema:"also return description_html, the raw HTML for edits"`
}

type usersIn struct {
	ProjectID id `json:"project_id,omitempty" jsonschema:"only members of this project"`
}

type taskCreateIn struct {
	ProjectID   id     `json:"project_id,omitempty" jsonschema:"default FREEDCAMP_DEFAULT_PROJECT"`
	Title       string `json:"title"`
	ListID      id     `json:"list_id,omitempty" jsonschema:"task list; default is the project's first list"`
	Description string `json:"description,omitempty" jsonschema:"HTML allowed"`
	DueDate     string `json:"due_date,omitempty" jsonschema:"YYYY-MM-DD"`
	StartDate   string `json:"start_date,omitempty" jsonschema:"YYYY-MM-DD"`
	Priority    *int   `json:"priority,omitempty" jsonschema:"0 none, 1 low, 2 medium, 3 high"`
	AssignedTo  id     `json:"assigned_to,omitempty" jsonschema:"user_id"`
	ParentID    id     `json:"parent_id,omitempty" jsonschema:"parent task id, to create a subtask"`
	MilestoneID id     `json:"milestone_id,omitempty"`
}

type taskUpdateIn struct {
	TaskID      id      `json:"task_id"`
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty" jsonschema:"HTML, replaces the whole description. To keep formatting, edit description_html from fc_task_get with html=true"`
	DueDate     *string `json:"due_date,omitempty" jsonschema:"YYYY-MM-DD, or empty to clear"`
	StartDate   *string `json:"start_date,omitempty" jsonschema:"YYYY-MM-DD, or empty to clear"`
	Priority    *int    `json:"priority,omitempty" jsonschema:"0 none, 1 low, 2 medium, 3 high"`
	ListID      *id     `json:"list_id,omitempty"`
	MilestoneID *id     `json:"milestone_id,omitempty"`
	Status      *string `json:"status,omitempty"`
	AssignedTo  *id     `json:"assigned_to,omitempty" jsonschema:"user_id, 0 for nobody, -1 for everyone"`
}

// Bulk rows: every field is optional in the schema and checked per row, so
// one bad row is reported in its own result instead of failing the call.
type bulkNewTask struct {
	Title       string `json:"title,omitempty"`
	ListID      id     `json:"list_id,omitempty"`
	Description string `json:"description,omitempty"`
	DueDate     string `json:"due_date,omitempty" jsonschema:"YYYY-MM-DD"`
	StartDate   string `json:"start_date,omitempty" jsonschema:"YYYY-MM-DD"`
	Priority    *int   `json:"priority,omitempty"`
	AssignedTo  id     `json:"assigned_to,omitempty"`
	ParentID    id     `json:"parent_id,omitempty"`
	MilestoneID id     `json:"milestone_id,omitempty"`
}

type bulkCreateIn struct {
	ProjectID id            `json:"project_id,omitempty" jsonschema:"default FREEDCAMP_DEFAULT_PROJECT"`
	Tasks     []bulkNewTask `json:"tasks" jsonschema:"tasks to create; title is required in each"`
}

type bulkUpdate struct {
	TaskID      id      `json:"task_id,omitempty"`
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty"`
	DueDate     *string `json:"due_date,omitempty"`
	StartDate   *string `json:"start_date,omitempty"`
	Priority    *int    `json:"priority,omitempty"`
	ListID      *id     `json:"list_id,omitempty"`
	MilestoneID *id     `json:"milestone_id,omitempty"`
	Status      *string `json:"status,omitempty" jsonschema:"todo, in_progress or completed"`
	AssignedTo  *id     `json:"assigned_to,omitempty"`
}

type bulkUpdateIn struct {
	Updates []bulkUpdate `json:"updates" jsonschema:"one object per task; task_id is required in each"`
}

type listCreateIn struct {
	ProjectID id     `json:"project_id,omitempty" jsonschema:"default FREEDCAMP_DEFAULT_PROJECT"`
	Title     string `json:"title"`
}

type listArchiveIn struct {
	ListID id `json:"list_id"`
}

type milestoneCreateIn struct {
	ProjectID   id     `json:"project_id,omitempty" jsonschema:"default FREEDCAMP_DEFAULT_PROJECT"`
	Title       string `json:"title"`
	DueDate     string `json:"due_date,omitempty" jsonschema:"YYYY-MM-DD"`
	Priority    *int   `json:"priority,omitempty" jsonschema:"default 1"`
	Description string `json:"description,omitempty"`
}

type milestoneUpdateIn struct {
	MilestoneID id      `json:"milestone_id"`
	ProjectID   id      `json:"project_id,omitempty" jsonschema:"default FREEDCAMP_DEFAULT_PROJECT"`
	Title       *string `json:"title,omitempty"`
	DueDate     *string `json:"due_date,omitempty" jsonschema:"YYYY-MM-DD"`
	Priority    *int    `json:"priority,omitempty"`
	Description *string `json:"description,omitempty"`
}

type commentIn struct {
	TaskID id     `json:"task_id"`
	Text   string `json:"text" jsonschema:"HTML allowed"`
}

type projectCreateIn struct {
	Name        string `json:"name"`
	GroupID     id     `json:"group_id" jsonschema:"existing group, see fc_groups"`
	Description string `json:"description,omitempty"`
}

type discussionsIn struct {
	ProjectID id     `json:"project_id,omitempty" jsonschema:"default FREEDCAMP_DEFAULT_PROJECT"`
	Query     string `json:"query,omitempty" jsonschema:"text search in title and body"`
	TopicID   id     `json:"topic_id,omitempty"`
	Limit     int    `json:"limit,omitempty" jsonschema:"maximum number of results"`
}

type discussionIn struct {
	DiscussionID id `json:"discussion_id"`
}

type discussionCreateIn struct {
	ProjectID     id     `json:"project_id,omitempty" jsonschema:"default FREEDCAMP_DEFAULT_PROJECT"`
	Title         string `json:"title"`
	Body          string `json:"body,omitempty" jsonschema:"HTML allowed"`
	TopicID       id     `json:"topic_id,omitempty" jsonschema:"existing topic; see fc_lists with app=discussions"`
	NewTopic      string `json:"new_topic,omitempty" jsonschema:"title of a new topic, instead of topic_id"`
	Pinned        bool   `json:"pinned,omitempty"`
	NotifyUserIDs []id   `json:"notify_user_ids,omitempty" jsonschema:"user ids to notify"`
}

type discussionUpdateIn struct {
	DiscussionID id      `json:"discussion_id"`
	Title        *string `json:"title,omitempty"`
	TopicID      *id     `json:"topic_id,omitempty"`
	Pinned       *bool   `json:"pinned,omitempty"`
}

type replyIn struct {
	DiscussionID id     `json:"discussion_id"`
	Text         string `json:"text" jsonschema:"HTML allowed"`
}

// id is an id argument. Clients send ids as strings or as numbers, so both
// are accepted.
type id string

func (v *id) UnmarshalJSON(b []byte) error {
	var s fc.FlexString
	if err := s.UnmarshalJSON(b); err != nil {
		return err
	}
	*v = id(s)
	return nil
}

func nonEmpty[T ~string](s T) *string {
	if s == "" {
		return nil
	}
	v := string(s)
	return &v
}

// sp converts an optional id to an optional string.
func sp(p *id) *string {
	if p == nil {
		return nil
	}
	v := string(*p)
	return &v
}

func ids(in []id) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		out = append(out, string(v))
	}
	return out
}

// project returns p, or the default project if p is empty.
func (c Config) project(p id) (string, error) {
	switch {
	case p != "":
		return string(p), nil
	case c.DefaultProject != "":
		return c.DefaultProject, nil
	}
	return "", errors.New("project_id is required (or set FREEDCAMP_DEFAULT_PROJECT)")
}

func register(s *mcp.Server, cfg Config, getAPI func() (API, error)) {
	// Read

	add(s, getAPI, "fc_whoami", "Check that the Freedcamp credentials work and show the current user.", readOnly,
		func(ctx context.Context, a API, _ noArgs) (any, error) { return a.WhoAmI(ctx) })

	add(s, getAPI, "fc_projects", "List accessible projects (id, name, group, enabled app ids).", readOnly,
		func(ctx context.Context, a API, in projectsIn) (any, error) {
			return a.Projects(ctx, in.IncludeArchived)
		})

	add(s, getAPI, "fc_groups", "List project groups. Needed to create a project.", readOnly,
		func(ctx context.Context, a API, _ noArgs) (any, error) { return a.Groups(ctx) })

	add(s, getAPI, "fc_lists", "Task lists of a project, or its discussion topics with app=discussions.", readOnly,
		func(ctx context.Context, a API, in listsIn) (any, error) {
			p, err := cfg.project(in.ProjectID)
			if err != nil {
				return nil, err
			}
			app := fc.AppTasks
			switch in.App {
			case "", "tasks":
			case "discussions":
				app = fc.AppDiscussions
			default:
				return nil, fmt.Errorf("app must be tasks or discussions, got %q", in.App)
			}
			return a.Lists(ctx, app, p)
		})

	add(s, getAPI, "fc_tasks", "Tasks of a project, in the order shown in Freedcamp (by list, top of a list first; subtasks follow their parent). Short rows without description; use fc_task_get for the full task.", readOnly,
		func(ctx context.Context, a API, in tasksIn) (any, error) {
			p, err := cfg.project(in.ProjectID)
			if err != nil {
				return nil, err
			}
			return a.FindTasks(ctx, fc.TaskFilter{
				ProjectID: p, Status: in.Status, AssignedTo: string(in.AssignedTo),
				ListID: string(in.ListID), MilestoneID: string(in.MilestoneID), Query: in.Query, Limit: in.Limit,
			})
		})

	add(s, getAPI, "fc_task_get", "One task with its comments.", readOnly,
		func(ctx context.Context, a API, in taskGetIn) (any, error) {
			return a.TaskGet(ctx, string(in.TaskID), in.HTML)
		})

	add(s, getAPI, "fc_milestones", "Milestones of a project. The Milestones app must be enabled on the project in the web UI.", readOnly,
		func(ctx context.Context, a API, in projectIn) (any, error) {
			p, err := cfg.project(in.ProjectID)
			if err != nil {
				return nil, err
			}
			return a.Milestones(ctx, p)
		})

	add(s, getAPI, "fc_users", "Users visible to this account, or the members of one project.", readOnly,
		func(ctx context.Context, a API, in usersIn) (any, error) { return a.Users(ctx, string(in.ProjectID)) })

	// Write. Every write returns the item as saved; "warnings" lists fields
	// Freedcamp accepted but didn't save. A task status or assignee that
	// didn't save is an error instead. Bulk tools stop after a rate limit
	// and return the remaining rows as "not attempted".

	add(s, getAPI, "fc_task_create", "Create a task.", additive,
		func(ctx context.Context, a API, in taskCreateIn) (any, error) {
			p, err := cfg.project(in.ProjectID)
			if err != nil {
				return nil, err
			}
			return a.CreateTask(ctx, p, fc.TaskFields{
				Title: &in.Title, ListID: nonEmpty(in.ListID), Description: nonEmpty(in.Description),
				DueDate: nonEmpty(in.DueDate), StartDate: nonEmpty(in.StartDate), Priority: in.Priority, AssignedTo: nonEmpty(in.AssignedTo),
				ParentID: nonEmpty(in.ParentID), MilestoneID: nonEmpty(in.MilestoneID),
			})
		})

	add(s, getAPI, "fc_task_update", "Edit a task, set its status or assignee, and return it as saved. Fails if status or assigned_to didn't save.", idempotent,
		func(ctx context.Context, a API, in taskUpdateIn) (any, error) {
			return a.UpdateTask(ctx, string(in.TaskID), fc.TaskFields{
				Title: in.Title, Description: in.Description, DueDate: in.DueDate, StartDate: in.StartDate,
				Priority: in.Priority, ListID: sp(in.ListID), MilestoneID: sp(in.MilestoneID),
				Status: in.Status, AssignedTo: sp(in.AssignedTo),
			})
		})

	add(s, getAPI, "fc_task_delete", "Delete a task for good.", overwrite,
		func(ctx context.Context, a API, in taskIn) (any, error) { return a.DeleteTask(ctx, string(in.TaskID)) })

	add(s, getAPI, "fc_tasks_create_bulk", fmt.Sprintf("Create up to %d tasks in one call. Returns one result per row (created or error). Stops after a rate limit; the remaining rows come back \"not attempted\", so you know where to resume.", fc.MaxBulkRows), additive,
		func(ctx context.Context, a API, in bulkCreateIn) (any, error) {
			p, err := cfg.project(in.ProjectID)
			if err != nil {
				return nil, err
			}
			rows := make([]fc.NewTask, 0, len(in.Tasks))
			for _, t := range in.Tasks {
				rows = append(rows, fc.NewTask{Title: t.Title, Fields: fc.TaskFields{
					ListID: nonEmpty(t.ListID), Description: nonEmpty(t.Description), DueDate: nonEmpty(t.DueDate),
					StartDate: nonEmpty(t.StartDate), Priority: t.Priority, AssignedTo: nonEmpty(t.AssignedTo), ParentID: nonEmpty(t.ParentID),
					MilestoneID: nonEmpty(t.MilestoneID),
				}})
			}
			return a.CreateTasks(ctx, p, rows)
		})

	add(s, getAPI, "fc_tasks_update_bulk", fmt.Sprintf("Edit up to %d tasks in one call; each row has its task_id, at most one row per task. Returns one result per row with the task as saved.", fc.MaxBulkRows), overwrite,
		func(ctx context.Context, a API, in bulkUpdateIn) (any, error) {
			rows := make([]fc.TaskUpdate, 0, len(in.Updates))
			for _, u := range in.Updates {
				rows = append(rows, fc.TaskUpdate{TaskID: string(u.TaskID), Fields: fc.TaskFields{
					Title: u.Title, Description: u.Description, DueDate: u.DueDate, StartDate: u.StartDate, Priority: u.Priority,
					ListID: sp(u.ListID), MilestoneID: sp(u.MilestoneID), Status: u.Status, AssignedTo: sp(u.AssignedTo),
				}})
			}
			return a.UpdateTasks(ctx, rows)
		})

	add(s, getAPI, "fc_list_create", "Create a task list in a project.", additive,
		func(ctx context.Context, a API, in listCreateIn) (any, error) {
			p, err := cfg.project(in.ProjectID)
			if err != nil {
				return nil, err
			}
			return a.CreateList(ctx, p, in.Title)
		})

	add(s, getAPI, "fc_list_archive", "Archive a task list.", idempotent,
		func(ctx context.Context, a API, in listArchiveIn) (any, error) {
			return a.ArchiveList(ctx, string(in.ListID))
		})

	add(s, getAPI, "fc_milestone_create", "Create a milestone.", additive,
		func(ctx context.Context, a API, in milestoneCreateIn) (any, error) {
			p, err := cfg.project(in.ProjectID)
			if err != nil {
				return nil, err
			}
			return a.CreateMilestone(ctx, p, fc.MilestoneFields{
				Title: &in.Title, DueDate: nonEmpty(in.DueDate), Priority: in.Priority, Description: nonEmpty(in.Description),
			})
		})

	add(s, getAPI, "fc_milestone_update", "Edit a milestone.", idempotent,
		func(ctx context.Context, a API, in milestoneUpdateIn) (any, error) {
			p, err := cfg.project(in.ProjectID)
			if err != nil {
				return nil, err
			}
			return a.UpdateMilestone(ctx, string(in.MilestoneID), p, fc.MilestoneFields{
				Title: in.Title, DueDate: in.DueDate, Priority: in.Priority, Description: in.Description,
			})
		})

	add(s, getAPI, "fc_comment_add", "Add a comment to a task.", additive,
		func(ctx context.Context, a API, in commentIn) (any, error) {
			return a.AddTaskComment(ctx, string(in.TaskID), in.Text)
		})

	add(s, getAPI, "fc_project_create", "Create a project in an existing group (see fc_groups).", additive,
		func(ctx context.Context, a API, in projectCreateIn) (any, error) {
			return a.CreateProject(ctx, in.Name, string(in.GroupID), in.Description)
		})

	add(s, getAPI, "fc_project_archive", "Archive a project. Projects can't be deleted through the API.", idempotent,
		func(ctx context.Context, a API, in archiveIn) (any, error) {
			return a.ArchiveProject(ctx, string(in.ProjectID))
		})

	// Discussions (app 3). The Discussions app must be enabled on the project.

	add(s, getAPI, "fc_discussions", "Discussions of a project with a short excerpt of each.", readOnly,
		func(ctx context.Context, a API, in discussionsIn) (any, error) {
			p, err := cfg.project(in.ProjectID)
			if err != nil {
				return nil, err
			}
			return a.Discussions(ctx, fc.DiscussionFilter{
				ProjectID: p, TopicID: string(in.TopicID), Query: in.Query, Limit: in.Limit,
			})
		})

	add(s, getAPI, "fc_discussion_get", "One discussion with its body and replies as plain text, oldest first.", readOnly,
		func(ctx context.Context, a API, in discussionIn) (any, error) {
			return a.Discussion(ctx, string(in.DiscussionID))
		})

	add(s, getAPI, "fc_discussion_create", "Start a discussion. Pass topic_id or new_topic.", additive,
		func(ctx context.Context, a API, in discussionCreateIn) (any, error) {
			p, err := cfg.project(in.ProjectID)
			if err != nil {
				return nil, err
			}
			f := fc.DiscussionFields{
				Title: &in.Title, Body: &in.Body, TopicID: nonEmpty(in.TopicID), NewTopic: nonEmpty(in.NewTopic),
				Notify: ids(in.NotifyUserIDs),
			}
			if in.Pinned {
				f.Pinned = &in.Pinned
			}
			return a.CreateDiscussion(ctx, p, f)
		})

	add(s, getAPI, "fc_discussion_update", "Change a discussion's title, topic or pinned state.", idempotent,
		func(ctx context.Context, a API, in discussionUpdateIn) (any, error) {
			return a.UpdateDiscussion(ctx, string(in.DiscussionID), fc.DiscussionFields{
				Title: in.Title, TopicID: sp(in.TopicID), Pinned: in.Pinned,
			})
		})

	add(s, getAPI, "fc_discussion_reply", "Reply to a discussion.", additive,
		func(ctx context.Context, a API, in replyIn) (any, error) {
			return a.ReplyToDiscussion(ctx, string(in.DiscussionID), in.Text)
		})
}
