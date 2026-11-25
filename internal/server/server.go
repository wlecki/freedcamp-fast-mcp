// Package server exposes the Freedcamp operations as MCP tools.
//
// Tool and argument names are the public interface: prompts and client
// configs depend on them, so don't rename them. This package speaks
// MCP only; all HTTP and Freedcamp details are in internal/freedcamp.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	fc "github.com/wlecki/freedcamp-fast-mcp/internal/freedcamp"
)

// API is what the tools need from the Freedcamp client. *freedcamp.Client
// implements it.
type API interface {
	WhoAmI(ctx context.Context) (fc.WhoAmI, error)
	Projects(ctx context.Context, includeArchived bool) ([]fc.Project, error)
	Groups(ctx context.Context) ([]fc.Group, error)
	Lists(ctx context.Context, app int, projectID string) ([]fc.List, error)
	FindTasks(ctx context.Context, f fc.TaskFilter) (fc.TaskResult, error)
	TaskGet(ctx context.Context, taskID string, html bool) (fc.Task, error)
	Milestones(ctx context.Context, projectID string) ([]fc.Milestone, error)
	Users(ctx context.Context, projectID string) ([]fc.User, error)

	CreateTask(ctx context.Context, projectID string, f fc.TaskFields) (fc.Task, error)
	UpdateTask(ctx context.Context, taskID string, f fc.TaskFields) (fc.Task, error)
	DeleteTask(ctx context.Context, taskID string) (fc.DeleteResult, error)
	CreateTasks(ctx context.Context, projectID string, tasks []fc.NewTask) (fc.BulkReport, error)
	UpdateTasks(ctx context.Context, updates []fc.TaskUpdate) (fc.BulkReport, error)
	CreateList(ctx context.Context, projectID, title string) (fc.List, error)
	ArchiveList(ctx context.Context, listID string) (fc.ArchiveListResult, error)
	CreateMilestone(ctx context.Context, projectID string, f fc.MilestoneFields) (fc.Milestone, error)
	UpdateMilestone(ctx context.Context, milestoneID, projectID string, f fc.MilestoneFields) (fc.Milestone, error)
	AddTaskComment(ctx context.Context, taskID, text string) (fc.Task, error)
	CreateProject(ctx context.Context, name, groupID, description string) (fc.Project, error)
	ArchiveProject(ctx context.Context, projectID string) (fc.ArchiveResult, error)

	Discussions(ctx context.Context, f fc.DiscussionFilter) ([]fc.DiscussionSummary, error)
	Discussion(ctx context.Context, id string) (fc.Discussion, error)
	CreateDiscussion(ctx context.Context, projectID string, f fc.DiscussionFields) (fc.Discussion, error)
	UpdateDiscussion(ctx context.Context, id string, f fc.DiscussionFields) (fc.Discussion, error)
	ReplyToDiscussion(ctx context.Context, id, text string) (fc.Discussion, error)
}

// Config holds server settings that don't need the API.
type Config struct {
	// DefaultProject is used by tools called without project_id.
	DefaultProject string
}

// New builds the MCP server. getAPI is called on every tool call, so the
// server can start (and answer tools/list) before credentials are set up;
// a missing key then shows up as a tool error that says what to do.
func New(version string, cfg Config, getAPI func() (API, error)) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "freedcamp", Version: version}, nil)
	register(s, cfg, getAPI)
	return s
}

func ptr[T any](v T) *T { return &v }

var (
	readOnly   = &mcp.ToolAnnotations{ReadOnlyHint: true}
	additive   = &mcp.ToolAnnotations{DestructiveHint: ptr(false)}
	overwrite  = &mcp.ToolAnnotations{DestructiveHint: ptr(true)}
	idempotent = &mcp.ToolAnnotations{DestructiveHint: ptr(true), IdempotentHint: true}
)

