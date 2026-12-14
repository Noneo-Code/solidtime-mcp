# solidtime-mcp

MCP server for [solidtime](https://www.solidtime.io/), the open source time
tracker: let Claude or any MCP client read and log time entries, and look up
projects, clients, tasks, tags and reports, on the hosted service or on your
own instance.

> **Work in progress.** Only the skeleton is here: the binary answers
> `solidtime-mcp version` and nothing else yet.

## Planned design

- A single static Go binary (no CGO), released for Linux, macOS and Windows.
- stdio transport, and an authenticated HTTP transport for shared deployments,
  like [sirene-mcp](https://github.com/Noneo-Code/sirene-mcp) and
  [wamcp](https://github.com/Noneo-Code/wamcp).
- Configuration through the environment: the instance URL
  (`https://app.solidtime.io/api` by default), an API token, and optionally the
  organization to work in.
- Tools scoped to the caller's own member ID by default: for owners and admins,
  solidtime returns the whole organization's time entries when `member_id` is
  left out.
- All timestamps in UTC (`Y-m-d\TH:i:s\Z`), amounts in cents, as the API
  expects.

`solidtime-api-v1.yaml` is the OpenAPI 3.1 description of the solidtime API
the tools are built from.

## Development

```bash
go vet ./...
go test ./...
go build -trimpath ./cmd/solidtime-mcp
```

## License

MIT
