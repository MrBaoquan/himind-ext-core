package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 本文件实现「P1 能力收敛」相关能力：
//   - work-log.entry.export      导出日志条目为可迁移的 JSON
//   - work-log.entry.import      从导出 JSON 合并/替换导入条目
//   - work-log.entry.lock        手工锁定/解锁条目（防自动重扫覆盖）
//   - work-log.entry.reconcile   读采集语料 diff 出「有会话但未入账/需更新」（重扫 dry-run，只读）

const entryExportSchema = "work-log-entry-export.v1"

// ---------- 条目导出 / 导入 ----------

func entryExportCap(in input) (any, error) {
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return nil, err
	}
	from, to, err := resolveRange(in.From, in.To, in.Date)
	if err != nil {
		return nil, err
	}
	entries, err := collectEntries(root, from, to)
	if err != nil {
		return nil, err
	}
	doc := map[string]any{
		"schema_version": entryExportSchema,
		"exported_at":    time.Now().Format(time.RFC3339),
		"from":           from,
		"to":             to,
		"count":          len(entries),
		"entries":        entries,
	}
	payload, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, errors.New("日志导出序列化失败")
	}
	return map[string]any{
		"log_root": root,
		"from":     from,
		"to":       to,
		"count":    len(entries),
		"entries":  entries,
		"json":     string(payload),
	}, nil
}

