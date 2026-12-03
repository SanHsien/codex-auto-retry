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
	"sync"
	"time"
)

var accountSwitchMemoryDeadlines sync.Map // status path -> *accountSwitchDeadlineHistory

type accountSwitchStatus struct {
	Outcome   string     `json:"outcome"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	Deadline  *time.Time `json:"deadline,omitempty"`
	Reason    string     `json:"reason,omitempty"`
}

const (
	accountSwitchStatusCorrupt       = "switch_status_corrupt"
	accountSwitchStatusUnreadable    = "switch_status_unreadable"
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

func writeAccountSwitchStatus(path string, status accountSwitchStatus) error {
	if err := writeJSONAtomic(path, status); err != nil {
		return err
	}
	accountSwitchMemoryDeadlines.Delete(path)
	return nil
}

func (m *managementService) readAccountSwitchStatus() accountSwitchStatus {
	status, _, _ := loadAccountSwitchStatus(m.accountSwitchStatusPath())
	if status.Outcome == "unknown" && status.Deadline != nil && !time.Now().Before(*status.Deadline) {
		status.Outcome = "unknown_historical"
	}
	return status
}

// Only a fully read damaged record can be quarantined. Keep any saved deadline.
func loadAccountSwitchStatus(path string) (accountSwitchStatus, accountSwitchRecoveryMetadata, error) {
	var metadata accountSwitchRecoveryMetadata
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return accountSwitchStatus{Outcome: "none"}, metadata, nil
	}
	if err != nil {
		return accountSwitchStatus{Outcome: "unknown", Reason: accountSwitchStatusUnreadable}, metadata, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return accountSwitchStatus{Outcome: "unknown", Reason: accountSwitchStatusUnreadable}, metadata, err
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return accountSwitchStatus{Outcome: "unknown", Reason: accountSwitchStatusUnreadable}, metadata, err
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
		accountSwitchMemoryDeadlines.Delete(path)
		return status, metadata, nil
	}
	if status.UpdatedAt != nil && !status.UpdatedAt.IsZero() {
		switch status.Outcome {
		case "unknown":
			if status.Deadline == nil || status.Deadline.IsZero() {
				deadline := status.UpdatedAt.Add(accountSwitchRPCTimeout)
				status.Deadline = &deadline
			}
			accountSwitchMemoryDeadlines.Delete(path)
			return status, metadata, nil
		case "switched", "login_required", "login_cancelled", "login_failed", "login_timed_out", "not_sent":
			accountSwitchMemoryDeadlines.Delete(path)
			return status, metadata, nil
		}
	}
	return corruptAccountSwitchStatus(data, info, fmt.Errorf("invalid switch status"))
}

func corruptAccountSwitchStatus(data []byte, info os.FileInfo, err error) (accountSwitchStatus, accountSwitchRecoveryMetadata, error) {
	size, modifiedAt := info.Size(), info.ModTime().UTC()
	metadata := accountSwitchRecoveryMetadata{
		Size:       &size,
		ModifiedAt: &modifiedAt,
		SHA256:     fmt.Sprintf("%x", sha256.Sum256(data)),
	}
	status := accountSwitchStatus{Outcome: "unknown", Reason: accountSwitchStatusCorrupt}
	readAccountSwitchTimestamps(data, &status)
	return status, metadata, err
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

// Save only recovery metadata. Repair the active status even if this fails.
func archiveAccountSwitchStatus(path string, metadata accountSwitchRecoveryMetadata) error {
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
	return nil
}

func logAccountSwitchStatusRecovery(dataDir string, archiveErr, writeErr error) {
	message := "account switch status corrupt; recovery metadata saved"
	switch {
	case writeErr != nil:
		message = "account switch status corrupt; status write failed, deadline retained in memory"
	case archiveErr != nil:
		message = "account switch status corrupt; status repaired, recovery metadata write failed"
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
	if status.Reason == accountSwitchStatusUnreadable {
		return text(language, "無法讀取切換狀態檔，派送已暫停", "Dispatch blocked: switch status file is unreadable")
	}
	label := status.outcomeLabel(language)
	if status.Reason == accountSwitchStatusCorrupt {
		label += " · " + text(language, "切換狀態檔損毀", "Switch status file is corrupt")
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
		return text(language, "切換結果未知，Codex 可能仍在等待登入", "Switch outcome unknown; Codex may still be waiting for sign-in")
	case "switched":
		return text(language, "已切換 Codex 帳號／工作區", "Codex account or workspace switched")
	case "login_required":
		return text(language, "已交由瀏覽器登入，請在 Codex 確認結果", "Sign-in handed to browser; check the result in Codex")
	case "login_cancelled":
		return text(language, "已取消登入，請在 Codex 確認結果", "Sign-in cancelled; check the result in Codex")
	case "not_sent":
		return text(language, "切換請求未送出", "Switch request was not sent")
	case "unavailable":
		return text(language, "無法讀取上次切換結果", "Last switch outcome unavailable")
	default:
		return text(language, "尚無切換紀錄", "No switch recorded")
	}
}
