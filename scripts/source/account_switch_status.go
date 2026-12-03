package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

type accountSwitchStatus struct {
	Outcome   string     `json:"outcome"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	Deadline  *time.Time `json:"deadline,omitempty"`
}

func (m *managementService) accountSwitchStatusPath() string {
	return accountSwitchStatusPath(m.dataDir)
}

func accountSwitchStatusPath(dataDir string) string {
	return filepath.Join(dataDir, "account-switch-status.json")
}

func (m *managementService) readAccountSwitchStatus() accountSwitchStatus {
	data, err := os.ReadFile(m.accountSwitchStatusPath())
	if os.IsNotExist(err) {
		return accountSwitchStatus{Outcome: "none"}
	}
	var status accountSwitchStatus
	if err == nil && json.Unmarshal(data, &status) == nil && status.UpdatedAt != nil {
		switch status.Outcome {
		case "unknown":
			deadline := status.UpdatedAt.Add(accountSwitchRPCTimeout)
			if status.Deadline != nil {
				deadline = *status.Deadline
			}
			status.Deadline = &deadline
			if !time.Now().Before(deadline) {
				status.Outcome = "unknown_historical"
			}
			return status
		case "switched", "login_required", "login_cancelled", "login_failed", "login_timed_out", "not_sent":
			return status
		}
	}
	return accountSwitchStatus{Outcome: "unavailable"}
}

func (status accountSwitchStatus) label(language string) string {
	switch status.Outcome {
	case "unknown_historical":
		return text(language, "先前的切換結果未確認", "Previous switch outcome was unconfirmed")
	case "login_failed":
		return text(language, "登入失敗，請在 Codex 確認結果", "Sign-in failed; check the result in Codex")
	case "login_timed_out":
		return text(language, "等待登入逾時，請在 Codex 確認結果", "Timed out waiting for sign-in; check the result in Codex")
	case "unknown":
		return text(language, "???????Codex ????????", "Switch outcome unknown; Codex may still be waiting for sign-in")
	case "switched":
		return text(language, "??? Codex ??????", "Codex account or workspace switched")
	case "login_required":
		return text(language, "??????????? Codex ????", "Sign-in handed to browser; check the result in Codex")
	case "login_cancelled":
		return text(language, "???????? Codex ????", "Sign-in cancelled; check the result in Codex")
	case "not_sent":
		return text(language, "???????", "Switch request was not sent")
	case "unavailable":
		return text(language, "??????????", "Last switch outcome unavailable")
	default:
		return text(language, "?????", "No switch recorded")
	}
}
