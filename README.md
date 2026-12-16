# light-sonar-mcp

一个轻量 SonarQube MCP Server，供 Codex / Claude Code / Cursor 等 Coding Agent 查询和处理 Sonar 问题。

最低兼容：**SonarQube 10.7+**

## MCP 配置

Windows：

```json
{
  "sonar-mcp": {
    "command": "E:\\tools\\light-sonar-mcp_windows_amd64.exe"
  }
}
```

默认使用 stdio，不需要额外传 `-transport stdio`。

## Sonar 配置

配置优先级：

```text
.light-sonar-mcp.env
>
sonar-project.properties
>
全局 MCP 环境变量
```

推荐全局配置：

```text
SONAR_HOST_URL=http://sonar.example.com:9000
SONAR_TOKEN=***
```

项目配置：

```properties
sonar.projectKey=epm-web
```

也兼容从 `sonar-project.properties` 读取：

```properties
sonar.host.url=http://sonar.example.com:9000
sonar.token=***
```

> 不建议把 Token 提交到 Git。

## Tools

### sonar_context

识别当前 Git 项目、Sonar projectKey、branch 和最近扫描时间。

### sonar_findings

查询：

- Bug
- Vulnerability
- Security Hotspot

默认规则：

```text
BUG           -> HIGH / BLOCKER
VULNERABILITY -> 全部
HOTSPOT       -> 全部
```

如果对话里有更明确的要求，以用户要求为准，例如“所有 Bug + 高危漏洞”会按类型分别查询。

### sonar_finding

读取单个问题的规则、修复建议、位置和 flow。

### sonar_update_finding_status

更新 Sonar 状态。

普通 Issue：

```text
false_positive
accept
reopen
```

Security Hotspot：

```text
safe
fixed
acknowledged
reopen
```

普通 Issue 不提供 `resolve/fixed`，代码是否修复由重新扫描 Sonar 判断。

## 使用示例

直接告诉 Coding Agent：

> 帮我检查并修复本项目当前分支或最新扫描中的高危 Bug、漏洞和安全热点。先判断哪些需要修复、哪些可能是误报，先给方案，再改代码。我会自己重新扫描 Sonar。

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
