package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
	"unicode"
)

type AccountWorkspace struct {
	Identifier string `json:"identifier,omitempty" jsonschema:"truncated workspace suffix or a local ordinal"`
	AccountID  string `json:"account_id" jsonschema:"OpenAI account or workspace identifier"`
	Name       string `json:"name,omitempty" jsonschema:"workspace display name when provided by Codex"`
	Kind       string `json:"kind,omitempty" jsonschema:"account kind such as personal or workspace"`
	Active     bool   `json:"active" jsonschema:"whether this workspace is currently selected"`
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
	Notice          string           `json:"notice,omitempty" jsonschema:"human-readable guidance when account switching is unavailable"`
	ActiveSessionID string           `json:"active_session_id,omitempty" jsonschema:"currently active Codex session identifier"`
	Sessions        []AccountSession `json:"sessions" jsonschema:"available Codex account sessions and their workspaces"`
}

type AccountSessionSwitchResult struct {
	AlreadyActive              bool             `json:"already_active,omitempty"`
	Switched                   bool             `json:"switched" jsonschema:"whether the active account or workspace switched"`
	LoginRequired              bool             `json:"login_required" jsonschema:"whether browser sign-in is required to complete switching"`
	ActiveSessionID            string           `json:"active_session_id,omitempty" jsonschema:"active Codex session identifier after switching"`
	SelectedWorkspaceAccountID string           `json:"selected_workspace_account_id,omitempty" jsonschema:"active workspace account identifier after switching"`
	Notice                     string           `json:"notice,omitempty" jsonschema:"human-readable switch outcome"`
	Sessions                   []AccountSession `json:"sessions,omitempty" jsonschema:"updated Codex account sessions after an immediate switch"`
}

type accountWorkspaceChoice struct {
	Identifier  string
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

type rawAccountLoginResponse struct {
	LoginID string          `json:"loginId"`
	AuthURL json.RawMessage `json:"authUrl"`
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
		selectedID := derefString(s.SelectedWorkspaceAccountID)
		activeSession := s.IsActive || (raw.ActiveSessionID != "" && s.SessionID == raw.ActiveSessionID)
		workspaces := make([]AccountWorkspace, 0, len(s.Workspaces))
		for _, ws := range s.Workspaces {
			accountID := ws.AccountID
			if accountID == "" {
				continue
			}
			workspaces = append(workspaces, AccountWorkspace{
				AccountID: accountID,
				Name:      strings.TrimSpace(derefString(ws.Name)),
				Kind:      derefString(ws.Kind),
				Active:    activeSession && selectedID != "" && accountID == selectedID,
			})
		}
		sessions = append(sessions, AccountSession{
			SessionID:                  s.SessionID,
			Email:                      strings.TrimSpace(derefString(s.Email)),
			DisplayName:                strings.TrimSpace(derefString(s.DisplayName)),
			Active:                     activeSession,
			SelectedWorkspaceAccountID: selectedID,
			Workspaces:                 workspaces,
		})
	}
	return AccountSessionListResult{
		Available:       true,
		ActiveSessionID: raw.ActiveSessionID,
		Sessions:        sessions,
	}
}

