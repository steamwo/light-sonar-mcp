# light-sonar-mcp

A small, read-only MCP server for coding agents that need to inspect and fix SonarQube findings without exposing the full SonarQube administration surface.

The v1 contract targets **SonarQube 10.7+** and intentionally uses only Web API endpoints available in SonarQube 10.7. Security Hotspots remain separate from normal issues internally, then are normalized into one finding model for the agent.

## What it does

`light-sonar-mcp` exposes only three tools:

- `sonar_context` — resolve the current Git repository, SonarQube project, selected branch, and latest analysis time.
- `sonar_findings` — list normalized BUG, VULNERABILITY, and HOTSPOT findings.
- `sonar_finding` — fetch one finding with rule explanation, remediation guidance, locations, and flows.

It does **not** trigger scans, change issue state, mark false positives, assign issues, or edit source code. The coding agent reads and edits the local workspace; you rescan SonarQube yourself.

## Configuration

The MCP can be configured globally and reused by many repositories.

Connection and project settings are resolved in this order (highest priority first):

1. `<git-root>/.light-sonar-mcp.env`
2. `<git-root>/sonar-project.properties`
3. Process environment (global defaults)

This makes the global MCP configuration a default only: any repository can override its SonarQube URL, token, or project key without changing the global MCP definition.

Supported values:

| Purpose | Process / `.light-sonar-mcp.env` | `sonar-project.properties` |
|---|---|---|
| Project key | `SONAR_PROJECT_KEY` | `sonar.projectKey` |
| Sonar URL | `SONAR_HOST_URL` or `SONAR_URL` | `sonar.host.url` |
| Token | `SONAR_TOKEN` | `sonar.token`, then legacy `sonar.login` |

Recommended global defaults:

```bash
export SONAR_HOST_URL=https://sonar.example.com
export SONAR_TOKEN=***
```

Then each repository can keep only its existing scanner project identity:

```properties
sonar.projectKey=my-service
sonar.projectName=my-service
sonar.sources=.
```

`light-sonar-mcp` ignores scanner-only settings such as `sonar.sources`, exclusions, encoding, coverage, and test settings.

> Do not commit Sonar tokens to Git. If a token has been exposed, revoke it and create a new one.

## Branch selection

Every query accepts a scope:

- `auto` (default): use the current Git branch when that branch has a Sonar analysis; otherwise fall back to the project's most recently analyzed branch.
- `current`: require the current Git branch to have a Sonar analysis; never fall back.
- `latest`: use the project's most recently analyzed branch.

For a detached Git HEAD, `auto` uses `latest`; `current` returns an error.

The selected Sonar main branch is queried without an explicit `branch` parameter for better compatibility with Community Edition and main-branch-only installations.

## Risk normalization

For normal SonarQube 10.7 issues, v1 uses the newer impact model already present in 10.7:

- BUG -> `RELIABILITY`
- VULNERABILITY -> `SECURITY`
- `risk=high` -> impact severity `HIGH` or `BLOCKER`

For Security Hotspots, v1 uses `/api/hotspots/*` and treats `risk=high` as `vulnerabilityProbability=HIGH`. Hotspots are not automatically considered vulnerabilities; they still need contextual review.

Only unresolved normal issues are returned. For Hotspots, actionable results are `TO_REVIEW` plus `REVIEWED/ACKNOWLEDGED`; `SAFE` and `FIXED` hotspots are excluded.

## MCP configuration

Build the binary:

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o light-sonar-mcp ./cmd/light-sonar-mcp
```

Then configure it as a global stdio MCP server. Keep Sonar URL/token in the MCP process environment. When the coding client supports passing the repository workspace to tools, it should pass the absolute repository path as `workspace`; otherwise the MCP falls back to its own working directory.

The server has no third-party runtime dependencies. It implements the MCP stdio JSON-RPC transport directly, supporting both the current `server/discover` flow and legacy `initialize` clients.

## Suggested agent workflow

A project-level agent instruction can say:

```text
When fixing Sonar findings:
1. Call sonar_context with the current workspace and scope=auto.
2. Call sonar_findings for BUG, VULNERABILITY, HOTSPOT with risk=high.
3. For each candidate call sonar_finding, then inspect the current local source.
4. Classify it as FIX, LIKELY_FALSE_POSITIVE, SAFE_HOTSPOT, or NEEDS_REVIEW.
5. Present the remediation plan before editing files.
6. Only edit findings classified as FIX.
7. Run relevant local tests.
8. Do not trigger a Sonar scan or change Sonar issue/hotspot state; the user will rescan manually.
```

## SonarQube 10.7 Web API surface

v1 intentionally depends on only these endpoints:

- `GET /api/server/version`
- `GET /api/project_branches/list`
- `GET /api/issues/search`
- `GET /api/rules/show`
- `GET /api/hotspots/search`
- `GET /api/hotspots/show`

No write endpoint is used.

## Development

```bash
go test ./...
go build ./...
```

The codebase is split into small packages for configuration discovery, Git context, SonarQube HTTP access, normalized domain models, service orchestration, and a dependency-free MCP stdio transport.
