package main

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"time"
)

type accountSwitchStatus struct {
	Outcome   string     `json:"outcome"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	Deadline  *time.Time `json:"deadline,omitempty"`
	Reason    string     `json:"reason,omitempty"`
}

const accountSwitchStatusCorrupt = "switch_status_corrupt"

func (m *managementService) accountSwitchStatusPath() string {
	return accountSwitchStatusPath(m.dataDir)
}

func accountSwitchStatusPath(dataDir string) string {
	return filepath.Join(dataDir, "account-switch-status.json")
}

func (m *managementService) readAccountSwitchStatus() accountSwitchStatus {
	status, _, _ := loadAccountSwitchStatus(m.accountSwitchStatusPath())
	if status.Outcome == "unknown" {
		if status.Deadline == nil && status.UpdatedAt != nil {
			deadline := status.UpdatedAt.Add(accountSwitchRPCTimeout)
			status.Deadline = &deadline
		}
		if status.Deadline != nil && !time.Now().Before(*status.Deadline) {
			status.Outcome = "unknown_historical"
		}
	}
	return status
}

// An error identifies a record that needs quarantine. The returned fallback
// can still enforce a complete deadline that precedes the damaged JSON.
func loadAccountSwitchStatus(path string) (accountSwitchStatus, []byte, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return accountSwitchStatus{Outcome: "none"}, nil, nil
	}
	if err != nil {
		return recoverAccountSwitchStatus(nil), nil, err
	}
	var status accountSwitchStatus
	if err := json.Unmarshal(data, &status); err != nil {
		return recoverAccountSwitchStatus(data), data, err
	}
	if status.Reason == accountSwitchStatusCorrupt &&
		(status.Outcome == "none" || (status.Outcome == "unknown" && status.Deadline != nil)) {
		return status, nil, nil
	}
	if status.UpdatedAt != nil && !status.UpdatedAt.IsZero() {
		switch status.Outcome {
		case "unknown":
			return status, nil, nil
		case "switched", "login_required", "login_cancelled", "login_failed", "login_timed_out", "not_sent":
			return status, nil, nil
		}
	}
	return recoverAccountSwitchStatus(data), data, accountSwitchError("切換狀態格式錯誤", "Invalid switch status")
}

func recoverAccountSwitchStatus(data []byte) accountSwitchStatus {
	status := accountSwitchStatus{Outcome: "none", Reason: accountSwitchStatusCorrupt}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if first, err := decoder.Token(); err != nil || first != json.Delim('{') {
		return status
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			break
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			break
		}
		var timestamp time.Time
		if json.Unmarshal(value, &timestamp) != nil || timestamp.IsZero() {
			continue
		}
		switch key {
		case "deadline":
			status.Outcome, status.Deadline = "unknown", &timestamp
		case "updated_at":
			status.UpdatedAt = &timestamp
		}
	}
	return status
}

// Keep the original bytes before atomically replacing the active file, so a
// crash during recovery cannot erase a still-enforceable deadline.
func quarantineAccountSwitchStatus(path string, data []byte, status accountSwitchStatus) error {
	archive, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".corrupt-*")
	if err != nil {
		return err
	}
	defer archive.Close()
	if data == nil {
		// The original could not be opened to copy it. Rename it if Windows
		// permits that, even though there is no deadline to carry forward.
		if err := archive.Close(); err != nil {
			return err
		}
		if err := replaceJSONFile(path, archive.Name()); err != nil {
			_ = os.Remove(archive.Name())
			return err
		}
	} else {
		if _, err := archive.Write(data); err != nil {
			return err
		}
		if err := archive.Sync(); err != nil {
			return err
		}
	}
	return writeJSONAtomic(path, status)
}

func logAccountSwitchStatusRecovery(dataDir string, err error) {
	message := "account switch status corrupt or unreadable; original preserved"
	if err != nil {
		message = "account switch status corrupt or unreadable; quarantine or status write failed"
	}
	logger, logErr := newSafeLogger(filepath.Join(dataDir, "logs", "account-switch.log"))
	if logErr != nil {
		log.Print(message)
		return
	}
	defer logger.Close()
	logger.Printf("%s", message)
}

func (status accountSwitchStatus) label(language string) string {
	label := status.outcomeLabel(language)
	if status.Reason == accountSwitchStatusCorrupt {
		label += " · " + text(language, "切換狀態檔損毀或無法讀取", "Switch status file is corrupt or unreadable")
	}
	return label
}

func (status accountSwitchStatus) outcomeLabel(language string) string {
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
