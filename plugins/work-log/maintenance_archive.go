package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ---------- 整库备份 / 一键恢复 ----------

// backupIncludeRoots 是备份纳入的目录（相对日志根）；单文件见 backupIncludeFiles。
var backupIncludeRoots = []string{"logs", "reports", "config", "plans"}

var backupIncludeFiles = []string{"work-items.json", "workspace-business.json"}

func archiveBackupCap(in input) (any, error) {
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return nil, err
	}
	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	path, files, size, err := writeBackupArchive(root)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"log_root": root,
		"path":     path,
		"files":    files,
		"bytes":    size,
	}, nil
}

// writeBackupArchive 把日志库打包为 zip（含 manifest.json 清单），返回包路径、文件数、字节数。
func writeBackupArchive(root string) (string, int, int, error) {
	return backupAvailableData(root, false)
}

func backupAvailableData(root string, missingStore bool) (string, int, int, error) {
	dir := filepath.Join(root, "backups")
	if missingStore {
		// Do not offer the partial safety copy as the next full restore.
		dir = filepath.Join(dir, "recovery")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, 0, errors.New("备份目录创建失败")
	}
	full := uniqueBackupPath(dir)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	manifest := map[string]any{
		"schema_version": "work-log-backup.v1",
		"created_at":     time.Now().Format(time.RFC3339),
		"app":            "com.himind.work-log",
	}
	if missingStore {
		manifest["missing_work_items"] = true
	}
	if body, err := json.MarshalIndent(manifest, "", "  "); err == nil {
		if w, err := zw.Create("manifest.json"); err == nil {
			_, _ = w.Write(body)
		}
	}

	files := 0
	for _, rel := range backupIncludeFiles {
		if rel == "work-items.json" {
			if missingStore {
				continue
			}
			added, err := writePortableWorkEntry(zw, root)
			if err != nil {
				return "", 0, 0, err
			}
			if added {
				files++
			}
			continue
		}
		target := filepath.Join(root, rel)
		info, err := os.Stat(target)
		if errors.Is(err, os.ErrNotExist) {
			if rel == "workspace-business.json" {
				w, createErr := zw.Create(rel)
				if createErr != nil {
					return "", 0, 0, createErr
				}
				if encodeErr := json.NewEncoder(w).Encode(workspaceBusiness{SchemaVersion: workspaceBusinessSchemaVersion, Projects: map[string]projectWork{}}); encodeErr != nil {
					return "", 0, 0, encodeErr
				}
				files++
			}
			continue
		}
		if err != nil || info.IsDir() {
			return "", 0, 0, fmt.Errorf("备份读取失败：%s", rel)
		}
		if err := addFileToZip(zw, root, target); err != nil {
			return "", 0, 0, fmt.Errorf("备份读取失败：%s：%w", rel, err)
		}
		files++
	}
	for _, rel := range backupIncludeRoots {
		base := filepath.Join(root, rel)
		info, err := os.Stat(base)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.IsDir() {
			return "", 0, 0, fmt.Errorf("备份目录读取失败：%s", rel)
		}
		if err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			name := strings.ToLower(d.Name())
			if strings.HasSuffix(name, ".bak") || strings.HasSuffix(name, ".tmp") {
				return nil
			}
			if err := addFileToZip(zw, root, path); err != nil {
				return err
			}
			files++
			return nil
		}); err != nil {
			return "", 0, 0, fmt.Errorf("备份目录读取失败：%s：%w", rel, err)
		}
	}
	if err := zw.Close(); err != nil {
		return "", 0, 0, errors.New("备份打包失败")
	}
	if err := os.WriteFile(full, buf.Bytes(), 0o644); err != nil {
		return "", 0, 0, errors.New("备份写入失败")
	}
	return full, files, buf.Len(), nil
}

// uniqueBackupPath 生成一个不与现有备份冲突的路径：同一秒内多次备份时追加序号，
// 避免「恢复前的安全备份」覆盖掉用户正要恢复的那一份。
func uniqueBackupPath(dir string) string {
	base := "work-log-backup-" + time.Now().Format("20060102-150405")
	full := filepath.Join(dir, base+".zip")
	for i := 2; ; i++ {
		if _, err := os.Stat(full); errors.Is(err, os.ErrNotExist) {
			return full
		}
		full = filepath.Join(dir, fmt.Sprintf("%s-%d.zip", base, i))
	}
}

