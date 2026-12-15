# light-sonar-mcp

一个面向 Coding Agent 的轻量、只读 SonarQube MCP Server。

目标很明确：只把“当前项目的 Sonar 扫描事实”提供给 Codex、Claude Code、Cursor 等 Coding Agent，由 Agent 结合本地源码判断问题、先给出修复方案，再修改代码。MCP 本身不触发扫描、不修改 Sonar 状态，也不会自动把问题标记为误报。

当前 v1 以 **SonarQube 10.7+** 为最低兼容基线，并且只使用 SonarQube 10.7 已存在的 Web API。

## 适合的使用方式

例如直接对 Coding Agent 说：

> 请帮我修复本项目本分支，或者本项目最新扫描结果中的高危 Bug、漏洞、安全热点。先逐项检查源码和 Sonar 规则，判断哪些需要修复、哪些可能是误报、哪些 Security Hotspot 在当前上下文中是安全的。先给出方案，再修改需要修复的代码。我会自己重新扫描 Sonar。

Agent 可以按下面的流程工作：

```text
sonar_context
    ↓
sonar_findings
    ↓
逐个 sonar_finding
    ↓
读取本地源码
    ↓
判断：
FIX
LIKELY_FALSE_POSITIVE
SAFE_HOTSPOT
NEEDS_REVIEW
    ↓
先给出修复方案
    ↓
只修改需要修复的代码
    ↓
运行本地测试
    ↓
由用户手动重新扫描 Sonar
```

## MCP Tools

v1 只暴露三个只读工具。

### `sonar_context`

解析当前 Git 仓库对应的 SonarQube 项目和扫描分支。

主要返回：

- 当前 Git 仓库根目录
- 当前 Git branch
- SonarQube projectKey
- 最终选中的 Sonar branch
- 最近一次 analysis 时间
- 是否发生了 fallback
- SonarQube Server 版本
- 配置来源

### `sonar_findings`

查询并统一返回：

- `BUG`
- `VULNERABILITY`
- `HOTSPOT`

默认：

- `scope=auto`
- `risk=high`
- `limit=50`

普通 Issue 使用 SonarQube 10.7 已支持的 impact 模型：

```text
BUG           -> RELIABILITY
VULNERABILITY -> SECURITY

risk=high
-> impact severity HIGH / BLOCKER
```

Security Hotspot 在 SonarQube 10.7 中仍然是独立模型，因此内部继续调用 `/api/hotspots/*`：

```text
risk=high
-> vulnerabilityProbability=HIGH
```

Hotspot 只是需要安全 Review 的代码，并不代表一定存在漏洞。

### `sonar_finding`

根据 `sonar_findings` 返回的 key 获取单个问题详情，包括：

- 文件路径
- 行号和 textRange
- Rule
- Root Cause
- How To Fix
- Hotspot 风险说明
- Hotspot 修复建议
- Flow / Secondary Location

Coding Agent 应继续读取**当前本地 workspace 中的源码**来判断和修改，而不是把 SonarQube 当源码服务器。

## 配置

设计目标是：

> 一个全局 MCP 配置服务多个 Git 项目，每个项目可以覆盖自己的 Sonar 配置。

配置优先级为：

```text
<git-root>/.light-sonar-mcp.env
        ↓
<git-root>/sonar-project.properties
        ↓
MCP 进程环境变量（全局默认值）
```

也就是：

> **项目配置 > 全局配置**

### 推荐：全局只配置 Sonar 服务和 Token

例如：

```bash
export SONAR_HOST_URL=https://sonar.example.com
export SONAR_TOKEN=***
```

每个项目继续使用自己已有的 `sonar-project.properties`：

```properties
sonar.projectKey=epm-web
sonar.projectName=epm-web
sonar.sources=.
```

此时 MCP 自动得到：

```text
host       <- 全局 MCP 配置
token      <- 全局 MCP 配置
projectKey <- 当前项目 sonar-project.properties
```

### 项目覆盖全局配置

如果某个项目有自己的 Sonar Server：

```properties
sonar.projectKey=epm-web
sonar.host.url=http://sonar-project.example:9000
sonar.token=project-token
```

则项目配置覆盖全局配置。

支持读取以下字段：

| 用途 | `.light-sonar-mcp.env` / 全局环境变量 | `sonar-project.properties` |
|---|---|---|
| Project Key | `SONAR_PROJECT_KEY` | `sonar.projectKey` |
| Sonar URL | `SONAR_HOST_URL` / `SONAR_URL` | `sonar.host.url` |
| Token | `SONAR_TOKEN` | `sonar.token`，兼容旧 `sonar.login` |

MCP 会忽略 Scanner 专用配置，例如：

- `sonar.sources`
- `sonar.exclusions`
- `sonar.test.exclusions`
- `sonar.sourceEncoding`
- coverage 配置