// entryImportCap 从 work-log.entry.export 产出的 JSON 导入条目。
// mode=merge（默认）按 entry_id 幂等合并；replace 表示「以导入内容为准」重建这些日期
// （仍保留被手工锁定的旧条目，避免一键导入抹掉锁定记录）。
func entryImportCap(in input) (any, error) {
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(in.EntriesJSON)
	if raw == "" {
		return nil, errors.New("需要 entries_json（日志条目 JSON 文本）")
	}
	var doc struct {
		Entries []entry `json:"entries"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil || len(doc.Entries) == 0 {
		var list []entry
		if err2 := json.Unmarshal([]byte(raw), &list); err2 != nil {
			return nil, errors.New("导入内容不是合法的日志条目 JSON")
		}
		doc.Entries = list
	}
	if len(doc.Entries) == 0 {
		return nil, errors.New("导入内容没有日志条目")
	}

	byDate := map[string][]entry{}
	for _, item := range doc.Entries {
		date := normalizeDate(strings.TrimSpace(item.Date))
		if !validDate(date) {
			continue
		}
		byDate[date] = append(byDate[date], item)
	}
	if len(byDate) == 0 {
		return nil, errors.New("导入内容缺少合法日期")
	}
	dates := make([]string, 0, len(byDate))
	for date := range byDate {
		dates = append(dates, date)
	}
	sort.Strings(dates)

	replace := strings.EqualFold(strings.TrimSpace(in.Mode), "replace")
	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()

	now := time.Now().Format(time.RFC3339)
	added, updated, lockedSkipped := 0, 0, 0
	for _, date := range dates {
		day, err := readDay(root, date)
		if err != nil {
			return nil, err
		}
		incoming := make([]entry, 0, len(byDate[date]))
		for _, item := range byDate[date] {
			incoming = append(incoming, normalizeEntry(item, date, now))
		}
		snapshot, err := loadAgentWorkspace(context.Background())
		if err != nil {
			return nil, err
		}
		if err := resolveAgentEntries(context.Background(), incoming, snapshot); err != nil {
			return nil, err
		}
		stats := mergeIntoDay(&day, incoming, replace)
		day.Date = date
		day.SchemaVersion = schemaVersion
		if err := writeDay(root, day); err != nil {
			return nil, err
		}
		added += stats.added
		updated += stats.updated
		lockedSkipped += stats.lockedSkipped
	}
	mode := "merge"
	if replace {
		mode = "replace"
	}
	return map[string]any{
		"log_root":       root,
		"mode":           mode,
		"days":           len(dates),
		"added":          added,
		"updated":        updated,
		"locked_skipped": lockedSkipped,
	}, nil
}

type mergeStats struct {
	added         int
	updated       int
	lockedSkipped int
}

// mergeIntoDay 按 entry_id 幂等合并一组条目到某天；replace=true 时以 incoming 为准重建，
// 但保留被手工锁定的旧条目（解锁请用 work-log.entry.lock）。
func mergeIntoDay(day *dayFile, incoming []entry, replace bool) mergeStats {
	var stats mergeStats
	if replace {
		kept := make([]entry, 0, len(day.Entries))
		keptIDs := map[string]bool{}
		for _, item := range day.Entries {
			if item.Locked {
				kept = append(kept, item)
				keptIDs[item.EntryID] = true
			}
		}
		day.Entries = kept
		for _, item := range incoming {
			if keptIDs[item.EntryID] {
				stats.lockedSkipped++
				continue
			}
			day.Entries = append(day.Entries, item)
			stats.added++
		}
		sortEntries(day.Entries)
		return stats
	}
	for _, item := range incoming {
		existing := -1
		for i := range day.Entries {
			if day.Entries[i].EntryID == item.EntryID {
				existing = i
				break
			}
		}
		if existing >= 0 {
			if day.Entries[existing].Locked {
				stats.lockedSkipped++
				continue
			}
			item.CreatedAt = day.Entries[existing].CreatedAt
			day.Entries[existing] = mergeEntry(day.Entries[existing], item)
			stats.updated++
			continue
		}
		day.Entries = append(day.Entries, item)
		stats.added++
	}
	sortEntries(day.Entries)
	return stats
}

// ---------- 条目手工锁定 ----------

func entryLockCap(in input) (any, error) {
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return nil, err
	}
	date := normalizeDate(strings.TrimSpace(in.Date))
	if !validDate(date) {
		return nil, errors.New("date 必须是 YYYY-MM-DD 格式")
	}
	ids := map[string]bool{}
	if id := strings.TrimSpace(in.EntryID); id != "" {
		ids[id] = true
	}
	for _, id := range in.EntryIDs {
		if id = strings.TrimSpace(id); id != "" {
			ids[id] = true
		}
	}
	if len(ids) == 0 {
		return nil, errors.New("需要 entry_id 或 entry_ids")
	}
	locked := in.Locked != nil && *in.Locked
	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	day, err := readDay(root, date)
	if err != nil {
		return nil, err
	}
	now := time.Now().Format(time.RFC3339)
	updated := make([]string, 0, len(ids))
	missing := make([]string, 0)
	found := map[string]bool{}
	for i := range day.Entries {
		if !ids[day.Entries[i].EntryID] {
			continue
		}
		found[day.Entries[i].EntryID] = true
		if day.Entries[i].Locked != locked {
			day.Entries[i].Locked = locked
			day.Entries[i].UpdatedAt = now
		}
		updated = append(updated, day.Entries[i].EntryID)
	}
	for id := range ids {
		if !found[id] {
			missing = append(missing, id)
		}
	}
	sort.Strings(missing)
	if len(updated) > 0 {
		if err := writeDay(root, day); err != nil {
			return nil, err
		}
	}
	return map[string]any{
		"log_root":  root,
		"date":      date,
		"locked":    locked,
		"updated":   len(updated),
		"entry_ids": updated,
		"missing":   missing,
	}, nil
}

// ---------- 重扫对账（dry-run 预览） ----------

// digestSession 是采集语料（session-digest-*.json）里与会话身份相关的最小字段集。
type digestSession struct {
	Source    string `json:"source"`
	SessionID string `json:"session_id"`
	Date      string `json:"date"`
	RepoPath  string `json:"repo_path"`
	Project   string `json:"project"`
	Title     string `json:"title"`
	Minutes   int    `json:"minutes"`
	StartedAt string `json:"started_at"`
}

type digestFile struct {
	Sessions []digestSession `json:"sessions"`
	Complete bool            `json:"complete"`
	From     string          `json:"from"`
	To       string          `json:"to"`
	Scope    struct {
		Scope string `json:"scope"`
	} `json:"scope"`
	PrivacyFiltered bool             `json:"privacy_filtered"`
	SourceStatuses  []materialSource `json:"source_statuses"`
}

type reconcileRef struct {
	Date      string `json:"date"`
	Source    string `json:"source"`
	SessionID string `json:"session_id"`
	RepoPath  string `json:"repo_path,omitempty"`
	Project   string `json:"project,omitempty"`
	Title     string `json:"title,omitempty"`
	Minutes   int    `json:"minutes,omitempty"`
	Locked    bool   `json:"locked,omitempty"`
}

type reconcileBucket struct {
	Material int `json:"material"`
	Matched  int `json:"matched"`
	Missing  int `json:"missing"`
	Stale    int `json:"stale"`
	Locked   int `json:"locked"`
}

const reconcileSampleCap = 500

// entryReconcileCap 读取 Agent 会话素材，与日志按 (source, session_id, date) 对账，
// 列出当前素材缺少的日志匹配，不完整素材中的缺失不代表原日志过时，
// 供重扫前预览。纯只读，不写盘。
func entryReconcileCap(in input) (any, error) {
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return nil, err
	}
	from, to, err := resolveRange(in.From, in.To, in.Date)
	if err != nil {
		return nil, err
	}
	dir, err := sessionMaterialDir(in.MaterialRoot)
	if err != nil {
		return nil, err
	}
	entries, err := collectEntries(root, from, to)
	if err != nil {
		return nil, err
	}

	logIndex := map[string]reconcileRef{}
	logByDate := map[string]*reconcileBucket{}
	for _, item := range entries {
		date := strings.TrimSpace(item.Date)
		if date == "" {
			continue
		}
		if logByDate[date] == nil {
			logByDate[date] = &reconcileBucket{}
		}
		if item.Locked {
			logByDate[date].Locked++
		}
		sid := strings.TrimSpace(item.SessionID)
		if sid == "" {
			continue
		}
		src := strings.TrimSpace(item.Source)
		logIndex[sessionKey(src, sid)+"|"+date] = reconcileRef{
			Date: date, Source: src, SessionID: sid,
			Project: item.Project, Title: item.Title, Minutes: item.Minutes,
			Locked: item.Locked,
		}
	}

	materialIndex := map[string]reconcileRef{}
	coverage := map[string]bool{}
	materialByDate := map[string]int{}
	found := true
	files, readErr := os.ReadDir(dir)
	if readErr != nil {
		found = false
	}
	for _, f := range files {
		if f.IsDir() || !strings.HasPrefix(f.Name(), "session-digest-") || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			continue
		}
		var doc digestFile
		if err := json.Unmarshal(body, &doc); err != nil {
			continue
		}
		if doc.Complete && doc.Scope.Scope == "all" && !doc.PrivacyFiltered && validDate(doc.From) && validDate(doc.To) {
			start, _ := time.Parse("2006-01-02", doc.From)
			end, _ := time.Parse("2006-01-02", doc.To)
			if !end.Before(start) && end.Sub(start) <= 31*24*time.Hour {
				for date := start; !date.After(end); date = date.AddDate(0, 0, 1) {
					for _, source := range doc.SourceStatuses {
						if source.Availability == "available" {
							coverage[legacyAgentSource(source.Source)+"|"+date.Format("2006-01-02")] = true
						}
					}
				}
			}
		}
		for _, s := range doc.Sessions {
			sid := strings.TrimSpace(s.SessionID)
			if sid == "" {
				continue
			}
			date := normalizeDate(strings.TrimSpace(s.Date))
			if !validDate(date) || date < from || date > to {
				continue
			}
			key := sessionKey(strings.TrimSpace(s.Source), sid) + "|" + date
			if _, seen := materialIndex[key]; !seen {
				materialByDate[date]++
			}
			materialIndex[key] = reconcileRef{
				Date: date, Source: strings.TrimSpace(s.Source), SessionID: sid,
				RepoPath: s.RepoPath, Project: s.Project, Title: s.Title, Minutes: s.Minutes,
			}
		}
	}

	missing := make([]reconcileRef, 0)
	for key, ref := range materialIndex {
		if _, ok := logIndex[key]; !ok {
			missing = append(missing, ref)
		}
	}
	stale := make([]reconcileRef, 0)
	unverified := make([]reconcileRef, 0)
	for key, ref := range logIndex {
		if _, ok := materialIndex[key]; !ok {
			if coverage[ref.Source+"|"+ref.Date] {
				stale = append(stale, ref)
			} else {
				unverified = append(unverified, ref)
			}
		}
	}
	sortRefs(missing)
	sortRefs(stale)
	sortRefs(unverified)

	byDate := map[string]reconcileBucket{}
	for date, count := range materialByDate {
		b := byDate[date]
		b.Material = count
		byDate[date] = b
	}
	for _, ref := range missing {
		b := byDate[ref.Date]
		b.Missing++
		byDate[ref.Date] = b
	}
	for _, ref := range stale {
		b := byDate[ref.Date]
		b.Stale++
		byDate[ref.Date] = b
	}
	for date, bucket := range logByDate {
		b := byDate[date]
		b.Locked = bucket.Locked
		byDate[date] = b
	}
	matched := 0
	for key := range materialIndex {
		if _, ok := logIndex[key]; ok {
			matched++
			date := materialIndex[key].Date
			b := byDate[date]
			b.Matched++
			byDate[date] = b
		}
	}

	return map[string]any{
		"log_root":          root,
		"material_dir":      dir,
		"found_material":    found,
		"from":              from,
		"to":                to,
		"material_sessions": len(materialIndex),
		"log_sessions":      len(logIndex),
		"matched":           matched,
		"missing_count":     len(missing),
		"stale_count":       len(stale),
		"unverified_count":  len(unverified),
		"unverified":        capRefs(unverified, reconcileSampleCap),
		"missing":           capRefs(missing, reconcileSampleCap),
		"stale":             capRefs(stale, reconcileSampleCap),
		"by_date":           byDate,
	}, nil
}

func sessionKey(source, sessionID string) string {
	return strings.ToLower(strings.TrimSpace(source)) + "|" + strings.TrimSpace(sessionID)
}

func sortRefs(items []reconcileRef) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Date != items[j].Date {
			return items[i].Date < items[j].Date
		}
		if items[i].Source != items[j].Source {
			return items[i].Source < items[j].Source
		}
		return items[i].SessionID < items[j].SessionID
	})
}

func capRefs(items []reconcileRef, limit int) []reconcileRef {
	if limit <= 0 || len(items) <= limit {
		return items
	}
	return items[:limit]
}
