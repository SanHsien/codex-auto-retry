package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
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

const (
	accountSwitchStatusCorrupt       = "switch_status_corrupt"
	accountSwitchStatusUnknownReason = "switch_status_unknown_reason"
)

type accountSwitchRecoveryMetadata struct {
	Size       *int64     `json:"size,omitempty"`
	ModifiedAt *time.Time `json:"modified_at,omitempty"`
	SHA256     string     `json:"sha256,omitempty"`
}

func (m *managementService) accountSwitchStatusPath() string {
	return accountSwitchStatusPath(m.dataDir)
}

func accountSwitchStatusPath(dataDir string) string {
	return filepath.Join(dataDir, "account-switch-status.json")
}

func (m *managementService) readAccountSwitchStatus() accountSwitchStatus {
	status, _, _ := loadAccountSwitchStatus(m.accountSwitchStatusPath())
	if status.Outcome == "unknown" && status.Deadline != nil && !time.Now().Before(*status.Deadline) {
		status.Outcome = "unknown_historical"
	}
	return status
}

// An error identifies a record that needs quarantine. The returned fallback
// retains the original deadline or derives one from the available timestamps.
func loadAccountSwitchStatus(path string) (accountSwitchStatus, accountSwitchRecoveryMetadata, error) {
	var metadata accountSwitchRecoveryMetadata
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return accountSwitchStatus{Outcome: "none"}, metadata, nil
	}
	if err != nil {
		info, _ := os.Stat(path)
		return corruptAccountSwitchStatus(nil, info, err)
	}
	defer file.Close()
	info, _ := file.Stat()
	data, err := io.ReadAll(file)
	if err != nil {
		return corruptAccountSwitchStatus(nil, info, err)
	}

	var status accountSwitchStatus
	if err := json.Unmarshal(data, &status); err != nil {
		return corruptAccountSwitchStatus(data, info, err)
	}
	switch status.Reason {
	case "", accountSwitchStatusCorrupt, accountSwitchStatusUnknownReason:
	default:
		status.Reason = accountSwitchStatusUnknownReason
	}
	if status.Reason == accountSwitchStatusCorrupt && status.Outcome == "unknown" &&
		status.Deadline != nil && !status.Deadline.IsZero() {
		return status, metadata, nil
	}
	if status.UpdatedAt != nil && !status.UpdatedAt.IsZero() {
		switch status.Outcome {
		case "unknown":
			if status.Deadline == nil || status.Deadline.IsZero() {
				deadline := status.UpdatedAt.Add(accountSwitchRPCTimeout)
				status.Deadline = &deadline
			}
			return status, metadata, nil
		case "switched", "login_required", "login_cancelled", "login_failed", "login_timed_out", "not_sent":
			return status, metadata, nil
		}
	}
	return corruptAccountSwitchStatus(data, info, fmt.Errorf("invalid switch status"))
}

func corruptAccountSwitchStatus(data []byte, info os.FileInfo, err error) (accountSwitchStatus, accountSwitchRecoveryMetadata, error) {
	var metadata accountSwitchRecoveryMetadata
	if info != nil {
		size, modifiedAt := info.Size(), info.ModTime().UTC()
		metadata.Size, metadata.ModifiedAt = &size, &modifiedAt
	}
	if data != nil {
		metadata.SHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	return recoverAccountSwitchStatus(data, metadata.ModifiedAt), metadata, err
}

func recoverAccountSwitchStatus(data []byte, modifiedAt *time.Time) accountSwitchStatus {
	status := accountSwitchStatus{Outcome: "unknown", Reason: accountSwitchStatusCorrupt}
	readAccountSwitchTimestamps(data, &status)
	if status.Deadline == nil {
		reference := status.UpdatedAt
		if reference == nil {
			reference = modifiedAt
		}
		if reference != nil && !reference.IsZero() {
			deadline := reference.Add(accountSwitchRPCTimeout)
			status.Deadline = &deadline
		}
	}
	return status
}

func readAccountSwitchTimestamps(data []byte, status *accountSwitchStatus) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if first, err := decoder.Token(); err != nil || first != json.Delim('{') {
		return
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
			status.Deadline = &timestamp
		case "updated_at":
			status.UpdatedAt = &timestamp
		}
	}
}

// Save only the recovery metadata, then atomically replace the active record.
func quarantineAccountSwitchStatus(path string, metadata accountSwitchRecoveryMetadata, status accountSwitchStatus) error {
	archive, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".corrupt-*")
	if err != nil {
		return err
	}
	err = json.NewEncoder(archive).Encode(metadata)
	if err == nil {
		err = archive.Sync()
	}
	closeErr := archive.Close()
	if err != nil || closeErr != nil {
		_ = os.Remove(archive.Name())
		if err != nil {
			return err
		}
		return closeErr
	}
	return writeJSONAtomic(path, status)
}

func logAccountSwitchStatusRecovery(dataDir string, err error) {
	message := "account switch status corrupt or unreadable; recovery metadata saved"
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