// enums adds allowed values to string arguments, by tool and argument name.
var enums = map[string]map[string][]any{
	"fc_tasks":       {"status": {"todo", "in_progress", "completed", "open", "all"}},
	"fc_task_update": {"status": {"todo", "in_progress", "completed"}},
	"fc_lists":       {"app": {"tasks", "discussions"}},
}

// inputSchema infers the schema from the input struct, then trims it. The
// catalogue is sent to the model on every turn, so every byte counts:
//
//   - pointer fields come out as ["null", "string"]; null is never useful
//     here, so it is dropped;
//   - id arguments accept a string or an integer;
//   - additionalProperties: false is dropped. Objects are still closed:
//     checkArgs rejects unknown keys at call time.
func inputSchema[In any](tool string) *jsonschema.Schema {
	s, err := jsonschema.For[In](&jsonschema.ForOptions{TypeSchemas: map[reflect.Type]*jsonschema.Schema{
		reflect.TypeFor[id](): {Types: []string{"string", "integer"}},
	}})
	if err != nil {
		panic(fmt.Sprintf("tool %s: %v", tool, err))
	}
	var trim func(*jsonschema.Schema)
	trim = func(s *jsonschema.Schema) {
		if s == nil {
			return
		}
		if slices.Contains(s.Types, "null") {
			s.Types = slices.DeleteFunc(s.Types, func(t string) bool { return t == "null" })
			if len(s.Types) == 1 {
				s.Type, s.Types = s.Types[0], nil
			}
		}
		// Structs give {"not": {}}; maps keep their value schema.
		if a := s.AdditionalProperties; a != nil && a.Not != nil {
			s.AdditionalProperties = nil
		}
		trim(s.Items)
		for _, p := range s.Properties {
			trim(p)
		}
	}
	trim(s)
	for prop, values := range enums[tool] {
		if p := s.Properties[prop]; p != nil {
			p.Enum = values
		}
	}
	return s
}

// add registers one tool. The result goes back as JSON text. There is no
// outputSchema on purpose, for the same catalogue size reason.
func add[In any](s *mcp.Server, getAPI func() (API, error), name, desc string, ann *mcp.ToolAnnotations, fn func(context.Context, API, In) (any, error)) {
	schema := inputSchema[In](name)
	tool := &mcp.Tool{Name: name, Description: desc, Annotations: ann, InputSchema: schema}
	mcp.AddTool(s, tool,
		func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			if err := checkArgs(schema, req.Params.Arguments); err != nil {
				return nil, nil, err
			}
			api, err := getAPI()
			if err != nil {
				return nil, nil, err
			}
			out, err := fn(ctx, api, in)
			if err != nil {
				return nil, nil, err
			}
			text, err := encode(out)
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
		})
}

// checkArgs rejects argument keys the schema doesn't declare, also inside
// nested objects such as bulk rows. The SDK has already checked the types.
func checkArgs(s *jsonschema.Schema, raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	var errs []string
	var walk func(s *jsonschema.Schema, v any, path string)
	walk = func(s *jsonschema.Schema, v any, path string) {
		if s == nil {
			return
		}
		switch v := v.(type) {
		case map[string]any:
			if s.AdditionalProperties != nil {
				return // a map, any key is fine
			}
			for _, k := range slices.Sorted(maps.Keys(v)) {
				p, ok := s.Properties[k]
				if ok {
					walk(p, v[k], join(path, k))
					continue
				}
				valid := "none"
				if len(s.Properties) > 0 {
					valid = strings.Join(slices.Sorted(maps.Keys(s.Properties)), ", ")
				}
				errs = append(errs, fmt.Sprintf("unknown argument %q (valid: %s)", join(path, k), valid))
			}
		case []any:
			for i, item := range v {
				walk(s.Items, item, fmt.Sprintf("%s[%d]", path, i))
			}
		}
	}
	walk(s, v, "")
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func encode(v any) (string, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return string(bytes.TrimRight(b.Bytes(), "\n")), nil
}
