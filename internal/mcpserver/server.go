package mcpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/steamwo/light-sonar-mcp/internal/apperr"
	"github.com/steamwo/light-sonar-mcp/internal/model"
	"github.com/steamwo/light-sonar-mcp/internal/service"
)

const Version = "0.0.2"

var supportedProtocolVersions = []string{
	"2026-07-28",
	"2025-11-25",
	"2025-06-18",
	"2025-03-26",
	"2024-11-05",
}

type Server struct {
	svc    *service.Service
	modern bool
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type ContextInput struct {
	Workspace string `json:"workspace"`
	Scope     string `json:"scope"`
}

type FindingsInput struct {
	Workspace  string                             `json:"workspace"`
	Scope      string                             `json:"scope"`
	Kinds      []model.FindingKind                `json:"kinds"`
	Risk       string                             `json:"risk"`
	RiskByKind map[model.FindingKind]model.RiskFilter `json:"riskByKind"`
	Limit      int                                `json:"limit"`
}

type FindingInput struct {
	Workspace string `json:"workspace"`
	Key       string `json:"key"`
}

type UpdateFindingStatusInput struct {
	Workspace string              `json:"workspace"`
	Key       string              `json:"key"`
	Action    model.FindingAction `json:"action"`
	Comment   string              `json:"comment"`
}

type callParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
	Meta      map[string]any  `json:"_meta"`
}

type initializeParams struct {
	ProtocolVersion string `json:"protocolVersion"`
}

func New() *Server { return &Server{svc: service.New()} }

func (s *Server) Run(ctx context.Context) error {
	return s.RunIO(ctx, os.Stdin, os.Stdout)
}

func (s *Server) RunIO(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	enc := json.NewEncoder(w)
	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := scanner.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var req request
		if err := json.Unmarshal(line, &req); err != nil {
			if err := enc.Encode(response{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "Parse error"}}); err != nil {
				return err
			}
			continue
		}
		res, shouldReply := s.handle(ctx, req)
		if shouldReply {
			if err := enc.Encode(res); err != nil {
				return err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return nil
}

func (s *Server) handle(ctx context.Context, req request) (response, bool) {
	base := response{JSONRPC: "2.0", ID: req.ID}
	if req.JSONRPC != "2.0" || req.Method == "" {
		base.Error = &rpcError{Code: -32600, Message: "Invalid Request"}
		return base, hasID(req.ID)
	}

	if requested := requestProtocolVersion(req.Params); requested != "" {
		if !isSupportedProtocol(requested) {
			base.Error = &rpcError{
				Code: -32022, Message: "Unsupported protocol version",
				Data: map[string]any{"requested": requested, "supported": supportedProtocolVersions},
			}
			return base, hasID(req.ID)
		}
		if requested == "2026-07-28" {
			s.modern = true
		}
	}

	switch req.Method {
	case "server/discover":
		s.modern = true
		base.Result = map[string]any{
			"resultType":        "complete",
			"supportedVersions": supportedProtocolVersions,
			"capabilities":      map[string]any{"tools": map[string]any{}},
			"instructions":      "SonarQube tools scoped to the current Git project. Query with sonar_findings/sonar_finding, inspect local source, then use sonar_update_finding_status only for an explicitly justified status decision.",
			"ttlMs":             300000,
			"cacheScope":        "public",
			"_meta": map[string]any{
				"io.modelcontextprotocol/serverInfo": map[string]any{"name": "light-sonar-mcp", "version": Version},
			},
		}
		return base, true
	case "initialize":
		s.modern = false
		var p initializeParams
		_ = json.Unmarshal(req.Params, &p)
		protocol := selectLegacyProtocol(p.ProtocolVersion)
		base.Result = map[string]any{
			"protocolVersion": protocol,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "light-sonar-mcp", "version": Version},
			"instructions":    "SonarQube tools scoped to the current Git project. Status writes are limited to sonar_update_finding_status.",
		}
		return base, true
	case "notifications/initialized", "notifications/cancelled":
		return response{}, false
	case "ping":
		base.Result = map[string]any{}
		return base, true
	case "tools/list":
		base.Result = s.toolsListResult()
		return base, true
	case "tools/call":
		return s.callTool(ctx, base, req.Params), true
	default:
		if !hasID(req.ID) {
			return response{}, false
		}
		base.Error = &rpcError{Code: -32601, Message: "Method not found"}
		return base, true
	}
}

func (s *Server) toolsListResult() map[string]any {
	result := map[string]any{"tools": toolDefinitions()}
	if s.modern {
		result["resultType"] = "complete"
		result["ttlMs"] = 300000
		result["cacheScope"] = "public"
	}
	return result
}

