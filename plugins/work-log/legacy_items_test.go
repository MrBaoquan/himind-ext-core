package main

import (
	"errors"
	"slices"
	"strings"
	"time"
)

// Fixture builders for historical records. Excluded from production binaries.
func workItemBlocked(status string) bool {
	return status == "blocked" || status == "waiting"
}

func recordWorkItemStatus(item *workItem, previous workItem, reason, now string) {
	change := workItemStatusChange{Status: item.Status, PreviousStatus: previous.Status, At: now, Reason: reason}
	if workItemBlocked(item.Status) {
		change.Reason, change.RelatedPerson = item.WaitingFor, item.WaitingOn
		change.ResumeCondition, change.FollowUpDate = item.ResumeCondition, item.FollowUpDate
	}
	history := previous.StatusHistory
	if item.Status == previous.Status {
		if !workItemBlocked(item.Status) || (item.WaitingFor == previous.WaitingFor &&
			item.WaitingOn == previous.WaitingOn && item.ResumeCondition == previous.ResumeCondition &&
			item.FollowUpDate == previous.FollowUpDate) {
			return
		}
	}
	if workItemBlocked(previous.Status) && (len(history) == 0 || history[len(history)-1].Status != previous.Status) {
		history = append(history, workItemStatusChange{
			Status: previous.Status, At: previous.UpdatedAt, Reason: previous.WaitingFor,
			RelatedPerson: previous.WaitingOn, ResumeCondition: previous.ResumeCondition, FollowUpDate: previous.FollowUpDate,
		})
	}
	item.StatusHistory = append(history, change)
}

func validWorkItemStatus(value string) bool {
	switch strings.TrimSpace(value) {
	case "todo", "in_progress", "waiting", "blocked", "done", "cancelled":
		return true
	default:
		return false
	}
}

func validEstimateConfidence(value string) bool {
	switch strings.TrimSpace(value) {
	case "low", "medium", "high":
		return true
	default:
		return false
	}
}

func validEstimateSource(value string) bool {
	switch strings.TrimSpace(value) {
	case "manual", "historical", "ai":
		return true
	default:
		return false
	}
}

func makeWorkItemID(item workItem) string {
	basis := item.ProjectID + "|" + strings.TrimSpace(item.Title) + "|" + item.CreatedAt
	return "wi-" + shortHash(basis)
}

// resolveWorkItemProject 校验工作项显式选择的登记项目。
func resolveWorkItemProject(pf *projectsFile, item *workItem) error {
	if item.ProjectID == "" && item.Project == "" {
		return nil
	}
	at, err := projectIndexForReference(*pf, item.ProjectID, item.Project)
	if err != nil {
		return err
	}
	item.ProjectID, item.Project = pf.Projects[at].ID, pf.Projects[at].Name
	return nil

}

func normalizeWorkItem(root string, pf *projectsFile, item workItem, now string) (workItem, error) {
	if err := resolveWorkItemProject(pf, &item); err != nil {
		return item, err
	}
	item.Title = strings.TrimSpace(item.Title)
	if item.Title == "" {
		return item, errors.New("工作项标题不能为空")
	}
	item.Status = strings.TrimSpace(item.Status)
	if item.Status == "" {
		item.Status = "todo"
	}
	if !validWorkItemStatus(item.Status) {
		return item, errors.New("无效的工作项状态：" + item.Status)
	}
	if workItemBlocked(item.Status) {
		item.WaitingOn = strings.TrimSpace(item.WaitingOn)
		item.WaitingFor = strings.TrimSpace(item.WaitingFor)
		item.FollowUpDate = strings.TrimSpace(item.FollowUpDate)
		item.ResumeCondition = strings.TrimSpace(item.ResumeCondition)
		if item.WaitingFor == "" {
			return item, errors.New("请填写等待事项或阻塞原因")
		}
		if item.FollowUpDate != "" && !validDate(item.FollowUpDate) {
			return item, errors.New("跟进日期须为 YYYY-MM-DD")
		}
	} else {
		item.WaitingOn, item.WaitingFor, item.FollowUpDate = "", "", ""
		item.ResumeCondition = ""
	}
	item.Priority = normalizePriority(item.Priority)
	if item.EstimateMinutes < 0 {
		item.EstimateMinutes = 0
	}
	if item.RemainingMinutes < 0 {
		item.RemainingMinutes = 0
	}
	if item.ActualMinutes < 0 {
		item.ActualMinutes = 0
	}

	item.EstimateConfidence = strings.TrimSpace(item.EstimateConfidence)
	if item.EstimateConfidence == "" {
		item.EstimateConfidence = "medium"
	}
	if !validEstimateConfidence(item.EstimateConfidence) {
		return item, errors.New("无效的估算置信度：" + item.EstimateConfidence)
	}
	item.EstimateSource = strings.TrimSpace(item.EstimateSource)
	if item.EstimateSource == "" {
		item.EstimateSource = "manual"
	}
	if !validEstimateSource(item.EstimateSource) {
		return item, errors.New("无效的估算来源：" + item.EstimateSource)
	}
	if item.DueDate != "" && !validDate(item.DueDate) {
		return item, errors.New("due_date 必须是 YYYY-MM-DD")
	}
	if item.ScheduledFor != "" && !validDate(item.ScheduledFor) {
		return item, errors.New("scheduled_for 必须是 YYYY-MM-DD")
	}
	item.DependsOn = trimList(item.DependsOn)
	item.Tags = trimList(item.Tags)
	item.Feature = strings.TrimSpace(item.Feature)
	item.Exhibit = strings.TrimSpace(item.Exhibit)
	item.Notes = strings.TrimSpace(item.Notes)
	if item.Source == "" {
		item.Source = "manual"
	}
	if item.CreatedAt == "" {
		item.CreatedAt = now
	}
	item.UpdatedAt = now
	if item.ID == "" {
		item.ID = makeWorkItemID(item)
	}
	if item.Status == "done" {
		if item.CompletedAt == "" {
			item.CompletedAt = now
		}
		item.RemainingMinutes = 0
	} else {
		item.CompletedAt = ""
	}
	if item.Status == "cancelled" {
		item.RemainingMinutes = 0
	}
	return item, nil
}

