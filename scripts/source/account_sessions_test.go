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

type accountTestDisconnect struct{}

type accountTestLogin struct {
	id    string
	url   string
	after func(*websocket.Conn)
}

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
			if _, disconnect := res.(accountTestDisconnect); disconnect {
				return
			}
			login, handsOff := res.(accountTestLogin)
			if handsOff {
				if login.url == "" {
					login.url = "https://auth.openai.com/authorize?state=mock"
				}
				res = map[string]any{"loginId": login.id, "authUrl": login.url}
			}
			resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
			if rpcErr != nil {
				resp["error"] = rpcErr
			} else {
				resp["result"] = res
			}
			_ = conn.WriteJSON(resp)
			if handsOff {
				login.after(conn)
			}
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
			t.Errorf("unexpected method %q", method)
		}
		if refresh, _ := params["refreshWorkspaceMetadata"].(bool); !refresh {
			t.Errorf("expected refreshWorkspaceMetadata=true, got %#v", params)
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
			t.Errorf("unexpected method %q", method)
		}
		if params["sessionId"] != "user-1" || params["accountId"] != "biz-abcdefghijkl" {
			t.Errorf("unexpected switch params: %#v", params)
		}
		return map[string]any{
			"activeSessionId": "user-1",
			"sessions": []map[string]any{
				{
					"sessionId":                  "user-1",
					"isActive":                   true,
					"selectedWorkspaceAccountId": "biz-abcdefghijkl",
					"workspaces": []map[string]any{
						{"accountId": "personal-abcdefghijkl", "kind": "personal"},
						{"accountId": "biz-abcdefghijkl", "name": "Acme Corp", "kind": "workspace"},
					},
				},
			},
		}, nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	got, err := switchAccountSessionRPC(ctx, endpoint, "user-1", "biz-abcdefghijkl")
	if err != nil {
		t.Fatalf("switchAccountSessionRPC failed: %v", err)
	}
	if !got.Switched || got.LoginRequired || got.SelectedWorkspaceAccountID != "biz-abcdefghijkl" {
		t.Fatalf("unexpected switch result: %+v", got)
	}
	for _, workspace := range got.Sessions[0].Workspaces {
		if workspace.Identifier == workspace.AccountID {
			t.Error("switch result disclosed the full ID for colliding suffixes")
		}
	}
}

func TestSwitchAccountSessionRPCBrowserLoginCompletes(t *testing.T) {
	endpoint := startMockAccountAppServer(t, func(method string, _ map[string]any) (any, *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}) {
		return accountTestLogin{id: "login-123", after: func(conn *websocket.Conn) {
			writeMockLoginCompletion(conn, "login-123", true)
		}}, nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	got, err := switchAccountSessionRPC(ctx, endpoint, "user-1", "acct-biz", accountSwitchRPCOptions{open: func(_ context.Context, authURL string) error {
		if !isSafeExternalAuthURL(authURL) {
			t.Error("unsafe browser URL")
		}
		return nil
	}})
	if err != nil {
		t.Fatalf("switchAccountSessionRPC failed: %v", err)
	}
	if !got.Switched || got.LoginRequired {
		t.Fatalf("unexpected browser-login result: %+v", got)
	}
}

func TestFormatWorkspaceLabelAndSafeURL(t *testing.T) {
	choice := accountWorkspaceChoice{AccountID: "acct-22", Identifier: "工作區 / Workspace 1", Kind: "workspace", Name: "A&B", Email: "a@example.com"}
	label := formatWorkspaceLabel(choice)
	for _, want := range []string{"a@example.com", "A&&B", "workspace", "Workspace 1"} {
		if !strings.Contains(label, want) {
			t.Errorf("tray label missing %q", want)
		}
	}
	if strings.Contains(label, choice.AccountID) {
		t.Fatal("tray label exposed short account ID")
	}
	if isSafeExternalAuthURL("javascript:alert(1)") || isSafeExternalAuthURL("http://127.0.0.1/x") {
		t.Fatal("unsafe auth URL was accepted")
	}
	if !isSafeExternalAuthURL("https://auth.openai.com/login") {
		t.Fatal("valid https auth URL was rejected")
	}
}
