package freedcamp

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

type rawDiscussion struct {
	ID            FlexString   `json:"id"`
	ProjectID     FlexString   `json:"project_id"`
	ListID        FlexString   `json:"list_id"`
	Title         string       `json:"title"`
	Description   string       `json:"description"`
	CreatedByID   FlexString   `json:"created_by_id"`
	CreatedTS     FlexInt      `json:"created_ts"`
	UpdatedTS     FlexInt      `json:"updated_ts"`
	CommentsCount FlexInt      `json:"comments_count"`
	FSticky       FlexBool     `json:"f_sticky"`
	FPrivate      FlexBool     `json:"f_private"`
	URL           string       `json:"url"`
	Comments      []rawComment `json:"comments"`
}

// DiscussionSummary is one row of fc_discussions.
type DiscussionSummary struct {
	ID            string  `json:"id"`
	Title         string  `json:"title"`
	TopicID       string  `json:"topic_id"`
	Topic         string  `json:"topic,omitempty"`
	Excerpt       string  `json:"excerpt"`
	AuthorID      string  `json:"author_id"`
	Created       *string `json:"created"`
	Updated       *string `json:"updated"`
	CommentsCount int     `json:"comments_count"`
	Pinned        bool    `json:"pinned"`
	Private       bool    `json:"private"`
	URL           string  `json:"url,omitempty"`
}

// Discussion is one discussion with its replies, as plain text.
type Discussion struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	ProjectID string    `json:"project_id"`
	TopicID   string    `json:"topic_id"`
	Topic     string    `json:"topic,omitempty"`
	Body      string    `json:"body"`
	AuthorID  string    `json:"author_id"`
	Author    string    `json:"author,omitempty"`
	Created   *string   `json:"created"`
	Updated   *string   `json:"updated"`
	Pinned    bool      `json:"pinned"`
	Private   bool      `json:"private"`
	URL       string    `json:"url,omitempty"`
	Comments  []Comment `json:"comments"`
	Warnings  []string  `json:"warnings,omitempty"`
}

// topicNames maps topic id to title. Errors are ignored: the names are a
// nice-to-have and the Discussions app may be missing from the project.
func (c *Client) topicNames(ctx context.Context, projectID string) map[string]string {
	names := map[string]string{}
	if projectID == "" {
		return names
	}
	lists, err := c.Lists(ctx, AppDiscussions, projectID)
	if err != nil {
		return names
	}
	for _, l := range lists {
		names[l.ID] = l.Title
	}
	return names
}

// DiscussionFilter selects discussions in one project.
type DiscussionFilter struct {
	ProjectID string
	TopicID   string
	Query     string
	Limit     int
}

// Discussions lists the discussions of a project. Topic and text filters
// are applied locally: the docs only list limit and offset for this call.
func (c *Client) Discussions(ctx context.Context, f DiscussionFilter) ([]DiscussionSummary, error) {
	if f.ProjectID == "" {
		return nil, invalid("project_id is required")
	}
	if f.Limit < 0 {
		return nil, invalid("limit must be positive")
	}
	needle := strings.ToLower(f.Query)
	var out []DiscussionSummary
	seen := 0
	enough := func(raws []rawDiscussion) bool {
		for _, r := range raws[seen:] {
			if f.TopicID != "" && string(r.ListID) != f.TopicID {
				continue
			}
			text := htmlToText(r.Description)
			if needle != "" && !strings.Contains(strings.ToLower(r.Title), needle) && !strings.Contains(strings.ToLower(text), needle) {
				continue
			}
			out = append(out, DiscussionSummary{
				ID:            string(r.ID),
				Title:         r.Title,
				TopicID:       string(r.ListID),
				Excerpt:       excerpt(text, 200),
				AuthorID:      string(r.CreatedByID),
				Created:       tsToTime(r.CreatedTS),
				Updated:       tsToTime(r.UpdatedTS),
				CommentsCount: int(r.CommentsCount),
				Pinned:        bool(r.FSticky),
				Private:       bool(r.FPrivate),
				URL:           r.URL,
			})
		}
		seen = len(raws)
		return f.Limit > 0 && len(out) >= f.Limit
	}
	if _, err := getAll(ctx, c, "discussions", url.Values{"project_id": {f.ProjectID}}, "discussions", enough); err != nil {
		return nil, discussionAppHint(err, f.ProjectID)
	}
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	if len(out) > 0 {
		names := c.topicNames(ctx, f.ProjectID)
		for i := range out {
			out[i].Topic = names[out[i].TopicID]
		}
	}
	if out == nil {
		out = []DiscussionSummary{}
	}
	return out, nil
}

