# solidtime-mcp

MCP server for [solidtime](https://www.solidtime.io/), the open source time
tracker: let Claude or any MCP client read and log time entries, run timers,
and look up projects, clients, tasks, tags and reports, on the hosted service
or on your own instance.

- A single static Go binary (no CGO), for Linux, macOS and Windows.
- stdio transport, plus an authenticated Streamable HTTP transport.
- `--read-only` leaves out every tool that writes: the server cannot change
  anything, whatever the client asks.
- Reads cover **your own** time entries unless you ask for other members:
  for owners and admins, solidtime returns the whole organization's entries
  when no member filter is sent, and this server always sends one.
- Times in your own timezone: tools take `2026-12-14` (a whole day) or
  `2026-12-14T09:30` in the timezone of your solidtime profile, and return UTC
  and local times. IDs come back with their names (project, client, task,
  tags, members).

## Install

Download the archive for your platform from the
[latest release](https://github.com/Noneo-Code/solidtime-mcp/releases/latest),
or build it:

```bash
go install github.com/Noneo-Code/solidtime-mcp/cmd/solidtime-mcp@latest
```

## Configuration

| Variable | Required | Description |
|---|---|---|
| `SOLIDTIME_API_TOKEN` | yes | API token, from solidtime › Profile › API Tokens |
| `SOLIDTIME_API_URL` | no | Instance or API URL, `https://app.solidtime.io/api` by default; `https://time.example.com` works too |
| `SOLIDTIME_ORGANIZATION_ID` | when the account belongs to several organizations | Organization to work in (`whoami` lists them) |
| `SOLIDTIME_MCP_READ_ONLY` | no | `true`: same as `--read-only` |
| `SOLIDTIME_MCP_TOKEN` | for `serve` | Bearer token HTTP clients must send, at least 16 characters |

The server only calls solidtime when a tool runs: a wrong token or URL shows up
as a tool error, not as a server that fails to start.

### Claude Code

```bash
claude mcp add solidtime --env SOLIDTIME_API_TOKEN=... -- solidtime-mcp stdio
```

or in `.mcp.json`:

```json
{
  "mcpServers": {
    "solidtime": {
      "command": "solidtime-mcp",
      "args": ["stdio"],
      "env": { "SOLIDTIME_API_TOKEN": "${SOLIDTIME_API_TOKEN}" }
    }
  }
}
```

Add `"--read-only"` to `args` for an agent that should only read.

### HTTP

```bash
export SOLIDTIME_MCP_TOKEN=$(openssl rand -hex 32)
solidtime-mcp serve --addr 127.0.0.1:8767
```

The MCP endpoint is `http://127.0.0.1:8767/mcp`; every request must carry
`Authorization: Bearer $SOLIDTIME_MCP_TOKEN`. `serve` refuses a non-loopback
address unless `--allow-remote` is given (put it behind TLS). All its clients
act as the solidtime user of `SOLIDTIME_API_TOKEN`: give each person their own
stdio server instead of sharing one.

## Tools

Read (always available):

| Tool | What it does |
|---|---|
| `whoami` | User, timezone, current local time, organization and currency, member ID and role, other organizations |
| `get_active_timer` | The running timer, if any |
| `list_time_entries` | Entries with names resolved; filters: period, projects, clients, tasks, tags, billable, running, members; paginated with the real total |
| `time_report` | Totals and costs, grouped by day, week, month, year, user, project, task, client, billable, description, tag or type, with a sub-group |
| `list_projects` | Projects with client, billable settings, estimate and time spent |
| `list_clients` | Clients |
| `list_tags` | Tags |
| `list_tasks` | Tasks of a project or of all, with estimate and time spent |
| `list_members` | Members with their member ID, role and rate |

Write (left out by `--read-only`):

| Tool | What it does |
|---|---|
| `start_timer` / `stop_timer` | Start a timer (refused while one runs) or stop the running one, now or at a given time |
| `create_time_entry` | Log a finished block of work |
| `update_time_entry` | Change some fields of an entry |
| `delete_time_entry` | Delete an entry |
| `create_project` / `update_project` | Create, change or archive a project |
| `create_client` / `update_client` | Create, rename or archive a client |
| `create_tag` | Create a tag |
| `create_task` / `update_task` | Create a task, rename it, mark it done, change its estimate |

New entries are billable when their project is, like in the web app. Projects,
clients, tags and tasks cannot be deleted here: use the web app.

## Development

```bash
go vet ./...
go test -race ./...
golangci-lint run
go build -trimpath ./cmd/solidtime-mcp
```

`solidtime-api-v1.yaml` is the OpenAPI 3.1 description of the solidtime API
the tools are built from. The tests run the tools against an in-memory fake of
that API.

## License

MIT
