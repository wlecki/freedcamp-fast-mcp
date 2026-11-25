package freedcamp

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

type rawMilestone struct {
	ID                 FlexString `json:"id"`
	ProjectID          FlexString `json:"project_id"`
	Title              string     `json:"title"`
	Description        string     `json:"description"`
	DueTS              FlexInt    `json:"due_ts"`
	StartTS            FlexInt    `json:"start_ts"`
	Status             FlexInt    `json:"status"`
	Priority           FlexInt    `json:"priority"`
	FArchived          FlexBool   `json:"f_archived"`
	AssignedToID       FlexString `json:"assigned_to_id"`
	AssignedToFullname string     `json:"assigned_to_fullname"`
}

// Milestone is a milestone as the tools return it.
type Milestone struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	DueDate     *string  `json:"due_date"`
	StartDate   *string  `json:"start_date,omitempty"`
	Description string   `json:"description"`
	Status      int      `json:"status"`
	StatusTitle string   `json:"status_title"`
	Priority    int      `json:"priority"`
	Archived    bool     `json:"archived,omitempty"`
	ProjectID   string   `json:"project_id"`
	Warnings    []string `json:"warnings,omitempty"`
}

func (r rawMilestone) milestone(date func(FlexInt) *string) Milestone {
	return Milestone{
		ID:          string(r.ID),
		Title:       r.Title,
		DueDate:     date(r.DueTS),
		StartDate:   date(r.StartTS),
		Description: r.Description,
		Status:      int(r.Status),
		StatusTitle: statusLabel(int(r.Status)),
		Priority:    int(r.Priority),
		Archived:    bool(r.FArchived),
		ProjectID:   string(r.ProjectID),
	}
}

// milestoneAppHint turns the "no access" error you get when the Milestones
// app is not enabled on the project into something you can act on.
func milestoneAppHint(err error, projectID string) error {
	var e *Error
	if errors.As(err, &e) && e.Status == 400 && strings.Contains(strings.ToLower(e.Message), "access") {
		return &Error{Status: 400, Message: fmt.Sprintf("the Milestones app is probably not enabled on project %s. Enable it in the Freedcamp web UI (Project Settings > Apps), the API can't do it. Freedcamp said: %s", projectID, e.Message)}
	}
	return err
}

// Milestones lists the milestones of a project.
func (c *Client) Milestones(ctx context.Context, projectID string) ([]Milestone, error) {
	if projectID == "" {
		return nil, invalid("project_id is required")
	}
	raws, err := getAll[rawMilestone](ctx, c, "milestones", url.Values{"project_id": {projectID}}, "milestones", nil)
	if err != nil {
		return nil, milestoneAppHint(err, projectID)
	}
	out := make([]Milestone, 0, len(raws))
	date := c.dater(ctx)
	for _, r := range raws {
		m := r.milestone(date)
		if m.ProjectID == "" {
			m.ProjectID = projectID
		}
		out = append(out, m)
	}
	return out, nil
}

// Milestone returns one milestone.
func (c *Client) Milestone(ctx context.Context, id string) (Milestone, error) {
	env, err := c.get(ctx, "milestones/"+url.PathEscape(id), nil)
	if err != nil {
		return Milestone{}, err
	}
	raws, err := items[rawMilestone](env, "milestones")
	if err != nil {
		return Milestone{}, err
	}
	if len(raws) == 0 {
		return Milestone{}, &Error{Status: 404, Message: fmt.Sprintf("milestone %s not found", id)}
	}
	return raws[0].milestone(c.dater(ctx)), nil
}

// writtenMilestone returns the milestone after a write and lists the
// fields that didn't stick. The milestone is read back with a GET. With
// TrustWriteResponse the write response is used instead when it has the
// milestone in full (the docs say it answers like a GET).
func (c *Client) writtenMilestone(ctx context.Context, env *envelope, id string, f MilestoneFields) (Milestone, error) {
	var m Milestone
	if raws, err := items[rawMilestone](env, "milestones"); c.trustWrites && err == nil && len(raws) > 0 && string(raws[0].ID) == id && raws[0].Title != "" {
		m = raws[0].milestone(c.dater(ctx))
	} else if m, err = c.Milestone(ctx, id); err != nil {
		return Milestone{}, err
	}
	m.Warnings = f.mismatches(m)
	return m, nil
}