func discussionAppHint(err error, projectID string) error {
	var e *Error
	if errors.As(err, &e) && e.Status == 400 && strings.Contains(strings.ToLower(e.Message), "access") {
		return &Error{Status: 400, Message: fmt.Sprintf("the Discussions app is probably not enabled on project %s. Enable it in the Freedcamp web UI (Project Settings > Apps), the API can't do it. Freedcamp said: %s", projectID, e.Message)}
	}
	return err
}

// Discussion returns one discussion with its replies, oldest first.
func (c *Client) Discussion(ctx context.Context, id string) (Discussion, error) {
	if id == "" {
		return Discussion{}, invalid("discussion_id is required")
	}
	env, err := c.get(ctx, "discussions/"+url.PathEscape(id), nil)
	if err != nil {
		return Discussion{}, err
	}
	raws, err := items[rawDiscussion](env, "discussions")
	if err != nil {
		return Discussion{}, err
	}
	if len(raws) == 0 {
		return Discussion{}, &Error{Status: 404, Message: fmt.Sprintf("discussion %s not found", id)}
	}
	return c.discussion(ctx, raws[0]), nil
}

// discussion maps a raw discussion and looks up the author and topic
// names, which the discussion itself doesn't carry.
func (c *Client) discussion(ctx context.Context, r rawDiscussion) Discussion {
	// Oldest first, whatever order the API used.
	sort.SliceStable(r.Comments, func(i, j int) bool { return r.Comments[i].CreatedTS < r.Comments[j].CreatedTS })
	d := Discussion{
		ID:        string(r.ID),
		Title:     r.Title,
		ProjectID: string(r.ProjectID),
		TopicID:   string(r.ListID),
		Body:      htmlToText(r.Description),
		AuthorID:  string(r.CreatedByID),
		Created:   tsToTime(r.CreatedTS),
		Updated:   tsToTime(r.UpdatedTS),
		Pinned:    bool(r.FSticky),
		Private:   bool(r.FPrivate),
		URL:       r.URL,
		Comments:  comments(r.Comments),
	}
	// Comments carry the author's name, the discussion itself doesn't.
	for _, cm := range d.Comments {
		if cm.AuthorID == d.AuthorID && cm.Author != "" {
			d.Author = cm.Author
			break
		}
	}
	if d.Author == "" {
		if u := c.user(ctx, d.AuthorID); u != nil {
			d.Author = u.Name
		}
	}
	d.Topic = c.topicNames(ctx, d.ProjectID)[d.TopicID]
	return d
}

// writtenDiscussion returns the discussion after a write and lists the
// fields that didn't stick. The discussion is read back with a GET. With
// TrustWriteResponse the write response is used instead when it has the
// discussion in full (the docs say it answers like a GET).
func (c *Client) writtenDiscussion(ctx context.Context, env *envelope, id string, f DiscussionFields) (Discussion, error) {
	raws, err := items[rawDiscussion](env, "discussions")
	var d Discussion
	// The project id is needed to look up the topic name.
	if c.trustWrites && err == nil && len(raws) > 0 && string(raws[0].ID) == id && raws[0].Title != "" && raws[0].ProjectID != "" {
		d = c.discussion(ctx, raws[0])
	} else if d, err = c.Discussion(ctx, id); err != nil {
		return Discussion{}, err
	}
	d.Warnings = f.mismatches(d)
	return d, nil
}

// DiscussionFields are the fields of a discussion that can be set.
type DiscussionFields struct {
	Title    *string
	Body     *string // create only: the docs don't list description on edit
	TopicID  *string
	NewTopic *string
	Pinned   *bool
	Notify   []string // create only
}

func (f DiscussionFields) body() map[string]any {
	b := map[string]any{}
	if f.Title != nil {
		b["title"] = *f.Title
	}
	if f.Body != nil {
		b["description"] = *f.Body
	}
	if f.NewTopic != nil && *f.NewTopic != "" {
		b["list_title"] = *f.NewTopic
	} else if f.TopicID != nil {
		b["list_id"] = *f.TopicID
	}
	if f.Pinned != nil {
		if *f.Pinned {
			b["f_sticky"] = 1
		} else {
			b["f_sticky"] = 0
		}
	}
	if len(f.Notify) > 0 {
		b["notifications"] = f.Notify
	}
	return b
}

