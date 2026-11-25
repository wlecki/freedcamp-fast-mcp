package freedcamp

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

type rawList struct {
	ID          FlexString `json:"id"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	ProjectID   FlexString `json:"project_id"`
}

// List is a task list, or a discussion topic (topics are lists of the
// Discussions app).
type List struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	ProjectID   string   `json:"project_id"`
	Warnings    []string `json:"warnings,omitempty"`
}

func (r rawList) list() List {
	return List{ID: string(r.ID), Title: r.Title, Description: r.Description, ProjectID: string(r.ProjectID)}
}

// Lists returns the active lists of one app in a project. The app id goes in
// the path: GET /lists/{app_id}?project_id=...
func (c *Client) Lists(ctx context.Context, app int, projectID string) ([]List, error) {
	if projectID == "" {
		return nil, invalid("project_id is required")
	}
	env, err := c.get(ctx, "lists/"+strconv.Itoa(app), url.Values{"project_id": {projectID}})
	if err != nil {
		return nil, err
	}
	raws, err := items[rawList](env, "lists")
	if err != nil {
		return nil, err
	}
	out := make([]List, 0, len(raws))
	for _, r := range raws {
		l := r.list()
		if l.ProjectID == "" {
			l.ProjectID = projectID
		}
		out = append(out, l)
	}
	return out, nil
}

// CreateList creates a task list and returns it as the API has it: from the
// response when that has the list in full (the docs say it answers like a
// GET), else from the project's lists.
func (c *Client) CreateList(ctx context.Context, projectID, title string) (List, error) {
	if projectID == "" {
		return List{}, invalid("project_id is required")
	}
	if title == "" {
		return List{}, invalid("title is required")
	}
	env, err := c.post(ctx, "lists/"+strconv.Itoa(AppTasks), map[string]any{"project_id": projectID, "title": title})
	if err != nil {
		return List{}, err
	}
	created, err := items[rawList](env, "lists")
	if err != nil {
		return List{}, err
	}
	if len(created) == 0 || created[0].ID == "" {
		return List{}, &Error{Message: "Freedcamp accepted the list but returned no list id"}
	}
	if created[0].Title != "" {
		l := created[0].list()
		if l.ProjectID == "" {
			l.ProjectID = projectID
		}
		return l, nil
	}
	// The list exists either way, so a failed read-back is a warning: an
	// error would make a caller create it twice.
	id := string(created[0].ID)
	all, err := c.Lists(ctx, AppTasks, projectID)
	if err != nil {
		return List{ID: id, Title: title, ProjectID: projectID, Warnings: []string{"created, but reading it back failed: " + err.Error()}}, nil
	}
	for _, l := range all {
		if l.ID == id {
			return l, nil
		}
	}
	return List{ID: id, Title: title, ProjectID: projectID, Warnings: []string{"created, but it is not in the project's active lists"}}, nil
}

// ArchiveListResult is returned by ArchiveList.
type ArchiveListResult struct {
	ID       string `json:"id"`
	Archived bool   `json:"archived"`
}

// ArchiveList archives a task list.
//
// The public docs don't describe archiving a list: the edit request only
// lists title and description, and DELETE is not public. f_archived is our
// best guess, not documented. The result is checked by reading back all active
// task lists (GET /lists/2 without a project), so a no-op is reported as an
// error instead of a success.
func (c *Client) ArchiveList(ctx context.Context, listID string) (ArchiveListResult, error) {
	if listID == "" {
		return ArchiveListResult{}, invalid("list_id is required")
	}
	path := "lists/" + strconv.Itoa(AppTasks)
	if _, err := c.post(ctx, path+"/"+url.PathEscape(listID), map[string]any{"f_archived": 1}); err != nil {
		return ArchiveListResult{}, err
	}
	// Always a GET here, never the POST response: f_archived is not
	// documented, so only the real list of active lists shows if it worked.
	env, err := c.get(ctx, path, nil)
	if err != nil {
		return ArchiveListResult{}, fmt.Errorf("archive request sent but reading lists back failed: %w", err)
	}
	active, err := items[rawList](env, "lists")
	if err != nil {
		return ArchiveListResult{}, err
	}
	for _, l := range active {
		if string(l.ID) == listID {
			return ArchiveListResult{}, &Error{Message: fmt.Sprintf("Freedcamp accepted the request but list %s is still active", listID)}
		}
	}
	return ArchiveListResult{ID: listID, Archived: true}, nil
}
