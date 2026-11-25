package freedcamp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
)

type rawProject struct {
	ProjectID          FlexString  `json:"project_id"`
	ProjectName        string      `json:"project_name"`
	ProjectDescription string      `json:"project_description"`
	ProjectColor       string      `json:"project_color"`
	FActive            *FlexBool   `json:"f_active"`
	GroupID            FlexString  `json:"group_id"`
	GroupName          string      `json:"group_name"`
	Users              FlexStrings `json:"users"`
	Applications       appIDs      `json:"applications"`
}

type rawGroup struct {
	GroupID     FlexString  `json:"group_id"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Projects    FlexStrings `json:"projects"`
	FManaged    FlexBool    `json:"f_managed"`
}

// appIDs reads "applications", which the docs show both as a list of ids
// and as a list of {app_id, name} objects.
type appIDs []int

func (a *appIDs) UnmarshalJSON(b []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		// an object keyed by id, or null
		var m map[string]json.RawMessage
		if json.Unmarshal(b, &m) != nil {
			*a = nil
			return nil
		}
		for _, v := range m {
			raw = append(raw, v)
		}
	}
	out := make(appIDs, 0, len(raw))
	for _, r := range raw {
		r = bytes.TrimSpace(r)
		if len(r) > 0 && r[0] == '{' {
			var o struct {
				AppID FlexInt `json:"app_id"`
			}
			if json.Unmarshal(r, &o) == nil && o.AppID > 0 {
				out = append(out, int(o.AppID))
			}
			continue
		}
		var n FlexInt
		if json.Unmarshal(r, &n) == nil && n > 0 {
			out = append(out, int(n))
		}
	}
	*a = out
	return nil
}

// Project is what the tools return for a project.
type Project struct {
	ProjectID   string   `json:"project_id"`
	Name        string   `json:"name"`
	GroupID     string   `json:"group_id,omitempty"`
	GroupName   string   `json:"group_name,omitempty"`
	Active      bool     `json:"active"`
	Description string   `json:"description"`
	Apps        []int    `json:"apps"`
	UserIDs     []string `json:"-"`
	Warnings    []string `json:"warnings,omitempty"`
	color       string
}

// Group is a project group.
type Group struct {
	GroupID string `json:"group_id"`
	Name    string `json:"name"`
	// CanCreateProjects is f_managed: projects can only be created in, or
	// moved into, groups where it is true.
	CanCreateProjects bool `json:"can_create_projects"`
}

// projectsFrom maps the projects of a /projects response, filling in the
// group from data.groups when the project itself doesn't carry it.
func projectsFrom(env *envelope) ([]Project, error) {
	raws, err := items[rawProject](env, "projects")
	if err != nil {
		return nil, err
	}
	groups, err := items[rawGroup](env, "groups")
	if err != nil {
		return nil, err
	}
	groupOf := map[string]rawGroup{}
	for _, g := range groups {
		for _, pid := range g.Projects {
			groupOf[pid] = g
		}
	}
	out := make([]Project, 0, len(raws))
	for _, r := range raws {
		p := Project{
			ProjectID:   string(r.ProjectID),
			Name:        r.ProjectName,
			GroupID:     string(r.GroupID),
			GroupName:   r.GroupName,
			Active:      r.FActive == nil || bool(*r.FActive),
			Description: r.ProjectDescription,
			Apps:        []int(r.Applications),
			UserIDs:     []string(r.Users),
			color:       r.ProjectColor,
		}
		if p.Apps == nil {
			p.Apps = []int{}
		}
		if g, ok := groupOf[p.ProjectID]; ok {
			if p.GroupID == "" {
				p.GroupID = string(g.GroupID)
			}
			if p.GroupName == "" {
				p.GroupName = g.Name
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// Projects lists the projects the account can see. Archived projects are
// left out unless includeArchived is set.
func (c *Client) Projects(ctx context.Context, includeArchived bool) ([]Project, error) {
	env, err := c.get(ctx, "projects", nil)
	if err != nil {
		return nil, err
	}
	all, err := projectsFrom(env)
	if err != nil {
		return nil, err
	}
	if includeArchived {
		return all, nil
	}
	out := all[:0]
	for _, p := range all {
		if p.Active {
			out = append(out, p)
		}
	}
	return out, nil
}

// Project returns one project. It returns a 404 *Error if the project is
// not in the response.
func (c *Client) Project(ctx context.Context, projectID string) (Project, error) {
	env, err := c.get(ctx, "projects/"+url.PathEscape(projectID), nil)
	if err != nil {
		return Project{}, err
	}
	ps, err := projectsFrom(env)
	if err != nil {
		return Project{}, err
	}
	for _, p := range ps {
		if p.ProjectID == projectID {
			return p, nil
		}
	}
	return Project{}, &Error{Status: 404, Message: fmt.Sprintf("project %s not found", projectID)}
}

// Groups lists project groups.
func (c *Client) Groups(ctx context.Context) ([]Group, error) {
	env, err := c.get(ctx, "groups", nil)
	if err != nil {
		return nil, err
	}
	raws, err := items[rawGroup](env, "groups")
	if err != nil {
		return nil, err
	}
	out := make([]Group, 0, len(raws))
	for _, g := range raws {
		out = append(out, Group{GroupID: string(g.GroupID), Name: g.Name, CanCreateProjects: bool(g.FManaged)})
	}
	return out, nil
}

// CreateProject creates a project in an existing group.
//
// Never send group_name here. The docs say a non-empty group_name creates a
// new group with that name and ignores group_id. Groups can't be deleted or
// archived through the API, so a duplicate group made by mistake stays until
// someone removes it by hand in the web UI.
func (c *Client) CreateProject(ctx context.Context, name, groupID, description string) (Project, error) {
	if name == "" {
		return Project{}, invalid("name is required")
	}
	if groupID == "" {
		return Project{}, invalid("group_id is required to create a project (see fc_groups)")
	}
	env, err := c.post(ctx, "projects", map[string]any{
		"project_name":        name,
		"project_description": description,
		"group_id":            groupID,
		"todo_view_type":      "default",
	})
	if err != nil {
		return Project{}, mayExist(err, "project", "fc_projects")
	}
	created, err := projectsFrom(env)
	if err != nil || len(created) == 0 || created[0].ProjectID == "" {
		return Project{}, noID("project", "fc_projects", err)
	}
	// Read it back, or with TrustWriteResponse use the response when it
	// has the project in full (the docs say it answers like a GET). It
	// needs the group for the check below.
	p := created[0]
	if !c.trustWrites || p.Name == "" || p.GroupID == "" {
		id := p.ProjectID
		if p, err = c.Project(ctx, id); err != nil {
			// It exists: an error would make a caller create it twice.
			return Project{ProjectID: id, Name: name, GroupID: groupID, Active: true, Description: description, Apps: []int{},
				Warnings: []string{unverified(err, "fc_projects")}}, nil
		}
	}
	if p.GroupID != "" && p.GroupID != groupID {
		return p, &Error{Message: fmt.Sprintf("project %s was created in group %s instead of %s", p.ProjectID, p.GroupID, groupID)}
	}
	return p, nil
}

// ArchiveResult is returned by ArchiveProject.
type ArchiveResult struct {
	ProjectID string `json:"project_id"`
	Archived  bool   `json:"archived"`
}

// ArchiveProject archives a project by setting f_active to false, then
// checks that it stuck. The docs mark project_name, project_color and group_id
// as mandatory on edit, so they are sent again with their current values.
func (c *Client) ArchiveProject(ctx context.Context, projectID string) (ArchiveResult, error) {
	p, err := c.Project(ctx, projectID)
	if err != nil {
		return ArchiveResult{}, err
	}
	body := map[string]any{
		"project_name":        p.Name,
		"project_description": p.Description,
		"project_color":       p.color,
		"f_active":            false,
	}
	if p.GroupID != "" {
		body["group_id"] = p.GroupID
	}
	env, err := c.post(ctx, "projects/"+url.PathEscape(projectID), body)
	if err != nil {
		return ArchiveResult{}, err
	}
	// With TrustWriteResponse, use the response when it has the project
	// with f_active (the docs say it answers like a GET). Without f_active
	// it can't tell.
	raws, err := items[rawProject](env, "projects")
	if c.trustWrites && err == nil && len(raws) > 0 && string(raws[0].ProjectID) == projectID && raws[0].FActive != nil {
		if *raws[0].FActive {
			return ArchiveResult{}, &Error{Message: fmt.Sprintf("Freedcamp accepted the request but project %s is still active", projectID)}
		}
		return ArchiveResult{ProjectID: projectID, Archived: true}, nil
	}
	after, err := c.Project(ctx, projectID)
	if err != nil && !IsNotFound(err) {
		return ArchiveResult{}, fmt.Errorf("archive request sent but reading the project back failed: %w", err)
	}
	if err == nil && after.Active {
		return ArchiveResult{}, &Error{Message: fmt.Sprintf("Freedcamp accepted the request but project %s is still active", projectID)}
	}
	return ArchiveResult{ProjectID: projectID, Archived: true}, nil
}

// User is a Freedcamp user as the tools return it.
type User struct {
	UserID string `json:"user_id"`
	Name   string `json:"name"`
	Email  string `json:"email,omitempty"`
}

type rawUser struct {
	UserID    FlexString `json:"user_id"`
	ID        FlexString `json:"id"`
	FirstName string     `json:"first_name"`
	LastName  string     `json:"last_name"`
	FullName  string     `json:"full_name"`
	Email     FlexString `json:"email"`
	Timezone  FlexString `json:"timezone"`
}

func (r rawUser) user() User {
	id := r.UserID
	if id == "" {
		id = r.ID
	}
	name := r.FirstName
	if r.LastName != "" {
		if name != "" {
			name += " "
		}
		name += r.LastName
	}
	if name == "" {
		name = r.FullName
	}
	if name == "" {
		name = string(r.Email)
	}
	return User{UserID: string(id), Name: name, Email: string(r.Email)}
}

// Users lists the users the account can see. With a project id, only the
// members of that project are returned (the docs list members as the
// project's "users" field; /users itself has no project filter).
func (c *Client) Users(ctx context.Context, projectID string) ([]User, error) {
	var members map[string]bool
	if projectID != "" {
		p, err := c.Project(ctx, projectID)
		if err != nil {
			return nil, err
		}
		if p.UserIDs == nil {
			return nil, &Error{Message: fmt.Sprintf("Freedcamp returned no member list for project %s", projectID)}
		}
		members = map[string]bool{}
		for _, id := range p.UserIDs {
			members[id] = true
		}
	}
	env, err := c.get(ctx, "users", nil)
	if err != nil {
		return nil, err
	}
	raws, err := items[rawUser](env, "users")
	if err != nil {
		return nil, err
	}
	out := make([]User, 0, len(raws))
	for _, r := range raws {
		u := r.user()
		if members != nil && !members[u.UserID] {
			continue
		}
		out = append(out, u)
	}
	return out, nil
}

// user returns one user by id, or nil if it can't be read.
func (c *Client) user(ctx context.Context, id string) *User {
	if id == "" || id == "0" {
		return nil
	}
	if _, err := strconv.Atoi(id); err != nil {
		return nil
	}
	env, err := c.get(ctx, "users/"+id, nil)
	if err != nil {
		return nil
	}
	raws, err := items[rawUser](env, "users")
	if err != nil || len(raws) == 0 {
		return nil
	}
	u := raws[0].user()
	return &u
}

// WhoAmI is returned by WhoAmI.
type WhoAmI struct {
	Authenticated bool   `json:"authenticated"`
	UserID        string `json:"user_id,omitempty"`
	Name          string `json:"name,omitempty"`
	Email         string `json:"email,omitempty"`
}

// WhoAmI checks the credentials and returns the current user.
func (c *Client) WhoAmI(ctx context.Context) (WhoAmI, error) {
	env, err := c.get(ctx, "users/current", nil)
	if err != nil {
		return WhoAmI{}, err
	}
	raws, err := items[rawUser](env, "users")
	if err != nil {
		return WhoAmI{}, err
	}
	w := WhoAmI{Authenticated: true}
	if len(raws) > 0 {
		u := raws[0].user()
		w.UserID, w.Name, w.Email = u.UserID, u.Name, u.Email
	}
	return w, nil
}