func addFileToZip(zw *zip.Writer, root, path string) error {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	w, err := zw.Create(filepath.ToSlash(rel))
	if err != nil {
		return err
	}
	_, err = w.Write(body)
	return err
}

func archiveRestoreCap(in input) (any, error) {
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return nil, err
	}
	target := strings.TrimSpace(in.BackupPath)
	if target == "" {
		latest, err := latestBackup(root)
		if err != nil {
			return nil, err
		}
		target = latest
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return nil, errors.New("备份路径无效")
	}
	if info, err := os.Stat(abs); err != nil || info.IsDir() {
		return nil, errors.New("找不到备份文件：" + abs)
	}

	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	reader, err := zip.OpenReader(abs)
	if err != nil {
		return nil, errors.New("备份不是合法的 zip 包")
	}
	defer reader.Close()
	business, err := readWorkspaceBusiness(root)
	if err != nil {
		return nil, err
	}
	hasBusiness := false
	for _, file := range reader.File {
		if !file.FileInfo().IsDir() && strings.EqualFold(filepath.ToSlash(file.Name), "workspace-business.json") {
			hasBusiness = true
			break
		}
	}
	if business != nil && !hasBusiness {
		return nil, errors.New("备份不含工作状态文件，请选择完整备份")
	}
	restoreWork, err := prepareWorkRestore(root, reader.File)
	if err != nil {
		return nil, err
	}
	// 恢复前先留一份当前状态的安全备份，避免误恢复无法回退。
	safety, _, _, err := backupAvailableData(root, restoreWork != nil && missingWorkDatabase(root))
	if err != nil {
		return nil, errors.New("恢复前自动备份失败：" + err.Error())
	}

	restored := 0
	for _, f := range reader.File {
		rel := filepath.ToSlash(f.Name)
		if f.FileInfo().IsDir() || !isRestorablePath(rel) || strings.EqualFold(rel, "work-items.json") {
			continue
		}
		clean := filepath.Clean(filepath.FromSlash(rel))
		if filepath.ToSlash(clean) != rel || filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
			continue // 防 zip-slip
		}
		dest := filepath.Join(root, clean)
		if !strings.HasPrefix(dest, root) {
			continue
		}
		body, err := readWorkEntry(f)
		if err != nil {
			return nil, fmt.Errorf("备份条目 %s 读取失败，安全备份位于 %s: %w", rel, safety, err)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return nil, errors.New("恢复失败：无法创建目录")
		}
		if err := os.WriteFile(dest, body, 0o644); err != nil {
			return nil, errors.New("恢复失败：无法写入 " + rel)
		}
		restored++
	}
	if restoreWork != nil {
		if err = restoreWork(); err != nil {
			return nil, fmt.Errorf("工作项恢复失败，安全备份位于 %s: %w", safety, err)
		}
		restored++
	}
	return map[string]any{
		"log_root":      root,
		"restored_from": abs,
		"files":         restored,
		"safety_backup": safety,
	}, nil
}

func isRestorablePath(rel string) bool {
	lower := strings.ToLower(rel)
	if lower == "work-items.json" || lower == "workspace-business.json" {
		return true
	}
	for _, prefix := range []string{"logs/", "reports/", "config/", "plans/"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func latestBackup(root string) (string, error) {
	dir := filepath.Join(root, "backups")
	items, err := os.ReadDir(dir)
	if err != nil {
		return "", errors.New("没有可用备份：请先运行 work-log.archive.backup")
	}
	names := make([]string, 0)
	for _, it := range items {
		if it.IsDir() || !strings.HasSuffix(strings.ToLower(it.Name()), ".zip") {
			continue
		}
		names = append(names, it.Name())
	}
	if len(names) == 0 {
		return "", errors.New("没有可用备份：请先运行 work-log.archive.backup")
	}
	sort.Strings(names)
	return filepath.Join(dir, names[len(names)-1]), nil
}