func listAccountSessionsRPC(ctx context.Context, endpoint string, refresh bool, verifiers ...func(net.Conn) error) (AccountSessionListResult, error) {
	var verify func(net.Conn) error
	if len(verifiers) > 0 {
		verify = verifiers[0]
	}
	client, err := dialAppServerRPCVerified(ctx, endpoint, verify)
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

type accountSwitchRPCOptions struct {
	prepare context.Context
	check   func(*appServerRPCClient) error
	record  func(time.Time) error
	open    func(context.Context, string) error
	verify  func(net.Conn) error
	timeout time.Duration
}

const accountSwitchRPCTimeout = 75 * time.Second
const accountLoginCancelTimeout = 5 * time.Second
const accountBrowserLaunchTimeout = 5 * time.Second

var errAccountSwitchUnconfirmed = accountSwitchError("無法確認切換結果；Codex 可能仍有未完成的登入，請在 Codex 檢查", "Switch outcome unconfirmed; Codex may still have an unfinished login, check in Codex")
var errAccountSwitchNotSent = accountSwitchError("中止準備，未送出切換請求", "Preparation stopped; switch request not sent")
var errAccountLoginFailed = accountSwitchError("登入失敗，請在 Codex 確認結果", "Sign-in failed; check the result in Codex")

func switchAccountSessionRPC(ctx context.Context, endpoint, sessionID, accountID string, options ...accountSwitchRPCOptions) (AccountSessionSwitchResult, error) {
	if !validAccountID(sessionID) || !validAccountID(accountID) {
		return AccountSessionSwitchResult{}, accountSwitchError("目標 ID 無效，未切換", "Invalid target ID; not switched")
	}
	prepCtx, prepCancel := context.WithTimeout(ctx, accountListTimeout)
	defer prepCancel()
	var verify func(net.Conn) error
	var open func(context.Context, string) error
	var check func(*appServerRPCClient) error
	var record func(time.Time) error
	limit := accountSwitchRPCTimeout
	if len(options) > 0 {
		verify = options[0].verify
		open = options[0].open
		check = options[0].check
		record = options[0].record
		if options[0].timeout > 0 {
			limit = options[0].timeout
		}
		if options[0].prepare != nil {
			prepCtx = options[0].prepare
		}
	}
	client, err := dialAppServerRPCVerified(prepCtx, endpoint, verify)
	if err != nil {
		return AccountSessionSwitchResult{}, errAccountSwitchNotSent
	}
	defer func() { _ = client.Close() }()

	if check != nil {
		if err := check(client); err != nil {
			return AccountSessionSwitchResult{}, err
		}
	}

	var rawBytes json.RawMessage
	params := map[string]any{
		"sessionId":         sessionID,
		"accountId":         accountID,
		"allowBrowserLogin": true,
	}
	// Preparation follows the caller. Once sending begins, wait independently:
	// an interrupted caller cannot safely infer that the switch did not happen.
	rpcCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
	defer cancel()
	deadline, _ := rpcCtx.Deadline()
	unconfirmed := func() (AccountSessionSwitchResult, error) {
		<-rpcCtx.Done()
		return AccountSessionSwitchResult{}, errAccountSwitchUnconfirmed
	}
	started := false
	if err := client.callWithLimit(rpcCtx, "accountSession/switch", params, &rawBytes, limit, func() error {
		if err := prepCtx.Err(); err != nil {
			return err
		}
		if record != nil {
			if err := record(deadline); err != nil {
				return err
			}
		}
		if verify != nil {
			if err := verify(client.connection.UnderlyingConn()); err != nil {
				return err
			}
		}
		if err := prepCtx.Err(); err != nil {
			return err
		}
		if err := rpcCtx.Err(); err != nil {
			return err
		}
		started = true // A write error can still mean the peer received the request.
		return nil
	}); err != nil {
		if !started {
			return AccountSessionSwitchResult{}, errAccountSwitchNotSent
		}
		return unconfirmed()
	}
	// Decode the login fields independently so malformed session metadata
	// cannot prevent cancellation of a login with a valid ID.
	var login rawAccountLoginResponse
	if json.Unmarshal(rawBytes, &login) != nil {
		return unconfirmed()
	}
	if len(login.AuthURL) != 0 || login.LoginID != "" {
		var authURL string
		if login.LoginID == "" {
			return unconfirmed()
		}
		// Reserve time to reconnect and cancel before the one persisted deadline.
		cancelAt := deadline.Add(-min(accountLoginCancelTimeout, limit/5))
		cancelAtDeadline := func() (AccountSessionSwitchResult, error) {
			// A timed-out WebSocket read cannot be resumed. Reconnect only to
			// the same verified backend and keep the original deadline.
			_ = client.Close()
			<-time.After(time.Until(cancelAt))
			verifyRecovery := func(conn net.Conn) error {
				if verify == nil {
					return nil
				}
				// The native ownership queries are read-only and may block.
				// On timeout the dialer closes this socket without sending RPCs.
				verified := make(chan error, 1)
				go func() { verified <- verify(conn) }()
				select {
				case err := <-verified:
					return err
				case <-rpcCtx.Done():
					return rpcCtx.Err()
				}
			}
			if recovery, err := dialAppServerRPCVerified(rpcCtx, endpoint, verifyRecovery); err == nil {
				_, _ = cancelAbandonedAccountLogin(rpcCtx, recovery, login.LoginID)
				_ = recovery.Close()
			}
			return unconfirmed()
		}
		launchCtx, stopLaunch := context.WithDeadline(ctx, cancelAt)
		handoff := open != nil && json.Unmarshal(login.AuthURL, &authURL) == nil &&
			isSafeExternalAuthURL(authURL) && launchAccountBrowser(launchCtx, open, authURL) == nil
		stopLaunch()
		if !handoff {
			status, err := cancelAbandonedAccountLogin(rpcCtx, client, login.LoginID)
			if status == "canceled" {
				return AccountSessionSwitchResult{}, errAccountLoginCancelled
			}
			var rejected *appServerRequestError
			if err != nil && !errors.As(err, &rejected) {
				return cancelAtDeadline()
			}
			return unconfirmed()
		}
		if err := waitForAccountLogin(cancelAt, client, login.LoginID); err != nil {
			if errors.Is(err, errAccountLoginFailed) {
				return AccountSessionSwitchResult{}, err
			}
			return cancelAtDeadline()
		}
		return AccountSessionSwitchResult{Switched: true}, nil
	}

	var parsed rawAccountSessionListResponse
	if json.Unmarshal(rawBytes, &parsed) != nil {
		return unconfirmed()
	}
	decoded, err := prepareAccountTargets(decodeAccountSessionList(parsed))
	if err != nil {
		return unconfirmed()
	}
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
	if !confirmed {
		return unconfirmed()
	}
	return AccountSessionSwitchResult{
		Switched:                   true,
		LoginRequired:              false,
		ActiveSessionID:            decoded.ActiveSessionID,
		SelectedWorkspaceAccountID: selectedID,
		Sessions:                   decoded.Sessions,
	}, nil
}

func launchAccountBrowser(ctx context.Context, open func(context.Context, string) error, authURL string) error {
	ctx, cancel := context.WithTimeout(ctx, accountBrowserLaunchTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := open(ctx, authURL); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}

func waitForAccountLogin(deadline time.Time, client *appServerRPCClient, loginID string) error {
	_ = client.connection.SetReadDeadline(deadline)
	_ = client.connection.SetWriteDeadline(deadline)
	for {
		_, data, err := client.connection.ReadMessage()
		if err != nil {
			// Losing the transport does not establish a terminal login result.
			return err
		}
		var message appServerWireMessage
		if json.Unmarshal(data, &message) != nil || message.Method == "" {
			continue
		}
		if len(message.ID) > 0 && string(message.ID) != "null" {
			client.rejectServerRequest(message.ID)
			continue
		}
		if message.Method != "account/login/completed" {
			continue
		}
		var event struct {
			LoginID string `json:"loginId"`
			Success *bool  `json:"success"`
		}
		if json.Unmarshal(message.Params, &event) == nil && event.LoginID == loginID && event.Success != nil {
			if *event.Success {
				return nil
			}
			return errAccountLoginFailed
		}
	}
}

func flattenAccountWorkspaceChoices(result AccountSessionListResult) []accountWorkspaceChoice {
	choices := make([]accountWorkspaceChoice, 0)
	suffixes := map[string]int{}
	for _, s := range result.Sessions {
		for _, ws := range s.Workspaces {
			suffixes[accountIDSuffix(ws.AccountID)]++
		}
	}
	for _, s := range result.Sessions {
		for _, ws := range s.Workspaces {
			identifier := accountIDSuffix(ws.AccountID)
			if identifier == "" || suffixes[identifier] > 1 {
				identifier = fmt.Sprintf("工作區 / Workspace %d", len(choices)+1)
			}
			choices = append(choices, accountWorkspaceChoice{
				Identifier:  identifier,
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

func accountIDSuffix(id string) string {
	if len(id) > 12 {
		return id[len(id)-12:]
	}
	return ""
}
func accountTrustedKind(kind string) string {
	if kind == "personal" || kind == "workspace" {
		return kind
	}
	return "unknown"
}
func accountIdentity(choice accountWorkspaceChoice) string {
	for _, v := range []string{choice.Email, choice.DisplayName} {
		if v = safeAccountLabel(v); v != "" {
			return v
		}
	}
	return "未命名 / Unnamed"
}
func accountTargetLabel(choice accountWorkspaceChoice) string {
	id := choice.Identifier
	if id == "" {
		id = accountIDSuffix(choice.AccountID)
	}
	name := safeAccountLabel(choice.Name)
	if name == "" {
		name = "未命名 / Unnamed"
	}
	return fmt.Sprintf("帳號 / Account: \"%s\"\n工作區 / Workspace: \"%s\"\n類型 / Type: %s\nID: %s", accountIdentity(choice), name, accountTrustedKind(choice.Kind), id)
}
func formatWorkspaceLabel(choice accountWorkspaceChoice) string {
	return strings.NewReplacer("\n", " | ", "&", "&&").Replace(accountTargetLabel(choice))
}
func validAccountID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
func prepareAccountTargets(result AccountSessionListResult) (AccountSessionListResult, error) {
	labels := map[string]bool{}
	pairs := map[[2]string]bool{}
	identifiers := map[[2]string]string{}
	for _, c := range flattenAccountWorkspaceChoices(result) {
		if !validAccountID(c.SessionID) || !validAccountID(c.AccountID) {
			return AccountSessionListResult{}, accountSwitchError("目標 ID 無效，未切換", "Invalid target ID; not switched")
		}
		label := accountTargetLabel(c)
		pair := [2]string{c.SessionID, c.AccountID}
		if labels[label] || pairs[pair] {
			return AccountSessionListResult{}, accountSwitchError("目標無法區分，未切換", "Targets are indistinguishable; not switched")
		}
		labels[label], pairs[pair], identifiers[pair] = true, true, c.Identifier
	}
	for i := range result.Sessions {
		for j := range result.Sessions[i].Workspaces {
			ws := &result.Sessions[i].Workspaces[j]
			ws.Identifier = identifiers[[2]string{result.Sessions[i].SessionID, ws.AccountID}]
		}
	}
	return result, nil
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
	value = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || r == 0x3164 || r == 0x115f || r == 0x1160 || r == 0xffa0 || r == 0x2800 {
			return -1
		}
		return r
	}, value)
	value = strings.Join(strings.Fields(value), " ")
	out := []rune{}
	for _, r := range value {
		token := []rune{r}
		switch {
		case r == '"' || r == '＂':
			token = []rune{'\\', '"'}
		case r == '\'' || r == '＇' || r == '‘' || r == '’':
			token = []rune{'\\', '\''}
		case unicode.Is(unicode.Pi, r) || unicode.Is(unicode.Pf, r) || strings.ContainsRune("「」『』", r):
			token = []rune{'\\', '"'}
		case r == '\\':
			token = []rune{'\\', '\\'}
		}
		if len(out)+len(token) > 64 {
			break
		}
		out = append(out, token...)
	}
	return strings.TrimSpace(string(out))
}

func publicAccountKind(kind string) string {
	switch kind {
	case "personal", "workspace":
		return kind
	default:
		return ""
	}
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// Official CancelLoginAccountParams uses camelCase loginId; status is canceled
// or notFound. Never include server errors, IDs or URLs in the returned error.
var errAccountLoginCancelled = accountSwitchError("已取消登入，請在 Codex 確認結果", "Login cancelled; check in Codex")

func cancelAbandonedAccountLogin(ctx context.Context, client *appServerRPCClient, loginID string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, accountLoginCancelTimeout)
	defer cancel()
	var response struct {
		Status string `json:"status"`
	}
	err := client.Call(ctx, "account/login/cancel", map[string]any{"loginId": loginID}, &response)
	return response.Status, err
}
