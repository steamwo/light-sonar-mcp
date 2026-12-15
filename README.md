# light-sonar-mcp

一个给 Codex / Claude Code / Cursor 等 Coding Agent 使用的轻量 SonarQube MCP Server。

当前版本以 **SonarQube 10.7+** 为最低兼容基线。

## 能做什么

只提供 4 个工具：

- `sonar_context`：识别当前 Git 项目、Sonar projectKey、branch、最近扫描时间。
- `sonar_findings`：查询高危 Bug、Vulnerability、Security Hotspot。
- `sonar_finding`：读取单个问题的规则说明、修复建议、位置和 flow。
- `sonar_update_finding_status`：在确认后更新“误报 / 接受 / Hotspot Review 状态”。

MCP 不修改源码，也不触发 Sonar 扫描。Coding Agent 修改本地代码，你自己重新扫描 Sonar。

## MCP 配置

Windows 示例：

```json
{
  "sonar-mcp": {
    "command": "E:\\tools\\light-sonar-mcp_windows_amd64.exe"
  }
}
```

默认就是 stdio，不需要传 `-transport stdio`。

## Sonar 配置

配置优先级：

```text
项目 .light-sonar-mcp.env
    >
项目 sonar-project.properties
    >
全局 MCP 环境变量
```

推荐全局只配置 Sonar 服务和 Token：

```text
SONAR_HOST_URL=http://sonar.example.com:9000
SONAR_TOKEN=***
```

项目继续使用现有的 `sonar-project.properties`：

```properties
sonar.projectKey=epm-web
sonar.projectName=epm-web
sonar.sources=.
```

如果项目里已经有：

```properties
sonar.host.url=http://project-sonar.example.com:9000
sonar.token=***
```

则项目配置会覆盖全局配置。

> 不建议把 Token 提交到 Git。

## 使用

可以直接对 Coding Agent 说：

> 帮我检查本项目当前分支或最新扫描中的高危 Bug、漏洞和安全热点。先结合本地源码判断哪些需要修复、哪些可能是误报、哪些 Hotspot 是安全的，先给出方案，再修改代码。我会自己重新扫描 Sonar。

推荐流程：

```text
sonar_context
    ↓
sonar_findings
    ↓
sonar_finding
    ↓
读取本地源码
    ↓
判断并给方案
    ↓
修改需要修复的代码
    ↓
必要时更新 Sonar 状态
```

## 状态更新

`sonar_update_finding_status` 会直接写 SonarQube。

普通 Issue 支持：

```text
false_positive  -> 误报
accept          -> 接受 / 暂不处理
reopen          -> 重新打开
```

普通 Issue **不提供 resolve/fixed**。代码是否已经修复由你重新扫描 Sonar 后自动判断。

Security Hotspot 支持：

```text
safe            -> REVIEWED + SAFE
fixed           -> REVIEWED + FIXED
acknowledged    -> REVIEWED + ACKNOWLEDGED
reopen          -> TO_REVIEW
```

Hotspot 状态更新可以附带 `comment`。

所有状态操作都会先确认 finding 属于当前项目。

## Branch 选择

`sonar_context` / `sonar_findings` 支持：

- `auto`：默认。优先当前 Git branch，没有扫描结果则使用项目最近扫描 branch。
- `current`：只查当前 Git branch，没有扫描结果就报错。
- `latest`：直接使用项目最近扫描 branch。

## 构建

需要 Go 1.23+：

```bash
go test ./...
go vet ./...

CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" \
  -o light-sonar-mcp ./cmd/light-sonar-mcp
```

查看版本：

```bash
./light-sonar-mcp --version
```

## SonarQube 10.7 API

查询：

```text
GET /api/server/version
GET /api/project_branches/list
GET /api/issues/search
GET /api/rules/show
GET /api/hotspots/search
GET /api/hotspots/show
```

状态更新：

```text
POST /api/issues/do_transition
POST /api/hotspots/change_status
```
