package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func startMockAccountAppServer(t *testing.T, handler func(method string, params map[string]any) (any, *struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
})) string {
	t.Helper()
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params map[string]any  `json:"params"`
			}
			if json.Unmarshal(data, &req) != nil {
				continue
			}
			if len(req.ID) == 0 || string(req.ID) == "null" {
				continue
			}
			if req.Method == "initialize" {
				_ = conn.WriteJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result":  map[string]any{"userAgent": "mock"},
				})
				continue
			}
			res, rpcErr := handler(req.Method, req.Params)
			resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
			if rpcErr != nil {
				resp["error"] = rpcErr
			} else {
				resp["result"] = res
			}
			_ = conn.WriteJSON(resp)
		}
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http")
}

func TestListAccountSessionsRPC(t *testing.T) {
	endpoint := startMockAccountAppServer(t, func(method string, params map[string]any) (any, *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}) {
		if method != "accountSession/list" {
			t.Fatalf("unexpected method %q", method)
		}
		if refresh, _ := params["refreshWorkspaceMetadata"].(bool); !refresh {
			t.Fatalf("expected refreshWorkspaceMetadata=true, got %#v", params)
		}
		return map[string]any{
			"activeSessionId": "user-1",
			"sessions": []map[string]any{
				{
					"sessionId":                  "user-1",
					"email":                      "user@example.com",
					"isActive":                   true,
					"selectedWorkspaceAccountId": "acct-personal",
					"workspaces": []map[string]any{
						{"accountId": "acct-personal", "name": nil, "kind": "personal"},
						{"accountId": "acct-biz", "name": "Acme Corp", "kind": "workspace"},
					},
				},
			},
		}, nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	got, err := listAccountSessionsRPC(ctx, endpoint, true)
	if err != nil {
		t.Fatalf("listAccountSessionsRPC failed: %v", err)
	}
	if !got.Available || got.ActiveSessionID != "user-1" || len(got.Sessions) != 1 {
		t.Fatalf("unexpected list result: %+v", got)
	}
	workspaces := got.Sessions[0].Workspaces
	if len(workspaces) != 2 || !workspaces[0].Active || workspaces[1].Active {
		t.Fatalf("unexpected workspace active states: %+v", workspaces)
	}
	if workspaces[1].Name != "Acme Corp" || workspaces[1].Kind != "workspace" {
		t.Fatalf("unexpected workspace metadata: %+v", workspaces[1])
	}
}

func TestSwitchAccountSessionRPCImmediate(t *testing.T) {
	endpoint := startMockAccountAppServer(t, func(method string, params map[string]any) (any, *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}) {
		if method != "accountSession/switch" {
			t.Fatalf("unexpected method %q", method)
		}
		if params["sessionId"] != "user-1" || params["accountId"] != "acct-biz" {
			t.Fatalf("unexpected switch params: %#v", params)
		}
		return map[string]any{
			"activeSessionId": "user-1",
			"sessions": []map[string]any{
				{
					"sessionId":                  "user-1",
					"isActive":                   true,
					"selectedWorkspaceAccountId": "acct-biz",
					"workspaces": []map[string]any{
						{"accountId": "acct-personal", "kind": "personal"},
						{"accountId": "acct-biz", "name": "Acme Corp", "kind": "workspace"},
					},
				},
			},
		}, nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	got, err := switchAccountSessionRPC(ctx, endpoint, "user-1", "acct-biz")
	if err != nil {
		t.Fatalf("switchAccountSessionRPC failed: %v", err)
	}
	if !got.Switched || got.LoginRequired || got.SelectedWorkspaceAccountID != "acct-biz" {
		t.Fatalf("unexpected switch result: %+v", got)
	}
}

func TestSwitchAccountSessionRPCBrowserLoginRequired(t *testing.T) {
	endpoint := startMockAccountAppServer(t, func(method string, _ map[string]any) (any, *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}) {
		return map[string]any{
			"loginId": "login-123",
			"authUrl": "https://auth.openai.com/authorize?state=abc",
		}, nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	got, err := switchAccountSessionRPC(ctx, endpoint, "user-1", "acct-biz")
	if err != nil {
		t.Fatalf("switchAccountSessionRPC failed: %v", err)
	}
	if got.Switched || !got.LoginRequired || got.LoginID != "login-123" || !isSafeExternalAuthURL(got.AuthURL) {
		t.Fatalf("unexpected browser-login result: %+v", got)
	}
}

func TestFormatWorkspaceLabelAndSafeURL(t *testing.T) {
	personal := accountWorkspaceChoice{AccountID: "acct-1", Kind: "personal", Email: "a@example.com"}
	biz := accountWorkspaceChoice{AccountID: "acct-2", Kind: "workspace", Name: "San-Hsien", Email: "a@example.com"}
	if got := formatWorkspaceLabel(personal, "zh", false); got != "個人帳號" {
		t.Fatalf("personal zh label = %q", got)
	}
	if got := formatWorkspaceLabel(personal, "en", true); got != "Personal (a@example.com)" {
		t.Fatalf("personal en multi-session label = %q", got)
	}
	if got := formatWorkspaceLabel(biz, "zh", false); got != "商務工作區：San-Hsien" {
		t.Fatalf("biz zh label = %q", got)
	}
	if got := formatWorkspaceLabel(biz, "en", false); got != "Workspace: San-Hsien" {
		t.Fatalf("biz en label = %q", got)
	}
	if isSafeExternalAuthURL("javascript:alert(1)") || isSafeExternalAuthURL("http://127.0.0.1/x") {
		t.Fatal("unsafe auth URL was accepted")
	}
	if !isSafeExternalAuthURL("https://auth.openai.com/login") {
		t.Fatal("valid https auth URL was rejected")
	}
}