func (f DiscussionFields) mismatches(d Discussion) []string {
	var w []string
	if f.Title != nil && *f.Title != d.Title {
		w = append(w, fmt.Sprintf("title was sent as %q but the discussion has %q", *f.Title, d.Title))
	}
	if f.TopicID != nil && (f.NewTopic == nil || *f.NewTopic == "") && *f.TopicID != d.TopicID {
		w = append(w, fmt.Sprintf("topic_id was sent as %q but the discussion has %q", *f.TopicID, d.TopicID))
	}
	if f.NewTopic != nil && *f.NewTopic != "" && d.Topic != "" && d.Topic != *f.NewTopic {
		w = append(w, fmt.Sprintf("new_topic was sent as %q but the discussion is in topic %q", *f.NewTopic, d.Topic))
	}
	if f.Pinned != nil && *f.Pinned != d.Pinned {
		w = append(w, fmt.Sprintf("pinned was sent as %t but the discussion has %t", *f.Pinned, d.Pinned))
	}
	return w
}

// CreateDiscussion starts a discussion in an existing topic (TopicID) or a
// new one (NewTopic). Exactly one of the two must be set.
func (c *Client) CreateDiscussion(ctx context.Context, projectID string, f DiscussionFields) (Discussion, error) {
	if projectID == "" {
		return Discussion{}, invalid("project_id is required")
	}
	if f.Title == nil || *f.Title == "" {
		return Discussion{}, invalid("title is required")
	}
	hasTopic := f.TopicID != nil && *f.TopicID != ""
	hasNew := f.NewTopic != nil && *f.NewTopic != ""
	if hasTopic == hasNew {
		return Discussion{}, invalid("pass exactly one of topic_id (an existing topic, see fc_lists with app=discussions) or new_topic (a title for a new topic)")
	}
	body := f.body()
	body["project_id"] = projectID
	if _, ok := body["description"]; !ok {
		body["description"] = ""
	}
	env, err := c.post(ctx, "discussions", body)
	if err != nil {
		return Discussion{}, mayExist(discussionAppHint(err, projectID), "discussion", "fc_discussions")
	}
	created, err := items[rawDiscussion](env, "discussions")
	if err != nil || len(created) == 0 || created[0].ID == "" {
		return Discussion{}, noID("discussion", "fc_discussions", err)
	}
	id := string(created[0].ID)
	d, err := c.writtenDiscussion(ctx, env, id, f)
	if err != nil {
		// It exists: an error would make a caller create it twice.
		return Discussion{ID: id, Title: *f.Title, ProjectID: projectID, Comments: []Comment{},
			Warnings: []string{unverified(err, "fc_discussion_get")}}, nil
	}
	return d, nil
}

// UpdateDiscussion changes the title, topic or pinned state. The docs
// don't allow editing the body or the private flag.
func (c *Client) UpdateDiscussion(ctx context.Context, id string, f DiscussionFields) (Discussion, error) {
	if id == "" {
		return Discussion{}, invalid("discussion_id is required")
	}
	f.Body, f.Notify = nil, nil
	body := f.body()
	if len(body) == 0 {
		return Discussion{}, invalid("nothing to update: pass title, topic_id or pinned")
	}
	env, err := c.post(ctx, "discussions/"+url.PathEscape(id), body)
	if err != nil {
		return Discussion{}, err
	}
	d, err := c.writtenDiscussion(ctx, env, id, f)
	if err != nil {
		return Discussion{}, fmt.Errorf("discussion %s was updated but not verified, reading it back failed: %w", id, err)
	}
	return d, nil
}

// ReplyToDiscussion posts a reply (a comment with app_id 3) and returns the
// discussion with all its replies. The comment response doesn't hold the
// discussion, so it is read back. If that fails the reply is still there,
// so it's a success with a warning: an error would make a caller post it
// twice.
func (c *Client) ReplyToDiscussion(ctx context.Context, id, text string) (Discussion, error) {
	if id == "" {
		return Discussion{}, invalid("discussion_id is required")
	}
	if err := c.addComment(ctx, AppDiscussions, id, text); err != nil {
		return Discussion{}, mayBePosted(err, "reply", "fc_discussion_get")
	}
	d, err := c.Discussion(ctx, id)
	if err != nil {
		return Discussion{ID: id, Comments: []Comment{}, Warnings: []string{"reply added, but reading the discussion back failed: " + err.Error()}}, nil
	}
	return d, nil
}
