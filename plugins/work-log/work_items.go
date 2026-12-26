package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// 旧工作项只供查看。消息整理与存储迁移沿用历史快照结构，
// 以便保留之前的来源、交接材料和结果引用。

const workItemsSchemaVersion = "work-log-work-items.v1"

type workItem struct {
	ID                     string                     `json:"id"`
	ProjectID              string                     `json:"project_id,omitempty"`
	Project                string                     `json:"project,omitempty"`
	Feature                string                     `json:"feature,omitempty"`
	Exhibit                string                     `json:"exhibit,omitempty"`
	Title                  string                     `json:"title"`
	Status                 string                     `json:"status"`
	Priority               string                     `json:"priority"`
	EstimateMinutes        int                        `json:"estimate_minutes,omitempty"`
	RemainingMinutes       int                        `json:"remaining_minutes,omitempty"`
	ActualMinutes          int                        `json:"actual_minutes,omitempty"`
	EstimateConfidence     string                     `json:"estimate_confidence,omitempty"`
	EstimateSource         string                     `json:"estimate_source,omitempty"`
	DueDate                string                     `json:"due_date,omitempty"`
	ScheduledFor           string                     `json:"scheduled_for,omitempty"`
	DependsOn              []string                   `json:"depends_on,omitempty"`
	Tags                   []string                   `json:"tags,omitempty"`
	Source                 string                     `json:"source,omitempty"`
	Notes                  string                     `json:"notes,omitempty"`
	LegacyDiagnosis        string                     `json:"svn_diagnosis,omitempty"`
	WaitingOn              string                     `json:"waiting_on,omitempty"`
	WaitingFor             string                     `json:"waiting_for,omitempty"`
	FollowUpDate           string                     `json:"follow_up_date,omitempty"`
	ResumeCondition        string                     `json:"resume_condition,omitempty"`
	StatusHistory          []workItemStatusChange     `json:"status_history,omitempty"`
	CreatedAt              string                     `json:"created_at"`
	UpdatedAt              string                     `json:"updated_at"`
	CompletedAt            string                     `json:"completed_at,omitempty"`
	FeedbackKind           string                     `json:"feedback_kind,omitempty"`
	FeedbackPriorityReason string                     `json:"feedback_priority_reason,omitempty"`
	FeedbackMissing        []string                   `json:"feedback_missing,omitempty"`
	FeedbackIDs            []string                   `json:"feedback_ids,omitempty"`
	FeedbackHandoffs       map[string]feedbackHandoff `json:"feedback_handoffs,omitempty"`
	ConversationURL        string                     `json:"conversation_url,omitempty"`
	ResultPaths            []string                   `json:"result_paths,omitempty"`
}

type workItemView struct {
	workItem
	SourceTime    string   `json:"source_time,omitempty"`
	StaleHandoffs []string `json:"stale_handoffs,omitempty"`
}

type workItemStatusChange struct {
	Status          string `json:"status"`
	PreviousStatus  string `json:"previous_status,omitempty"`
	At              string `json:"at"`
	Reason          string `json:"reason,omitempty"`
	RelatedPerson   string `json:"related_person,omitempty"`
	ResumeCondition string `json:"resume_condition,omitempty"`
	FollowUpDate    string `json:"follow_up_date,omitempty"`
	EntryID         string `json:"entry_id,omitempty"`
}

type workItemsFile struct {
	// Internal persistence metadata is never part of a portable snapshot.
	database      string
	remaining     map[string]int
	SchemaVersion string                       `json:"schema_version"`
	UpdatedAt     string                       `json:"updated_at"`
	Items         []workItem                   `json:"items"`
	Feedback      feedbackInbox                `json:"feedback,omitempty,omitzero"`
	Decision      decisionSettings             `json:"decision,omitempty,omitzero"`
	Decisions     map[string]autonomousReceipt `json:"autonomous_receipts,omitempty"`
}

func workItemsPath(root string) string {
	return filepath.Join(root, "work-items.json")
}

func readWorkItems(root string) (workItemsFile, error) {
	return readSelected(root, workSelection{all: true})
}

func readSelected(root string, selection workSelection) (workItemsFile, error) {
	body, err := os.ReadFile(workItemsPath(root))
	if errors.Is(err, os.ErrNotExist) {
		return workItemsFile{SchemaVersion: workItemsSchemaVersion, Items: []workItem{}}, nil
	}
	if err != nil {
		return workItemsFile{}, errors.New("工作项读取失败")
	}
	if name, err := databaseMarker(body); err != nil {
		return workItemsFile{}, err
	} else if name != "" {
		return readDatabase(root, name, selection)
	}
	var file workItemsFile
	if err := json.Unmarshal(body, &file); err != nil {
		return workItemsFile{}, errors.New("工作项不是合法 JSON")
	}
	migrateWorkItemsFile(&file)
	return file, nil
}

