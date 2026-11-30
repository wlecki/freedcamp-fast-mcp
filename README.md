# freedcamp-mcp

I needed a fast, lean MCP server for [Freedcamp](https://freedcamp.com). The
official one was too heavy for me, so I prototyped this one with an LLM. I use
it myself and it does the job, so I'm sharing it.

It's a single Go binary (about 10 MB) that talks MCP over stdio. 25 tools,
about 12.1 KB of tool list, starts in a few milliseconds. Not affiliated with
Freedcamp.

## Install

Download a binary for Linux, macOS or Windows (amd64 or arm64) from
[Releases](https://github.com/wlecki/freedcamp-fast-mcp/releases), unpack it
and put `freedcamp-mcp` somewhere on your disk. `freedcamp-mcp -version`
prints the version.

Or build it with Go 1.25 or newer:

```sh
make install                           # to ~/.agents/mcp/freedcamp
make install PREFIX=/usr/local/bin     # or anywhere else
```

That's a static, stripped build (`CGO_ENABLED=0`, `-ldflags "-s -w"`). Run
it again after pulling changes. `make build` puts the binary in the repo.

## Credentials

Use a **secured** API key (key + secret) from
https://freedcamp.com/manage/account, tab Integrations > API. Unsecured keys
expire after 30 days and can't delete, so they're not supported.

The server reads, in this order:

1. `FREEDCAMP_API_KEY` and `FREEDCAMP_API_SECRET`
2. the JSON file in `FREEDCAMP_CREDENTIALS`
3. `freedcamp-mcp/credentials.json` in your config dir: `~/.config` on
   Linux, `~/Library/Application Support` on macOS, `%AppData%` on Windows

```sh
mkdir -p ~/.config/freedcamp-mcp
printf '{"api_key": "...", "api_secret": "..."}\n' > ~/.config/freedcamp-mcp/credentials.json
chmod 600 ~/.config/freedcamp-mcp/credentials.json
```

On Linux and macOS the server refuses a credentials file that other users
can read.

Requests are signed with HMAC-SHA1, so the secret is never sent. Without
credentials the server still starts, and tool calls tell you what to set.

## Client config

```json
{
  "mcpServers": {
    "freedcamp": {
      "command": "/usr/local/bin/freedcamp-mcp",
      "env": {
        "FREEDCAMP_API_KEY": "...",
        "FREEDCAMP_API_SECRET": "..."
      }
    }
  }
}
```

Dates use the account's time zone, read once from the current user. To set
it yourself, add `"FREEDCAMP_TIMEZONE": "Europe/Berlin"` (any IANA name) to
`env`. If the lookup fails, dates use the host's zone until it works.

To skip `project_id` most of the time, add
`"FREEDCAMP_DEFAULT_PROJECT": "123"` to `env`. Tools called without
`project_id` use it, and an explicit `project_id` always wins.
`fc_users` and `fc_project_archive` never use it. The id isn't checked at
startup, so a wrong one fails on the first call.

## Tools

- **Read:** `fc_whoami`, `fc_projects`, `fc_groups`, `fc_lists`, `fc_tasks`,
  `fc_task_get`, `fc_milestones`, `fc_users`
- **Write:** `fc_task_create`, `fc_task_update`, `fc_task_delete`,
  `fc_list_create`, `fc_list_archive`, `fc_milestone_create`,
  `fc_milestone_update`, `fc_comment_add`, `fc_project_create`,
  `fc_project_archive`
- **Bulk:** `fc_tasks_create_bulk`, `fc_tasks_update_bulk` (up to 40 rows)
- **Discussions:** `fc_discussions`, `fc_discussion_get`,
  `fc_discussion_create`, `fc_discussion_update`, `fc_discussion_reply`

Good to know:

- Tasks have a `start_date` next to `due_date` (YYYY-MM-DD, empty clears
  it). On plans without start dates Freedcamp drops it, and you get a
  warning.
- `fc_tasks` returns short rows (50 by default, 200 max). Use `fc_task_get`
  for the full task, and `html: true` if you want to edit the description
  without losing its formatting.
- Every write is read back. If a field didn't save, you get a `warnings`
  list. If the status or assignee didn't save, the call fails.
- If a write may have gone through but couldn't be confirmed, the result says
  so and tells you which tool to check with. Check before retrying, or you
  get duplicates.
- Bulk tools return one result per row, so you know where to resume.
- Discussions and Milestones must be turned on per project in the web UI
  (Project Settings > Apps). The API can't do it.

## Rate limit

Freedcamp doesn't publish its API limit. The server sends at most one
request a second. On a 429 it retries twice (5 s, then 15 s), then fails
fast with "retry in about N s" instead of hanging until the client times out.

## Not verified yet

The code follows the
[public API docs](https://freedcamp.com/help_/tutorials/wiki/wiki_public/view/DFaab).
The read-only live tests pass against a real account (auth, projects,
groups, lists, tasks). The live write suite hasn't been run yet, and the
write test fixtures come from doc examples. Things it should confirm:

- the rate limit numbers above (they're guesses)
- `ms_id` for a task's milestone and `f_archived` for archiving a list (not
  in the docs)
- a deleted task answers 404, and dates are stored as midnight in the
  account's time zone
- `start_date` on tasks saves and clears like `due_date`

## Development

```sh
go test ./...
```

Live tests are behind the `e2e` build tag:

```sh
# GET only, safe on a real account
FC_E2E_READONLY=1 go test -tags e2e -run E2E -v ./internal/freedcamp

# writes: needs a sandbox group and a project with Milestones and Discussions on
FC_TEST_GROUP_ID=123 FC_TEST_PROJECT_ID=456 go test -tags e2e -run E2E -v -timeout 60m ./internal/freedcamp
```

The write suite creates and archives a `ZZ e2e ...` project. The API can't
delete projects, so they pile up in the sandbox group. `FC_E2E_RECORD=<dir>`
saves the responses. They contain real names and emails, so clean them
before you commit anything.

```
cmd/freedcamp-mcp     main: credentials, stdio transport
internal/server       MCP tools
internal/freedcamp    API client
```

## License

MIT, see [LICENSE](LICENSE).
