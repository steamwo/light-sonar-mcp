package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestModernDiscoverAndToolsList(t *testing.T) {
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := New().RunIO(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 responses, got %d: %s", len(lines), out.String())
	}
	var discover map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &discover); err != nil {
		t.Fatal(err)
	}
	dr := discover["result"].(map[string]any)
	if dr["resultType"] != "complete" {
		t.Fatalf("modern discover missing resultType: %#v", dr)
	}
	var list map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &list); err != nil {
		t.Fatal(err)
	}
	lr := list["result"].(map[string]any)
	if lr["resultType"] != "complete" {
		t.Fatalf("modern tools/list missing resultType: %#v", lr)
	}
	tools := lr["tools"].([]any)
	if len(tools) != 4 {
		t.Fatalf("expected 4 tools, got %d", len(tools))
	}
}

func TestModernInlineMetaWithoutDiscover(t *testing.T) {
	input := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}` + "\n"
	var out bytes.Buffer
	if err := New().RunIO(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &got); err != nil {
		t.Fatal(err)
	}
	result := got["result"].(map[string]any)
	if result["resultType"] != "complete" {
		t.Fatalf("inline modern request was not detected: %#v", result)
	}
}

func TestLegacyInitializeAndToolsList(t *testing.T) {
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := New().RunIO(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("notification should not receive a response: %s", out.String())
	}
	var init map[string]any
	_ = json.Unmarshal([]byte(lines[0]), &init)
	ir := init["result"].(map[string]any)
	if ir["protocolVersion"] != "2025-06-18" {
		t.Fatalf("unexpected negotiated version: %#v", ir)
	}
	var list map[string]any
	_ = json.Unmarshal([]byte(lines[1]), &list)
	lr := list["result"].(map[string]any)
	if _, exists := lr["resultType"]; exists {
		t.Fatalf("legacy result should not require modern resultType: %#v", lr)
	}
}

func TestUnsupportedModernProtocolReturnsNegotiationError(t *testing.T) {
	input := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2099-01-01"}}}` + "\n"
	var out bytes.Buffer
	if err := New().RunIO(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &got); err != nil {
		t.Fatal(err)
	}
	if got.Error.Code != -32022 {
		t.Fatalf("unexpected error code: %d", got.Error.Code)
	}
}
