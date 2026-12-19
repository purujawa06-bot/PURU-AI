package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestHTTPTransportDisablesStandaloneSSE(t *testing.T) {
	tb, err := buildTransport(ServerConfig{Transport: TransportHTTP, URL: "https://example.invalid/mcp"}, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("buildTransport: %v", err)
	}
	st, ok := tb.transport.(*sdk.StreamableClientTransport)
	if !ok {
		t.Fatalf("transport = %T, want *sdk.StreamableClientTransport", tb.transport)
	}
	if !st.DisableStandaloneSSE {
		t.Fatal("standalone SSE must be disabled for HTTP MCP servers")
	}
}

func TestIsDeadSessionError(t *testing.T) {
	if !isDeadSessionError(fmt.Errorf("connection closed: calling %q: %w", "tools/call", sdk.ErrConnectionClosed)) {
		t.Fatal("ErrConnectionClosed should be a dead-session error")
	}
	if !isDeadSessionError(fmt.Errorf("calling %q: %w", "tools/call", sdk.ErrSessionMissing)) {
		t.Fatal("ErrSessionMissing should be a dead-session error")
	}
	if !isDeadSessionError(fmt.Errorf("connection closed: calling \"tools/call\": standalone SSE stream: Conflict")) {
		t.Fatal("string-wrapped connection closed should be a dead-session error")
	}
	if isDeadSessionError(context.DeadlineExceeded) {
		t.Fatal("deadline exceeded must not be treated as a dead session")
	}
	if isDeadSessionError(fmt.Errorf("tool returned an error")) {
		t.Fatal("tool-level errors must not be treated as a dead session")
	}
}

// fakeLegacyMCP speaks enough of the legacy Streamable HTTP protocol
// (2025-11-25) to exercise the SDK client. The first tools/call returns 404
// (session gone) so the manager must reconnect and retry.
type fakeLegacyMCP struct {
	mu       sync.Mutex
	gets     int
	callReqs int
	initReqs int
}

func (h *fakeLegacyMCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.mu.Lock()
		h.gets++
		h.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		http.Error(w, "conflict", http.StatusConflict)
		return
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodPost:
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	writeJSON := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	if len(req.ID) == 0 || string(req.ID) == "null" {
		// notification
		w.WriteHeader(http.StatusAccepted)
		return
	}

	switch req.Method {
	case "server/discover":
		// Force the legacy initialize fallback.
		writeJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"error":   map[string]any{"code": -32601, "message": "method not found"},
		})
	case "initialize":
		h.mu.Lock()
		h.initReqs++
		sid := fmt.Sprintf("s%d", h.initReqs)
		h.mu.Unlock()
		w.Header().Set("Mcp-Session-Id", sid)
		writeJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"protocolVersion": "2025-11-25",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "fake", "version": "1.0"},
			},
		})
	case "tools/list":
		writeJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"tools": []map[string]any{{
					"name":        "echo",
					"description": "echo",
					"inputSchema": map[string]any{"type": "object"},
				}},
			},
		})
	case "tools/call":
		if strings.TrimSpace(r.Header.Get("Mcp-Session-Id")) == "" {
			http.Error(w, "missing session", http.StatusBadRequest)
			return
		}
		h.mu.Lock()
		h.callReqs++
		fail := h.callReqs == 1
		h.mu.Unlock()
		if fail {
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
		writeJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"content": []map[string]any{{"type": "text", "text": "ok"}},
			},
		})
	default:
		writeJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  map[string]any{},
		})
	}
}

func TestCallToolReconnectsAfterDeadSession(t *testing.T) {
	t.Setenv("PURU_MCP_CONFIG", "")
	fake := &fakeLegacyMCP{}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	dir := t.TempDir()
	store := NewStore(dir)
	if err := store.Save(File{
		Settings: DefaultSettings(),
		MCPServers: map[string]ServerConfig{
			"fake": {Transport: TransportHTTP, URL: srv.URL},
		},
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	mgr := NewManager(store, dir, dir)
	defer mgr.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := mgr.Refresh(ctx); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if names := mgr.ToolNames("fake"); len(names) != 1 || names[0] != "echo" {
		t.Fatalf("tools = %v, want [echo]", names)
	}

	out, err := mgr.CallTool(ctx, "mcp__fake__echo", map[string]any{"text": "hi"})
	if err != nil {
		t.Fatalf("CallTool should recover from dead session: %v", err)
	}
	if out != "ok" {
		t.Fatalf("result = %q, want ok", out)
	}

	fake.mu.Lock()
	gets, calls, inits := fake.gets, fake.callReqs, fake.initReqs
	fake.mu.Unlock()
	if gets != 0 {
		t.Fatalf("standalone SSE GET requests = %d, want 0", gets)
	}
	if calls != 2 {
		t.Fatalf("tools/call requests = %d, want 2 (initial failure + retry)", calls)
	}
	if inits != 2 {
		t.Fatalf("initialize requests = %d, want 2 (initial + reconnect)", inits)
	}
}
