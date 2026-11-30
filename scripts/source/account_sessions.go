package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

type AccountWorkspace struct {
	AccountID string `json:"account_id" jsonschema:"OpenAI account or workspace identifier"`
	Name      string `json:"name,omitempty" jsonschema:"workspace display name when provided by Codex"`
	Kind      string `json:"kind,omitempty" jsonschema:"account kind such as personal or workspace"`
	Active    bool   `json:"active" jsonschema:"whether this workspace is currently selected"`
}

type AccountSession struct {
	SessionID                  string             `json:"session_id" jsonschema:"Codex account session identifier"`
	Email                      string             `json:"email,omitempty" jsonschema:"account email address when reported by Codex"`
	DisplayName                string             `json:"display_name,omitempty" jsonschema:"account display name when reported by Codex"`
	Active                     bool               `json:"active" jsonschema:"whether this session is currently active"`
	SelectedWorkspaceAccountID string             `json:"selected_workspace_account_id,omitempty" jsonschema:"currently active workspace account identifier"`
	Workspaces                 []AccountWorkspace `json:"workspaces" jsonschema:"available personal and business workspaces for this session"`
}

type AccountSessionListResult struct {
	Available       bool             `json:"available" jsonschema:"whether the shared Codex backend answered account session queries"`
	Reason          string           `json:"reason,omitempty" jsonschema:"privacy-safe reason when account switching is unavailable"`
	ActiveSessionID string           `json:"active_session_id,omitempty" jsonschema:"currently active Codex session identifier"`
	Sessions        []AccountSession `json:"sessions" jsonschema:"available Codex account sessions and their workspaces"`
}

type AccountSessionSwitchResult struct {
	Switched                   bool             `json:"switched" jsonschema:"whether the active account or workspace switched immediately"`
	LoginRequired              bool             `json:"login_required" jsonschema:"whether browser sign-in is required to complete switching"`
	LoginID                    string           `json:"login_id,omitempty" jsonschema:"pending login identifier when browser sign-in is required"`
	AuthURL                    string           `json:"auth_url,omitempty" jsonschema:"HTTPS browser sign-in URL when browser sign-in is required"`
	ActiveSessionID            string           `json:"active_session_id,omitempty" jsonschema:"active Codex session identifier after switching"`
	SelectedWorkspaceAccountID string           `json:"selected_workspace_account_id,omitempty" jsonschema:"active workspace account identifier after switching"`
	Notice                     string           `json:"notice,omitempty" jsonschema:"human-readable switch outcome"`
	Sessions                   []AccountSession `json:"sessions,omitempty" jsonschema:"updated Codex account sessions after an immediate switch"`
}

type accountWorkspaceChoice struct {
	SessionID   string
	AccountID   string
	Kind        string
	Name        string
	Email       string
	DisplayName string
	Active      bool
}

type rawAccountWorkspace struct {
	AccountID string  `json:"accountId"`
	Name      *string `json:"name"`
	Kind      *string `json:"kind"`
}

type rawAccountSession struct {
	SessionID                  string                `json:"sessionId"`
	Email                      *string               `json:"email"`
	DisplayName                *string               `json:"displayName"`
	IsActive                   bool                  `json:"isActive"`
	SelectedWorkspaceAccountID *string               `json:"selectedWorkspaceAccountId"`
	Workspaces                 []rawAccountWorkspace `json:"workspaces"`
}

type rawAccountSessionListResponse struct {
	ActiveSessionID string              `json:"activeSessionId"`
	Sessions        []rawAccountSession `json:"sessions"`
}

type rawAccountSessionSwitchResponse struct {
	ActiveSessionID string              `json:"activeSessionId"`
	Sessions        []rawAccountSession `json:"sessions"`
	LoginID         string              `json:"loginId"`
	AuthURL         string              `json:"authUrl"`
}

func sharedAppServerEndpoint(port int) (string, error) {
	if port < 1024 || port > 65535 {
		return "", errors.New("shared app-server port is invalid")
	}
	return fmt.Sprintf("ws://127.0.0.1:%d", port), nil
}

