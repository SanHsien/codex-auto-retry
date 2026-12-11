package main

import (
	"context"
	"testing"
)

// refreshAwareAccountFixture mimics the live Codex app-server: without
// refreshWorkspaceMetadata it omits workspace names and non-selected
// workspaces, so the list differs from the refreshed list shown to the user.
func refreshAwareAccountFixture(params map[string]any) map[string]any {
	fixture := inactiveAccountFixture()
	session := fixture["sessions"].([]any)[0].(map[string]any)
	if refresh, _ := params["refreshWorkspaceMetadata"].(bool); refresh {
		session["workspaces"] = append(session["workspaces"].([]any),
			map[string]any{"accountId": "acct-personal", "name": "Personal", "kind": "personal"})
		return fixture
	}
	delete(session["workspaces"].([]any)[0].(map[string]any), "name")
	return fixture
}

func refreshAwareService(t *testing.T, sends *int) *managementService {
	return round3Service(t, func(method string, params map[string]any) (any, *round3RPCError) {
		switch method {
		case "accountSession/list":
			return refreshAwareAccountFixture(params), nil
		case "thread/loaded/list":
			return map[string]any{"data": []string{}}, nil
		case "accountSession/switch":
			*sends++
			return accountFixture(), nil
		}
		t.Errorf("unexpected method %s", method)
		return nil, nil
	})
}

// Live 2026-12-08: every confirmed switch failed because the post-confirmation
// check re-listed without refreshWorkspaceMetadata and never matched the target.
func TestConfirmedSwitchSurvivesUnrefreshedListShape(t *testing.T) {
	var sends int
	m := refreshAwareService(t, &sends)
	if result, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz"); err != nil || !result.Switched || sends != 1 {
		t.Fatalf("confirmed switch was refused: %+v %v (sends=%d)", result, err, sends)
	}
}

func TestMCPConfirmedSwitchHandleSurvivesUnrefreshedListShape(t *testing.T) {
	var sends int
	m := refreshAwareService(t, &sends)
	client := accountMCPSession(t, m)
	var list mcpAccountListResult
	round4CallTool(t, client, "list_account_sessions", nil, &list)
	var target string
	for _, ws := range list.Sessions[0].Workspaces {
		if ws.Kind == publicAccountKind("workspace") {
			target = ws.Target
		}
	}
	var result mcpAccountSwitchResult
	round4CallTool(t, client, "switch_account_session", map[string]any{"target": target}, &result)
	if !result.Switched || sends != 1 {
		t.Fatalf("MCP switch handle rejected after confirmation: %+v (sends=%d)", result, sends)
	}
}