// MilestoneFields are the editable fields of a milestone.
type MilestoneFields struct {
	Title       *string
	DueDate     *string
	Priority    *int
	Description *string
}

func (f MilestoneFields) body() (map[string]any, error) {
	b := map[string]any{}
	if f.Title != nil {
		b["title"] = *f.Title
	}
	if f.DueDate != nil {
		if err := checkDate("due_date", *f.DueDate); err != nil {
			return nil, err
		}
		b["due_date"] = *f.DueDate
	}
	if f.Priority != nil {
		if *f.Priority < 0 || *f.Priority > 3 {
			return nil, invalid("priority must be 0 (none) to 3 (high), got %d", *f.Priority)
		}
		b["priority"] = *f.Priority
	}
	if f.Description != nil {
		b["description"] = *f.Description
	}
	return b, nil
}

func (f MilestoneFields) mismatches(m Milestone) []string {
	var w []string
	if f.Title != nil && *f.Title != m.Title {
		w = append(w, fmt.Sprintf("title was sent as %q but the milestone has %q", *f.Title, m.Title))
	}
	if f.Priority != nil && *f.Priority != m.Priority {
		w = append(w, fmt.Sprintf("priority was sent as %d but the milestone has %d", *f.Priority, m.Priority))
	}
	if f.DueDate != nil {
		got := ""
		if m.DueDate != nil {
			got = *m.DueDate
		}
		if got != *f.DueDate {
			w = append(w, fmt.Sprintf("due_date was sent as %q but the milestone has %q", *f.DueDate, got))
		}
	}
	return w
}

// CreateMilestone creates a milestone. priority is required by the API, so
// it defaults to 1 (low).
func (c *Client) CreateMilestone(ctx context.Context, projectID string, f MilestoneFields) (Milestone, error) {
	if projectID == "" {
		return Milestone{}, invalid("project_id is required")
	}
	if f.Title == nil || *f.Title == "" {
		return Milestone{}, invalid("title is required")
	}
	if f.Priority == nil {
		one := 1
		f.Priority = &one
	}
	if f.Description == nil {
		empty := ""
		f.Description = &empty
	}
	body, err := f.body()
	if err != nil {
		return Milestone{}, err
	}
	body["project_id"] = projectID
	env, err := c.post(ctx, "milestones", body)
	if err != nil {
		return Milestone{}, mayExist(milestoneAppHint(err, projectID), "milestone", "fc_milestones")
	}
	created, err := items[rawMilestone](env, "milestones")
	if err != nil || len(created) == 0 || created[0].ID == "" {
		return Milestone{}, noID("milestone", "fc_milestones", err)
	}
	id := string(created[0].ID)
	m, err := c.writtenMilestone(ctx, env, id, f)
	if err != nil {
		// It exists: an error would make a caller create it twice.
		return Milestone{ID: id, Title: *f.Title, ProjectID: projectID,
			Warnings: []string{unverified(err, "fc_milestones")}}, nil
	}
	return m, nil
}

// UpdateMilestone edits a milestone. projectID is only used to check that
// the milestone belongs to the project the caller had in mind.
func (c *Client) UpdateMilestone(ctx context.Context, milestoneID, projectID string, f MilestoneFields) (Milestone, error) {
	if milestoneID == "" {
		return Milestone{}, invalid("milestone_id is required")
	}
	body, err := f.body()
	if err != nil {
		return Milestone{}, err
	}
	if len(body) == 0 {
		return Milestone{}, invalid("nothing to update: pass at least one field")
	}
	if projectID != "" {
		before, err := c.Milestone(ctx, milestoneID)
		if err != nil {
			return Milestone{}, err
		}
		if before.ProjectID != "" && before.ProjectID != projectID {
			return Milestone{}, invalid("milestone %s belongs to project %s, not %s", milestoneID, before.ProjectID, projectID)
		}
	}
	env, err := c.post(ctx, "milestones/"+url.PathEscape(milestoneID), body)
	if err != nil {
		return Milestone{}, err
	}
	m, err := c.writtenMilestone(ctx, env, milestoneID, f)
	if err != nil {
		return Milestone{}, fmt.Errorf("milestone %s was updated but not verified, reading it back failed: %w", milestoneID, err)
	}
	return m, nil
}
