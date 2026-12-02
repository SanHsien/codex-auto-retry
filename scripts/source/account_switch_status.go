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
}

func (m *managementService) accountSwitchStatusPath() string {
	return filepath.Join(m.dataDir, "account-switch-status.json")
}

func (m *managementService) saveAccountSwitchStatus(outcome string) error {
	now := time.Now().UTC()
	return writeJSONAtomic(m.accountSwitchStatusPath(), accountSwitchStatus{Outcome: outcome, UpdatedAt: &now})
}

func (m *managementService) readAccountSwitchStatus() accountSwitchStatus {
	data, err := os.ReadFile(m.accountSwitchStatusPath())
	if os.IsNotExist(err) {
		return accountSwitchStatus{Outcome: "none"}
	}
	var status accountSwitchStatus
	if err == nil && json.Unmarshal(data, &status) == nil && status.UpdatedAt != nil {
		switch status.Outcome {
		case "unknown", "switched", "login_required", "login_cancelled", "not_sent":
			return status
		}
	}
	return accountSwitchStatus{Outcome: "unavailable"}
}

func (status accountSwitchStatus) label(language string) string {
	switch status.Outcome {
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