func (s *Server) callTool(ctx context.Context, base response, raw json.RawMessage) response {
	var p callParams
	if err := json.Unmarshal(raw, &p); err != nil || p.Name == "" {
		base.Error = &rpcError{Code: -32602, Message: "Invalid params"}
		return base
	}
	if len(p.Arguments) == 0 || string(p.Arguments) == "null" {
		p.Arguments = json.RawMessage(`{}`)
	}

	var out any
	var err error
	switch p.Name {
	case "sonar_context":
		var in ContextInput
		if decodeArgs(p.Arguments, &in) != nil {
			base.Error = &rpcError{Code: -32602, Message: "Invalid params"}
			return base
		}
		scope := model.Scope(in.Scope)
		if scope == "" {
			scope = model.ScopeAuto
		}
		out, err = s.svc.Context(ctx, in.Workspace, scope)
	case "sonar_findings":
		var in FindingsInput
		if decodeArgs(p.Arguments, &in) != nil {
			base.Error = &rpcError{Code: -32602, Message: "Invalid params"}
			return base
		}
		scope := model.Scope(in.Scope)
		if scope == "" {
			scope = model.ScopeAuto
		}
		if len(in.Kinds) == 0 {
			in.Kinds = []model.FindingKind{model.KindBug, model.KindVulnerability, model.KindHotspot}
		}
		risk := model.RiskFilter(in.Risk)
		if risk == "" {
			risk = model.RiskFilterDefault
		}
		if in.Limit == 0 {
			in.Limit = 50
		}
		out, err = s.svc.Findings(ctx, in.Workspace, scope, in.Kinds, risk, in.RiskByKind, in.Limit)
	case "sonar_finding":
		var in FindingInput
		if decodeArgs(p.Arguments, &in) != nil || strings.TrimSpace(in.Key) == "" {
			base.Error = &rpcError{Code: -32602, Message: "Invalid params", Data: map[string]any{"required": []string{"key"}}}
			return base
		}
		out, err = s.svc.Finding(ctx, in.Workspace, in.Key)
	case "sonar_update_finding_status":
		var in UpdateFindingStatusInput
		if decodeArgs(p.Arguments, &in) != nil || strings.TrimSpace(in.Key) == "" || strings.TrimSpace(string(in.Action)) == "" {
			base.Error = &rpcError{Code: -32602, Message: "Invalid params", Data: map[string]any{"required": []string{"key", "action"}}}
			return base
		}
		out, err = s.svc.UpdateFindingStatus(ctx, in.Workspace, in.Key, in.Action, in.Comment)
	default:
		base.Error = &rpcError{Code: -32602, Message: "Unknown tool", Data: map[string]any{"name": p.Name}}
		return base
	}
	if err != nil {
		base.Result = s.toolErrorResult(err)
		return base
	}
	base.Result = s.toolSuccessResult(out)
	return base
}

func (s *Server) toolSuccessResult(v any) map[string]any {
	text, _ := json.MarshalIndent(v, "", "  ")
	result := map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": string(text)}},
		"structuredContent": v,
		"isError":           false,
	}
	if s.modern {
		result["resultType"] = "complete"
	}
	return result
}

func (s *Server) toolErrorResult(err error) map[string]any {
	payload := map[string]any{"code": apperr.CodeSonarAPIError, "message": err.Error()}
	var appErr *apperr.Error
	if errors.As(err, &appErr) {
		payload["code"] = appErr.Code
		payload["message"] = appErr.Message
		if appErr.Hint != "" {
			payload["hint"] = appErr.Hint
		}
	}
	text, _ := json.Marshal(payload)
	result := map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": string(text)}},
		"structuredContent": payload,
		"isError":           true,
	}
	if s.modern {
		result["resultType"] = "complete"
	}
	return result
}