func decodeAccountSessionList(raw rawAccountSessionListResponse) AccountSessionListResult {
	sessions := make([]AccountSession, 0, len(raw.Sessions))
	for _, s := range raw.Sessions {
		selectedID := strings.TrimSpace(derefString(s.SelectedWorkspaceAccountID))
		activeSession := s.IsActive || (raw.ActiveSessionID != "" && s.SessionID == raw.ActiveSessionID)
		workspaces := make([]AccountWorkspace, 0, len(s.Workspaces))
		for _, ws := range s.Workspaces {
			accountID := strings.TrimSpace(ws.AccountID)
			if accountID == "" {
				continue
			}
			workspaces = append(workspaces, AccountWorkspace{
				AccountID: accountID,
				Name:      strings.TrimSpace(derefString(ws.Name)),
				Kind:      strings.TrimSpace(derefString(ws.Kind)),
				Active:    activeSession && selectedID != "" && accountID == selectedID,
			})
		}
		sessions = append(sessions, AccountSession{
			SessionID:                  strings.TrimSpace(s.SessionID),
			Email:                      strings.TrimSpace(derefString(s.Email)),
			DisplayName:                strings.TrimSpace(derefString(s.DisplayName)),
			Active:                     activeSession,
			SelectedWorkspaceAccountID: selectedID,
			Workspaces:                 workspaces,
		})
	}
	return AccountSessionListResult{
		Available:       true,
		ActiveSessionID: strings.TrimSpace(raw.ActiveSessionID),
		Sessions:        sessions,
	}
}

func listAccountSessionsRPC(ctx context.Context, endpoint string, refresh bool) (AccountSessionListResult, error) {
	client, err := dialAppServerRPC(ctx, endpoint)
	if err != nil {
		return AccountSessionListResult{Available: false, Reason: "shared_app_server_unreachable", Sessions: []AccountSession{}}, err
	}
	defer func() { _ = client.Close() }()

	var raw rawAccountSessionListResponse
	params := map[string]any{"refreshWorkspaceMetadata": refresh}
	if err := client.Call(ctx, "accountSession/list", params, &raw); err != nil {
		return AccountSessionListResult{Available: false, Reason: "account_session_list_failed", Sessions: []AccountSession{}}, err
	}
	return decodeAccountSessionList(raw), nil
}

func switchAccountSessionRPC(ctx context.Context, endpoint, sessionID, accountID string) (AccountSessionSwitchResult, error) {
	sessionID = strings.TrimSpace(sessionID)
	accountID = strings.TrimSpace(accountID)
	if sessionID == "" || accountID == "" {
		return AccountSessionSwitchResult{}, errors.New("session_id and account_id are required")
	}
	client, err := dialAppServerRPC(ctx, endpoint)
	if err != nil {
		return AccountSessionSwitchResult{}, err
	}
	defer func() { _ = client.Close() }()

	var rawBytes json.RawMessage
	params := map[string]any{
		"sessionId":         sessionID,
		"accountId":         accountID,
		"allowBrowserLogin": true,
	}
	if err := client.Call(ctx, "accountSession/switch", params, &rawBytes); err != nil {
		return AccountSessionSwitchResult{}, err
	}
	var parsed rawAccountSessionSwitchResponse
	if len(rawBytes) > 0 && string(rawBytes) != "null" {
		if err := json.Unmarshal(rawBytes, &parsed); err != nil {
			return AccountSessionSwitchResult{}, fmt.Errorf("decode accountSession/switch result: %w", err)
		}
	}
	if strings.TrimSpace(parsed.AuthURL) != "" {
		if !isSafeExternalAuthURL(parsed.AuthURL) {
			return AccountSessionSwitchResult{}, errors.New("登入網址不安全，請在 Codex 檢查 / Unsafe sign-in URL; check in Codex")
		}
		return AccountSessionSwitchResult{
			Switched:      false,
			LoginRequired: true,
			LoginID:       strings.TrimSpace(parsed.LoginID),
			AuthURL:       strings.TrimSpace(parsed.AuthURL),
		}, nil
	}
	decoded := decodeAccountSessionList(rawAccountSessionListResponse{
		ActiveSessionID: parsed.ActiveSessionID,
		Sessions:        parsed.Sessions,
	})
	selectedID := ""
	confirmed := false
	for _, s := range decoded.Sessions {
		if parsed.ActiveSessionID == sessionID && s.SessionID == sessionID && s.Active && s.SelectedWorkspaceAccountID == accountID {
			selectedID = s.SelectedWorkspaceAccountID
			for _, ws := range s.Workspaces {
				if ws.AccountID == accountID && ws.Active {
					confirmed = true
				}
			}
			break
		}
	}
	return AccountSessionSwitchResult{
		Switched:                   confirmed,
		LoginRequired:              false,
		ActiveSessionID:            decoded.ActiveSessionID,
		SelectedWorkspaceAccountID: selectedID,
		Sessions:                   decoded.Sessions,
	}, nil
}