func writeWorkItems(root string, file workItemsFile) error {
	file.SchemaVersion = workItemsSchemaVersion
	file.UpdatedAt = time.Now().Format(time.RFC3339)
	if file.Items == nil {
		file.Items = []workItem{}
	}
	if file.database != "" {
		return saveDatabase(root, file, false)
	}
	payload, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return errors.New("工作项序列化失败")
	}
	if err := writeFileAtomic(workItemsPath(root), append(payload, '\n')); err != nil {
		return errors.New("工作项写入失败")
	}
	return nil
}

func migrateWorkItemsFile(file *workItemsFile) {
	file.SchemaVersion = workItemsSchemaVersion
	if file.Items == nil {
		file.Items = []workItem{}
	}
	for i := range file.Items {
		item := &file.Items[i]
		if strings.TrimSpace(item.Status) == "" {
			item.Status = "todo"
		}
		if strings.TrimSpace(item.Priority) == "" {
			item.Priority = priorityP2
		}
		if item.EstimateConfidence == "" {
			item.EstimateConfidence = "medium"
		}
		if item.EstimateSource == "" {
			item.EstimateSource = "manual"
		}
		if item.DependsOn == nil {
			item.DependsOn = []string{}
		}
		if item.Tags == nil {
			item.Tags = []string{}
		}
	}
}

func workItemStatusRank(status string) int {
	switch status {
	case "in_progress":
		return 0
	case "blocked":
		return 1
	case "todo":
		return 2
	case "waiting":
		return 3
	case "done":
		return 4
	case "cancelled":
		return 5
	default:
		return 6
	}
}

func workItemMatches(item workItem, in input) bool {
	if project := strings.TrimSpace(in.Project); project != "" {
		if !strings.EqualFold(item.Project, project) && !strings.EqualFold(item.ProjectID, project) {
			return false
		}
	}
	status := strings.TrimSpace(in.Status)
	if status != "" && !strings.EqualFold(status, "all") {
		if strings.EqualFold(status, "open") {
			if item.Status == "done" || item.Status == "cancelled" {
				return false
			}
		} else if !strings.EqualFold(item.Status, status) {
			return false
		}
	}
	if priority := strings.TrimSpace(in.Priority); priority != "" && !strings.EqualFold(priority, "all") {
		if !strings.EqualFold(item.Priority, priority) {
			return false
		}
	}
	query := strings.ToLower(strings.TrimSpace(in.Query))
	if query != "" {
		haystack := strings.ToLower(strings.Join([]string{item.Title, item.Project, item.Feature, item.Notes, item.WaitingOn, item.WaitingFor, strings.Join(item.Tags, " ")}, " "))
		if !strings.Contains(haystack, query) {
			return false
		}
	}
	return true
}

func workItemListCap(in input) (any, error) {
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return nil, err
	}
	file, err := readSelected(root, workSelection{linked: true})
	if err != nil {
		return nil, err
	}
	includeDone := true
	if in.IncludeDone != nil {
		includeDone = *in.IncludeDone
	}
	items := make([]workItem, 0, len(file.Items))
	for _, item := range file.Items {
		if !includeDone && (item.Status == "done" || item.Status == "cancelled") {
			continue
		}
		if !workItemMatches(item, in) {
			continue
		}
		items = append(items, item)
	}
	sort.SliceStable(items, func(i, j int) bool {
		ls, rs := workItemStatusRank(items[i].Status), workItemStatusRank(items[j].Status)
		if ls != rs {
			return ls < rs
		}
		lp, rp := priorityRank(items[i].Priority), priorityRank(items[j].Priority)
		if lp != rp {
			return lp < rp
		}
		if items[i].DueDate != items[j].DueDate {
			if items[i].DueDate == "" {
				return false
			}
			if items[j].DueDate == "" {
				return true
			}
			return items[i].DueDate < items[j].DueDate
		}
		return items[i].UpdatedAt > items[j].UpdatedAt
	})
	views := make([]workItemView, len(items))
	for index, item := range items {
		views[index].workItem = item
		var earliest string
		for _, id := range item.FeedbackIDs {
			value := file.Feedback.Messages[id].OccurredAt
			if stamp := normalizedStamp(value); stamp != "" && (earliest == "" || stamp < earliest) {
				earliest, views[index].SourceTime = stamp, value
			}
		}
		for _, route := range []string{"conversation", "mission"} {
			if prior, exists := item.FeedbackHandoffs[route]; exists {
				current := buildFeedbackHandoff(file.Feedback, item, feedbackInput{
					Route: route, WorkspaceID: prior.WorkspaceID, Permission: prior.Permission,
				}, prior.ProjectID)
				if current.Draft != prior.Draft || !slices.Equal(current.MessageRefs, prior.MessageRefs) {
					views[index].StaleHandoffs = append(views[index].StaleHandoffs, route)
				}
			}
		}
	}
	return map[string]any{
		"log_root": root,
		"count":    len(views),
		"items":    views,
	}, nil
}