func decodeArgs(raw json.RawMessage, dst any) error {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func requestProtocolVersion(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var p struct {
		Meta map[string]any `json:"_meta"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Meta == nil {
		return ""
	}
	v, _ := p.Meta["io.modelcontextprotocol/protocolVersion"].(string)
	return v
}

func isSupportedProtocol(v string) bool {
	for _, supported := range supportedProtocolVersions {
		if v == supported {
			return true
		}
	}
	return false
}

func selectLegacyProtocol(requested string) string {
	if requested != "" && requested != "2026-07-28" && isSupportedProtocol(requested) {
		return requested
	}
	return "2025-11-25"
}

func hasID(id json.RawMessage) bool {
	return len(id) > 0 && string(id) != "null"
}

func toolDefinitions() []any {
	readOnly := map[string]any{"readOnlyHint": true, "idempotentHint": true}
	statusWrite := map[string]any{"readOnlyHint": false, "idempotentHint": false, "destructiveHint": true}
	workspace := map[string]any{
		"type":        "string",
		"description": "Absolute path to the current repository workspace. Pass it for a globally configured MCP; when omitted the server uses its process working directory.",
	}
	scope := map[string]any{
		"type": "string", "enum": []string{"auto", "current", "latest"}, "default": "auto",
		"description": "SonarQube branch scope. auto prefers the current Git branch and falls back to the latest analyzed branch.",
	}
	return []any{
		map[string]any{
			"name":        "sonar_context",
			"description": "Resolve the current Git repository to its SonarQube project and analyzed branch. Use this before planning fixes when branch selection or fallback matters. Read-only; never exposes the token.",
			"annotations": readOnly,
			"inputSchema": map[string]any{
				"type": "object", "additionalProperties": false,
				"properties": map[string]any{"workspace": workspace, "scope": scope},
			},
		},
		map[string]any{
			"name":        "sonar_findings",
			"description": "List actionable findings for the current project. Follow explicit user requirements first. Defaults only when unspecified: BUG=HIGH/BLOCKER, VULNERABILITY=all severities, HOTSPOT=all probabilities. Use risk for one global override, or riskByKind for mixed requirements such as all BUG plus high VULNERABILITY.",
			"annotations": readOnly,
			"inputSchema": map[string]any{
				"type": "object", "additionalProperties": false,
				"properties": map[string]any{
					"workspace": workspace,
					"scope":     scope,
					"kinds": map[string]any{
						"type": "array", "default": []string{"BUG", "VULNERABILITY", "HOTSPOT"},
						"items": map[string]any{"type": "string", "enum": []string{"BUG", "VULNERABILITY", "HOTSPOT"}},
					},
					"risk": map[string]any{
						"type": "string", "enum": []string{"high", "all"},
						"description": "Optional global override for all requested kinds. Omit to use per-kind defaults.",
					},
					"riskByKind": map[string]any{
						"type": "object", "additionalProperties": false,
						"description": "Optional per-kind override derived from the user's request. Takes precedence over risk and defaults. Example: {\"BUG\":\"all\",\"VULNERABILITY\":\"high\"}.",
						"properties": map[string]any{
							"BUG":           map[string]any{"type": "string", "enum": []string{"high", "all"}},
							"VULNERABILITY": map[string]any{"type": "string", "enum": []string{"high", "all"}},
							"HOTSPOT":       map[string]any{"type": "string", "enum": []string{"high", "all"}},
						},
					},
					"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 500, "default": 50},
				},
			},
		},
		map[string]any{
			"name":        "sonar_finding",
			"description": "Get one finding with rule explanation, remediation guidance, locations, and flows. The key must belong to the current project. Inspect local source before deciding whether to fix, treat as likely false positive, mark a hotspot as contextually safe, or request review.",
			"annotations": readOnly,
			"inputSchema": map[string]any{
				"type": "object", "additionalProperties": false,
				"properties": map[string]any{
					"workspace": workspace,
					"key":       map[string]any{"type": "string", "minLength": 1, "description": "Issue or Security Hotspot key returned by sonar_findings."},
				},
				"required": []string{"key"},
			},
		},
		map[string]any{
			"name":        "sonar_update_finding_status",
			"description": "Change the SonarQube status of one finding after it has been reviewed against local source. Normal issues support false_positive, accept, reopen. Security Hotspots support safe, fixed, acknowledged, reopen. This tool writes to SonarQube and never marks a normal issue as resolved/fixed.",
			"annotations": statusWrite,
			"inputSchema": map[string]any{
				"type": "object", "additionalProperties": false,
				"properties": map[string]any{
					"workspace": workspace,
					"key":       map[string]any{"type": "string", "minLength": 1, "description": "Issue or Security Hotspot key returned by sonar_findings."},
					"action":    map[string]any{"type": "string", "enum": []string{"false_positive", "accept", "safe", "fixed", "acknowledged", "reopen"}},
					"comment":   map[string]any{"type": "string", "description": "Optional review comment. Supported only for Security Hotspot status changes."},
				},
				"required": []string{"key", "action"},
			},
		},
	}
}

func DebugProtocolLine(line []byte) string {
	// Intentionally never includes request headers or Sonar credentials; useful only in tests.
	return fmt.Sprintf("mcp message bytes=%d", len(line))
}