### `.light-sonar-mcp.env`

可以给某个项目增加 MCP 专用覆盖：

```env
SONAR_PROJECT_KEY=epm-web-dev
SONAR_HOST_URL=http://another-sonar:9000
SONAR_TOKEN=***
```

该文件优先级最高。

建议把它加入 `.gitignore`，尤其不要提交 Token。

> 不建议把 Sonar Token 提交到 Git。如果 Token 已经泄露，请立即在 SonarQube 中撤销并重新生成。

## Branch 选择

三个查询工具使用统一的 scope。

### `auto`

默认值。

```text
当前 Git branch 在 Sonar 中存在且有 analysis
    -> 使用当前 branch

否则
    -> 使用项目最近一次有 analysis 的 branch
```

### `current`

强制使用当前 Git branch。

如果当前 branch 在 Sonar 中没有扫描结果，则返回：

```text
CURRENT_BRANCH_NOT_ANALYZED
```

不会 fallback。

### `latest`

直接选择当前项目最近一次扫描过的 branch。

### Detached HEAD

如果 Git 当前处于 detached HEAD：

- `auto` -> 使用 `latest`
- `latest` -> 正常工作
- `current` -> 返回错误

对于 Sonar 主分支，MCP 不显式传 `branch` 参数，以提高与主分支-only / Community Edition 场景的兼容性。

## Finding 处理原则

MCP 只提供 Sonar 事实，不替 Agent 做最终判断。

推荐 Agent 将每个 Finding 分类为：

| 分类 | 含义 |
|---|---|
| `FIX` | 确认问题存在，需要修改代码 |
| `LIKELY_FALSE_POSITIVE` | 当前源码上下文表明可能属于误报 |
| `SAFE_HOTSPOT` | Security Hotspot 存在，但当前使用上下文安全 |
| `NEEDS_REVIEW` | 仅凭源码无法可靠判断，需要人工/业务信息 |

Security Hotspot 尤其不应该默认自动修改。

## SonarQube 10.7 API

v1 只依赖以下只读接口：

```text
GET /api/server/version
GET /api/project_branches/list
GET /api/issues/search
GET /api/rules/show
GET /api/hotspots/search
GET /api/hotspots/show
```

不会调用任何 Sonar 写接口。

## 构建

仓库 CI 会运行测试，并构建 Linux、macOS、Windows 常用架构的测试二进制。

要求：

- Go 1.23+

本项目没有第三方 Go 运行时依赖。

本地构建：

```bash
CGO_ENABLED=0 go build \
  -trimpath \
  -ldflags="-s -w" \
  -o light-sonar-mcp \
  ./cmd/light-sonar-mcp
```

查看版本：

```bash
./light-sonar-mcp --version
```

## Codex / Coding Agent 配置建议

将 `light-sonar-mcp` 配置成全局 stdio MCP。

全局 MCP 环境变量建议只放：

```text
SONAR_HOST_URL
SONAR_TOKEN
```

projectKey 从当前 Git 仓库自动发现。

三个 tool 都支持可选的：

```json
{
  "workspace": "/absolute/path/to/current/repo"
}
```

如果 Coding Agent 能传当前 workspace，建议传绝对路径。

如果不传，MCP 会从自己的当前工作目录寻找 Git 仓库。

## 推荐 Agent 指令

可以在项目的 `AGENTS.md` 或 Coding Agent 指令中加入：

```text
当处理 Sonar 问题时：

1. 使用当前 workspace 调用 sonar_context，scope=auto。
2. 调用 sonar_findings，查询 BUG、VULNERABILITY、HOTSPOT，risk=high。
3. 对每个候选问题调用 sonar_finding，并读取当前本地源码。
4. 将每个问题分类为：
   FIX
   LIKELY_FALSE_POSITIVE
   SAFE_HOTSPOT
   NEEDS_REVIEW
5. 修改代码之前先输出完整修复方案。
6. 只修改分类为 FIX 的问题。
7. 修改后运行相关本地测试。
8. 不触发 Sonar 扫描，不修改 Sonar Issue / Hotspot 状态。
9. 用户会手动重新扫描 Sonar。
```

## 安全

- MCP 是只读的。
- 不提供 Issue transition。
- 不提供 Hotspot status 修改。
- 不提供 assign/comment。
- 不触发扫描。
- 不返回 Token。
- 日志不记录 Authorization Header。
- `sonar_finding` 会校验 Finding 是否属于当前项目，避免通过已知 key 越过项目作用域。

## 开发

```bash
go test ./...
go vet ./...
go build ./...
```

项目结构：

```text
cmd/light-sonar-mcp
internal/apperr
internal/config
internal/gitctx
internal/mcpserver
internal/model
internal/service
internal/sonar
```