func workItemUpsertCap(in input) (any, error) {
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return nil, err
	}
	if in.WorkItem == nil {
		return nil, errors.New("需要 work_item")
	}
	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	pf, err := readProjects(root)
	if err != nil {
		return nil, err
	}
	file, err := readSelected(root, workSelection{})
	if err != nil {
		return nil, err
	}
	now := time.Now().Format(time.RFC3339)
	item := *in.WorkItem
	item.LegacyDiagnosis = ""
	item.StatusHistory = nil
	item.FeedbackKind, item.FeedbackPriorityReason, item.FeedbackMissing, item.FeedbackIDs, item.FeedbackHandoffs = "", "", nil, nil, nil
	existing := -1
	for i, old := range file.Items {
		if old.ID != item.ID {
			continue
		}
		existing = i
		item.CreatedAt = old.CreatedAt
		item.LegacyDiagnosis = old.LegacyDiagnosis
		item.FeedbackKind = old.FeedbackKind
		if normalizePriority(item.Priority) == old.Priority {
			item.FeedbackPriorityReason = old.FeedbackPriorityReason
		}
		item.FeedbackMissing, item.FeedbackIDs, item.FeedbackHandoffs = old.FeedbackMissing, old.FeedbackIDs, old.FeedbackHandoffs
		if len(old.FeedbackIDs) > 0 {
			item.Source = old.Source
		}
		break
	}
	item, err = normalizeWorkItem(root, &pf, item, now)
	if err != nil {
		return nil, err
	}
	if item.RemainingMinutes == 0 && item.Status != "done" && item.Status != "cancelled" && item.EstimateMinutes > 0 {
		item.RemainingMinutes = item.EstimateMinutes
	}
	if existing < 0 {
		// An upsert without an explicit ID may derive the same ID on retry.
		for i, old := range file.Items {
			if old.ID == item.ID {
				existing = i
				item.CreatedAt = old.CreatedAt
				break
			}
		}
	}
	created := existing < 0
	if created {
		file.Items = append(file.Items, item)
	} else {
		item.StatusHistory = file.Items[existing].StatusHistory
		recordWorkItemStatus(&item, file.Items[existing], "", now)
		file.Items[existing] = item
	}
	if err := writeWorkItems(root, file); err != nil {
		return nil, err
	}
	return map[string]any{
		"log_root": root,
		"created":  created,
		"item":     item,
	}, nil
}

