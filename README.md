# freedcamp-mcp

A local MCP server for [Freedcamp](https://freedcamp.com): projects, task lists,
tasks, milestones, comments, discussions and bulk task edits. It talks MCP over
stdio.

## Why Go

It's one static binary (about 10 MB built with `-ldflags "-s -w"`) on the
official [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk). Nothing
else to install, it starts in a few milliseconds and uses little memory. MCP clients
start the server often, so this matters more than it looks.

## Source of truth

The [public Freedcamp API docs](https://freedcamp.com/help_/tutorials/wiki/wiki_public/view/DFaab)
are the reference. Request bodies are raw JSON, tasks use `list_id`, task
filters (`status[]`, `assigned_to_id[]`) go to the server, paging stops on
`meta.has_more`, and bulk edits use `POST /tasks/batch`. When the docs and some
other source disagree, we follow the docs.

## Install

No releases yet. Build with Go 1.25 or newer:

```sh
go build -o freedcamp-mcp ./cmd/freedcamp-mcp
```

## Credentials

Use a **secured** API key (key + secret) from
https://freedcamp.com/manage/account, tab Integrations > API. Unsecured keys
expire after 30 days and can't delete, so they're not supported.

The server reads, in this order:

1. `FREEDCAMP_API_KEY` and `FREEDCAMP_API_SECRET`
2. the JSON file in `FREEDCAMP_CREDENTIALS`
3. `~/.freedcamp-mcp.json`

```json
{"api_key": "...", "api_secret": "..."}
```

Requests are signed with HMAC-SHA1, so the secret is never sent. Without
credentials the server still starts and lists its tools, and tool calls say
what to set.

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

### Time zone for dates

Freedcamp stores due and start dates as midnight in the account's time zone.
The server reads that zone once from the current user (`/users/current`) and
keeps it. To set it yourself, add `FREEDCAMP_TIMEZONE` with an IANA name, for
example `"FREEDCAMP_TIMEZONE": "Europe/Berlin"`. An invalid name makes every
tool call fail with an error that says so. If the account has no usable zone,
or the lookup fails, dates use the host's zone and the server logs it to
stderr (a failed lookup is retried on the next call). Zone data is built into
the binary.

## Tools

**Read:** `fc_whoami`, `fc_projects`, `fc_groups`, `fc_lists`, `fc_tasks`,
`fc_task_get`, `fc_milestones`, `fc_users`

**Write:** `fc_task_create`, `fc_task_update`, `fc_task_delete`,
`fc_list_create`, `fc_list_archive`, `fc_milestone_create`,
`fc_milestone_update`, `fc_comment_add`, `fc_project_create`,
`fc_project_archive`

**Bulk:** `fc_tasks_create_bulk`, `fc_tasks_update_bulk`

**Discussions:** `fc_discussions`, `fc_discussion_get`, `fc_discussion_create`,
`fc_discussion_update`, `fc_discussion_reply`

- `fc_tasks` returns short rows without the description (use `fc_task_get`
  for the full task). The default limit is 50 and the max is 200. When more
  tasks match, the result has `truncated: true` and a hint.
  `assigned_to: 0` lists unassigned tasks.
- `fc_task_update` also sets the status and the assignee (`0` for nobody).
  If the status or the assignee doesn't save, the call fails (in bulk, that
  row fails). Other fields that don't save only get a warning.
- Descriptions, comments and discussions come back as plain text converted
  from HTML. Writes take HTML, so to edit a task description without losing
  links, tables or images, call `fc_task_get` with `html: true`, edit the
  `description_html` it returns, and send that to `fc_task_update`. Comments
  and discussions have no HTML option. A `<` that isn't part of a known HTML
  tag is kept as text.
- Every write checks the result. The API returns `200 OK` for some writes
  that change nothing, so after each write the item is read back with a GET,
  and the result gets a `warnings` list when a field didn't stick. The docs
  say a write answers with the item like a GET does, but that hasn't been
  checked on the live API. The client option `TrustWriteResponse` (off by
  default) uses the write response instead when it has the item. Task writes
  that set a milestone and `fc_list_archive` always read back.
- If a create went through but reading it back failed, the tool still
  returns the new id, with a warning that it's not verified. Check with the
  get or list tool instead of retrying, or you get a duplicate. Same for
  comments and discussion replies. If a create fails with a timeout or a
  network error, the error says the item may exist anyway and which tool to
  check.
- `fc_task_delete` checks that the task is gone. Only a 404 counts as proof.
  If the check fails for another reason, the result says `deleted: true`
  with a warning to check with `fc_task_get` before retrying.
- Bulk tools take at most 40 rows per call, and `fc_tasks_update_bulk` takes
  one row per task. Bulk create costs two requests per row (the POST and the
  GET), and at one request a second a bigger call can outlast the client's
  timeout. Rerunning it would duplicate the rows that already went through.
- Bulk tools don't stop at the first error. You get one result per row, so
  you know where to resume. After a 429 that survives the retries, the
  remaining rows aren't sent and come back as `not attempted`. A general
  error from `/tasks/batch` is listed in the report's `warnings`.
- Unknown arguments are rejected with the list of valid ones, also inside
  bulk rows. A typo in one bulk row fails the whole call.
- Tools have MCP annotations (`readOnlyHint`, `destructiveHint`), so clients
  can auto-approve reads. No `outputSchema` and no `additionalProperties`,
  to keep the tool list small (25 tools, about 11.7 KB).

### Discussions

Discussions use app id `3`, as in the docs. Replies go through
`POST /comments` with `app_id=3`. `fc_lists` with `app: discussions` returns
the topics that `fc_discussion_create` needs as `topic_id`. Discussions and
Milestones must be enabled per project in the web UI (Project Settings >
Apps), the API can't do it.

## Rate limit

Freedcamp doesn't publish an API limit. Its official MCP server documents 60
requests a minute per key, so all requests share one limiter: at most one
request a second. A 429 pauses everything and is retried after 5 and 15
seconds (or after `Retry-After`). The 429 count is shared, so parallel calls
give up together after 3 429s in a row instead of each retrying on its own. If it still fails, the server remembers how
long to wait (`Retry-After`, or 60 seconds) and fails every call right away
with "rate limited by Freedcamp, retry in about N s", without sending
anything. That keeps tool calls under the client's timeout.

Only `GET` is retried on `5xx`, `416` (the docs call it "Server error
occurred, please try one more time") and network errors. A create that timed out may
have gone through, and a retry would duplicate it. A `410` (maintenance) fails
right away.

## Not verified yet

Everything below follows the docs, but hasn't been checked against the live
API:

- The unit test fixtures come from the doc examples, not real responses.
- The live `e2e` suite hasn't been run.
- The 1 s limiter interval and the 429 backoff are guesses. The 60 per
  minute figure is the official MCP server's limit, not a documented API
  limit.
- Writes are read back with a GET by default. The e2e write suite logs how
  each POST response differs from that GET ("write response check" in `-v`
  output), so a live run shows if `TrustWriteResponse` is safe to turn on.
  `fc_tasks_update_bulk` still uses the `/tasks/batch` response.
- Task milestone is sent as `ms_id`. Only the batch edit docs list it.
- `fc_list_archive` sends `f_archived: 1`, which isn't documented. The tool
  reads the lists back and fails if the list is still active.
- A deleted task is expected to answer 404, and a new subtask read
  back with a GET is expected to carry its parent. If not, deletes and subtask
  creates get false warnings.
- Due and start dates being stored as midnight in the account's time zone
  comes from the doc examples. The e2e write suite checks it.
- The user `timezone` field is assumed to be an IANA name, as in the docs.
  It's not known if a date set by a teammate in another zone is stored at
  their midnight or the account owner's.
- `assigned_to: 0` is filtered locally, since the docs don't say the server
  filter accepts `0`.
- The GoReleaser config hasn't been run.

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

The write suite creates and archives a `ZZ e2e ...` project. Projects can't be
deleted through the API, so those pile up in the sandbox group. Set
`FC_E2E_RECORD=<dir>` to save the responses. They contain real names and
emails, so clean them before committing.

## Layout

```
cmd/freedcamp-mcp     main: credentials, stdio transport
internal/server       MCP tools, no HTTP
internal/freedcamp    API client and operations, no MCP
```