func flattenAccountWorkspaceChoices(result AccountSessionListResult) []accountWorkspaceChoice {
	choices := make([]accountWorkspaceChoice, 0)
	for _, s := range result.Sessions {
		for _, ws := range s.Workspaces {
			choices = append(choices, accountWorkspaceChoice{
				SessionID:   s.SessionID,
				AccountID:   ws.AccountID,
				Kind:        ws.Kind,
				Name:        ws.Name,
				Email:       s.Email,
				DisplayName: s.DisplayName,
				Active:      ws.Active,
			})
		}
	}
	return choices
}

func formatWorkspaceLabel(choice accountWorkspaceChoice, lang string, multipleSessions bool) string {
	choice.Name = safeAccountLabel(choice.Name)
	choice.Email = safeAccountLabel(choice.Email)
	choice.AccountID = safeAccountLabel(choice.AccountID)
	L := func(zh, en string) string { return text(lang, zh, en) }
	kind := strings.ToLower(strings.TrimSpace(choice.Kind))
	var label string
	switch {
	case kind == "personal":
		label = L("個人帳號", "Personal")
	case choice.Name != "":
		label = L("商務工作區：", "Workspace: ") + choice.Name
	default:
		shortID := choice.AccountID
		if len(shortID) > 8 {
			shortID = shortID[:8]
		}
		label = L("工作區 ", "Workspace ") + shortID
	}
	if multipleSessions && choice.Email != "" {
		label += " (" + choice.Email + ")"
	}
	return label
}

func isSafeExternalAuthURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed != raw || strings.ContainsAny(trimmed, " \t\r\n") {
		return false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	// DEFAULT_ISSUER in official openai/codex codex-rs/login/src/server.rs.
	// Exact ASCII host only: no suffix, IDN, userinfo, trailing dot or IP.
	if parsed.Scheme != "https" || parsed.User != nil || parsed.Opaque != "" {
		return false
	}
	return parsed.Host == "auth.openai.com" || parsed.Host == "auth.openai.com:443"
}

// Keep untrusted identity strings on one short line in native prompts and tray.
func safeAccountLabel(value string) string {
	runes := make([]rune, 0, 120)
	for _, r := range value {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			continue
		}
		if len(runes) == 120 {
			break
		}
		runes = append(runes, r)
	}
	return strings.TrimSpace(string(runes))
}

// Visibility is advisory; every MCP result is safe even for a noncompliant host.
// Workspace names can contain emails too, so expose neutral ordinal labels.
func maskAccountSessions(sessions []AccountSession) []AccountSession {
	masked := make([]AccountSession, len(sessions))
	for i, session := range sessions {
		session.Email = "***@***"
		session.DisplayName = fmt.Sprintf("帳號 / Account %d", i+1)
		session.Workspaces = append([]AccountWorkspace(nil), session.Workspaces...)
		for j := range session.Workspaces {
			session.Workspaces[j].Name = fmt.Sprintf("工作區 / Workspace %d", j+1)
			session.Workspaces[j].Kind = "workspace"
		}
		masked[i] = session
	}
	return masked
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