func workItemUpdateCap(in input) (any, error) {
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(in.WorkItemID)
	if id == "" {
		return nil, errors.New("需要 work_item_id")
	}
	if len(in.Patch) == 0 {
		return nil, errors.New("patch 不能为空：请至少提供一个要修改的字段")
	}
	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	pf, err := readProjects(root)
	if err != nil {
		return nil, err
	}
	file, err := readSelected(root, workSelection{})
	if err != nil {
		return nil, err
	}
	at := -1
	for i := range file.Items {
		if file.Items[i].ID == id {
			at = i
			break
		}
	}
	if at < 0 {
		return nil, errors.New("未找到工作项：" + id)
	}
	item := file.Items[at]
	now := time.Now().Format(time.RFC3339)
	var statusReason string
	var selectedProjectID *string
	for key, raw := range in.Patch {
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "title":
			item.Title = asText(raw)
		case "project_id":
			value := asText(raw)
			selectedProjectID = &value
		case "project":
			item.Project = asText(raw)
			item.ProjectID = ""
		case "feature":
			item.Feature = asText(raw)
		case "exhibit":
			item.Exhibit = asText(raw)
		case "status":
			item.Status = asText(raw)
		case "priority":
			item.Priority = strings.ToUpper(asText(raw))
		case "estimate_minutes":
			item.EstimateMinutes = asInt(raw)
		case "remaining_minutes":
			item.RemainingMinutes = asInt(raw)
		case "actual_minutes":
			item.ActualMinutes = asInt(raw)
		case "estimate_confidence":
			item.EstimateConfidence = asText(raw)
		case "estimate_source":
			item.EstimateSource = asText(raw)
		case "due_date":
			item.DueDate = asText(raw)
		case "scheduled_for":
			item.ScheduledFor = asText(raw)
		case "depends_on":
			item.DependsOn = asTextList(raw)
		case "tags":
			item.Tags = asTextList(raw)
		case "notes":
			item.Notes = asText(raw)
		case "waiting_on":
			item.WaitingOn = asText(raw)
		case "waiting_for":
			item.WaitingFor = asText(raw)
		case "follow_up_date":
			item.FollowUpDate = asText(raw)
		case "resume_condition":
			item.ResumeCondition = asText(raw)
		case "status_reason":
			statusReason = strings.TrimSpace(asText(raw))
		case "feedback_missing":
			item.FeedbackMissing = trimList(asTextList(raw))
		default:
			return nil, errors.New("不支持的字段：" + key)
		}
	}
	if selectedProjectID != nil {
		item.ProjectID = *selectedProjectID
		item.Project = ""
	}
	normalized, err := normalizeWorkItem(root, &pf, item, now)
	if err != nil {
		return nil, err
	}
	normalized.ID = id
	normalized.CreatedAt = item.CreatedAt
	recordWorkItemStatus(&normalized, file.Items[at], statusReason, now)
	if normalized.Priority != file.Items[at].Priority {
		normalized.FeedbackPriorityReason = ""
	}
	file.Items[at] = normalized
	if err := writeWorkItems(root, file); err != nil {
		return nil, err
	}
	return map[string]any{
		"log_root": root,
		"item":     normalized,
	}, nil
}

func workItemDeleteCap(in input) (any, error) {
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, id := range in.WorkItemIDs {
		if id = strings.TrimSpace(id); id != "" {
			wanted[id] = true
		}
	}
	if id := strings.TrimSpace(in.WorkItemID); id != "" {
		wanted[id] = true
	}
	if len(wanted) == 0 {
		return nil, errors.New("需要 work_item_id 或 work_item_ids")
	}
	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	file, err := readSelected(root, workSelection{linked: true})
	if err != nil {
		return nil, err
	}
	kept := make([]workItem, 0, len(file.Items))
	removed := make([]workItem, 0, len(wanted))
	for _, item := range file.Items {
		if wanted[item.ID] {
			removed = append(removed, item)
			for _, id := range item.FeedbackIDs {
				if _, ok := file.Feedback.Messages[id]; ok {
					file.Feedback.setDisposition(id, feedbackDisposition{State: "dismissed"})
				}
			}
			continue
		}
		kept = append(kept, item)
	}
	file.Items = kept
	if err := writeWorkItems(root, file); err != nil {
		return nil, err
	}
	return map[string]any{
		"log_root": root,
		"count":    len(removed),
		"removed":  removed,
	}, nil
}

func saveWorkItemReferences(in input) (any, error) {
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return nil, err
	}
	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	file, err := readSelected(root, workSelection{})
	if err != nil {
		return nil, err
	}
	for i := range file.Items {
		item := &file.Items[i]
		if item.ID != in.WorkItemID {
			continue
		}
		switch {
		case in.ResultPath != "":
			path, err := resultFile(in.ResultPath)
			if err != nil {
				return nil, err
			}
			if slices.ContainsFunc(item.ResultPaths, func(value string) bool { return strings.EqualFold(value, path) }) {
				return *item, nil
			}
			if len(item.ResultPaths) >= 30 {
				return nil, errors.New("一个工作项最多关联 30 个成果文件")
			}
			item.ResultPaths = append(item.ResultPaths, path)
		case in.RemovePath != "":
			item.ResultPaths = slices.DeleteFunc(item.ResultPaths, func(path string) bool { return path == in.RemovePath })
		default:
			return nil, errors.New("请选择要关联的成果文件")
		}
		return *item, writeWorkItems(root, file)
	}
	return nil, errors.New("未找到工作项")
}
