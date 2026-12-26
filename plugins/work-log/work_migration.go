package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type storagePreview struct {
	Format    string `json:"format"`
	Revision  string `json:"revision"`
	Bytes     int64  `json:"bytes"`
	Items     int    `json:"items"`
	Messages  int    `json:"messages"`
	Linked    int    `json:"linked"`
	Decisions int    `json:"decisions"`
	Replies   int    `json:"replies"`
	Backup    string `json:"backup,omitempty"`
}

// Refuse a lossy conversion. A newer file with fields unknown to this build
// remains intact and can still be backed up as-is by the JSON path.
func decodeSnapshot(body []byte) (workItemsFile, error) {
	var f workItemsFile
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if !json.Valid(body) || decoder.Decode(&f) != nil || f.SchemaVersion != workItemsSchemaVersion {
		return f, errors.New("工作项快照格式无法完整识别，已停止转换")
	}
	migrateWorkItemsFile(&f)
	for id := range f.Feedback.Origins {
		if _, ok := f.Feedback.Messages[id]; !ok {
			return f, errors.New("有来源找不到对应消息，已停止转换")
		}
	}
	for id := range f.Feedback.Replies {
		if _, ok := f.Feedback.Messages[id]; !ok {
			return f, errors.New("有回复找不到对应消息，已停止转换")
		}
	}
	for id := range f.Feedback.Archived {
		if _, ok := f.Feedback.Messages[id]; !ok {
			return f, errors.New("有归档标记找不到对应消息，已停止转换")
		}
	}
	for id := range f.Feedback.Triage {
		if _, ok := f.Feedback.Messages[id]; !ok {
			return f, errors.New("有处置找不到对应消息，已停止转换")
		}
	}
	linked := map[string]string{}
	for _, item := range f.Items {
		for _, id := range item.FeedbackIDs {
			if _, ok := f.Feedback.Messages[id]; !ok {
				return f, errors.New("任务来源不完整，已停止转换")
			}
			if prior, ok := linked[id]; ok && prior != item.ID {
				return f, errors.New("一条来源关联了多项任务，已停止转换")
			}
			linked[id] = item.ID
		}
	}
	return f, nil
}

func snapshotBytes(file workItemsFile) ([]byte, error) {
	body, err := json.Marshal(file)
	if err != nil {
		return nil, err
	}
	return append(body, '\n'), nil
}

func storePreview(root string, file workItemsFile, body []byte) storagePreview {
	format := "json"
	if file.database != "" {
		format = "sqlite"
	}
	return storagePreview{Format: format, Revision: fmt.Sprintf("%x", sha256.Sum256(body)), Bytes: workStorageSize(root, file),
		Items: len(file.Items), Messages: len(file.Feedback.Messages), Linked: len(feedbackLinks(file.Items)),
		Decisions: len(file.Feedback.Triage), Replies: len(file.Feedback.Replies)}
}

func inspectWorkStorage(root string) (storagePreview, error) {
	file, err := readWorkItems(root)
	if err != nil {
		return storagePreview{}, err
	}
	body, err := snapshotBytes(file)
	if err != nil {
		return storagePreview{}, err
	}
	return storePreview(root, file, body), nil
}

// Unlike the normal JSON writer, never fall back to non-atomic truncation
// during a format switch. The old file stays authoritative until rename.
func switchWorkFile(root string, body []byte) error {
	tmp, err := os.CreateTemp(root, ".work-switch-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(body); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return renameWithRetry(tmp.Name(), workItemsPath(root))
}

func checkSnapshotBackup(path string, want []byte) error {
	r, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, entry := range r.File {
		if entry.Name != "work-items.json" {
			continue
		}
		body, err := readWorkEntry(entry)
		if err != nil {
			return err
		}
		file, err := decodeSnapshot(body)
		if err != nil {
			return err
		}
		got, err := snapshotBytes(file)
		if err != nil || !bytes.Equal(got, want) {
			return errors.New("安全备份与当前数据不一致")
		}
		return nil
	}
	return errors.New("安全备份缺少工作项文件")
}

func readWorkEntry(entry *zip.File) ([]byte, error) {
	src, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer src.Close()
	return io.ReadAll(src)
}

func switchWorkStorage(root string, in feedbackInput) (storagePreview, error) {
	var zero storagePreview
	if !in.Confirmed || (in.Operation != "migrate" && in.Operation != "rollback") {
		return zero, errors.New("请先核对存储预览并确认转换")
	}
	unlock, err := lockRoot(root)
	if err != nil {
		return zero, err
	}
	defer unlock()
	file, err := readWorkItems(root)
	if err != nil {
		return zero, err
	}
	payload, err := snapshotBytes(file)
	if err != nil {
		return zero, err
	}
	before := storePreview(root, file, payload)
	if (file.database == "") != (in.Operation == "migrate") || in.Revision != before.Revision {
		return zero, errors.New("数据或存储格式已变化，请重新预览")
	}
	if before.Bytes == 0 {
		return zero, errors.New("尚无工作项文件，无需迁移")
	}
	backup, _, _, err := writeBackupArchive(root)
	if err != nil {
		return zero, fmt.Errorf("安全备份失败: %w", err)
	}
	if err = checkSnapshotBackup(backup, payload); err != nil {
		return zero, err
	}
	if in.Operation == "migrate" {
		if err = importWorkDatabase(root, file, payload); err != nil {
			return zero, err
		}
	} else {
		if err = switchWorkFile(root, payload); err != nil {
			return zero, err
		}
		// Only this plugin's generated database can be retired, after the
		// verified ZIP and the new JSON have both been made durable.
		if err = os.Remove(filepath.Join(root, file.database)); err != nil && !os.IsNotExist(err) {
			return zero, errors.New("已退回 JSON，原独立库仍被占用，已保留原文件")
		}
	}
	result, err := inspectWorkStorage(root)
	if err != nil {
		return zero, err
	}
	if result.Revision != before.Revision {
		return zero, fmt.Errorf("转换后校验失败，安全备份位于 %s", backup)
	}
	result.Backup = backup
	return result, nil
}

func importWorkDatabase(root string, file workItemsFile, want []byte) error {
	tmp, err := os.CreateTemp(root, "work-items-*.sqlite")
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			os.Remove(tmp.Name())
		}
	}()
	if err = tmp.Close(); err != nil {
		return err
	}
	file.database = filepath.Base(tmp.Name())
	db, err := openWorkDB(root, file.database, true)
	if err != nil {
		return err
	}
	if err = db.Close(); err != nil {
		return err
	}
	if err = saveDatabase(root, file, true); err != nil {
		return err
	}
	roundTrip, err := readDatabase(root, file.database, workSelection{all: true})
	if err != nil {
		return err
	}
	got, err := snapshotBytes(roundTrip)
	if err != nil || !bytes.Equal(got, want) {
		return errors.New("迁移后逐项核对未通过，仍使用原 JSON")
	}
	marker, err := json.Marshal([]string{databaseVersion, file.database})
	if err != nil {
		return err
	}
	if err = switchWorkFile(root, marker); err != nil {
		return err
	}
	committed = true
	return nil
}

// ZIPs always contain a portable JSON snapshot. Never back up an activation
// selector by itself and never accept SQLite files from imported ZIPs.
func writePortableWorkEntry(zw *zip.Writer, root string) (bool, error) {
	data, err := os.ReadFile(workItemsPath(root))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	name, err := databaseMarker(data)
	if err != nil {
		return false, err
	}
	if name != "" {
		file, err := readDatabase(root, name, workSelection{all: true})
		if err != nil {
			return false, err
		}
		data, err = snapshotBytes(file)
		if err != nil {
			return false, err
		}
	}
	entry, err := zw.Create("work-items.json")
	if err != nil {
		return false, err
	}
	_, err = entry.Write(data)
	return err == nil, err
}

func missingWorkDatabase(root string) bool {
	body, err := os.ReadFile(workItemsPath(root))
	if err != nil {
		return false
	}
	name, err := databaseMarker(body)
	if err != nil || name == "" {
		return false
	}
	_, err = os.Lstat(filepath.Join(root, name))
	return os.IsNotExist(err)
}

func prepareWorkRestore(root string, files []*zip.File) (func() error, error) {
	var restore func() error
	for _, entry := range files {
		rel := filepath.ToSlash(entry.Name)
		if entry.FileInfo().IsDir() || !strings.EqualFold(rel, "work-items.json") {
			continue
		}
		if restore != nil {
			return nil, errors.New("备份中工作项文件重复")
		}
		data, err := readWorkEntry(entry)
		if err != nil {
			return nil, err
		}
		file, err := decodeSnapshot(data)
		if err != nil {
			return nil, err
		}
		if missingWorkDatabase(root) {
			snapshot, err := snapshotBytes(file)
			if err != nil {
				return nil, err
			}
			restore = func() error { return importWorkDatabase(root, file, snapshot) }
			continue
		}
		current, err := readSelected(root, workSelection{})
		if err != nil {
			return nil, err
		}
		if current.database != "" {
			file.database = current.database
			restore = func() error { return saveDatabase(root, file, true) }
		} else {
			restore = func() error { return switchWorkFile(root, data) }
		}
	}
	return restore, nil
}
