package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Fixture builders for historical records. Excluded from production binaries.
func confirmFeedback(root string, in feedbackInput) (any, error) {
	ids := appendUniqueStrings(nil, trimList(in.FeedbackIDs)...)
	if len(ids) == 0 || len(ids) > 200 {
		return nil, errors.New("请选择 1 到 200 条反馈")
	}
	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	file, err := readSelected(root, workSelection{linked: true, ids: ids})
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if _, exists := file.Feedback.Messages[id]; !exists {
			return nil, errors.New("部分反馈已不存在，请刷新待确认")
		}
		file.Feedback.setDisposition(id, feedbackDisposition{})
	}
	at := -1
	if in.WorkItemID != "" {
		for i, item := range file.Items {
			if item.ID == in.WorkItemID {
				at = i
				break
			}
		}
		if at == -1 {
			return nil, errors.New("要关联的工作项已不存在")
		}
	}
	for i, item := range file.Items {
		for _, id := range ids {
			if !containsFeedbackID(item.FeedbackIDs, id) {
				continue
			}
			if at != -1 && at != i {
				return nil, errors.New("所选反馈已分属不同工作项")
			}
			at = i
		}
	}
	if at >= 0 {
		item := &file.Items[at]
		joined := appendUniqueStrings(item.FeedbackIDs, ids...)
		if len(joined) > 200 {
			return nil, errors.New("单个工作项最多关联 200 条反馈")
		}
		if len(joined) != len(item.FeedbackIDs) && !feedbackGroupScopeMatches(file.Feedback, joined) {
			return nil, errors.New("跨群归并仅支持同一组织与钉钉账号的群消息")
		}
		if len(joined) == len(item.FeedbackIDs) {
			return *item, nil
		}
		item.FeedbackIDs = joined
		return *item, writeWorkItems(root, file)
	}
	if !feedbackGroupScopeMatches(file.Feedback, ids) {
		return nil, errors.New("跨群归并仅支持同一组织与钉钉账号的群消息")
	}
	if in.Kind != "bug" && in.Kind != "requirement" && in.Kind != "follow_up" {
		return nil, errors.New("请选择项目跟进、Bug 或需求")
	}
	projectID := strings.TrimSpace(in.ProjectID)
	if in.Unassigned {
		projectID = ""
	} else if projectID == "" {
		group := file.Feedback.Messages[ids[0]].ConversationID
		source := file.Feedback.Sources[group]
		canRemainUnassigned := in.Kind == "follow_up" || (source.Mode == "support" && in.Kind == "requirement")
		projectID = source.ProjectID
		for _, id := range ids {
			candidateGroup := file.Feedback.Messages[id].ConversationID
			bound := file.Feedback.Sources[candidateGroup].ProjectID
			if bound != projectID || (bound == "" && (!canRemainUnassigned || candidateGroup != group)) {
				return nil, errors.New("反馈群未绑定同一项目，请明确选择项目")
			}
		}
	}
	var pf projectsFile
	if projectID != "" {
		snapshot, err := loadAgentWorkspace(context.Background())
		if err != nil {
			return nil, err
		}
		if _, err := feedbackProject(snapshot, projectID); err != nil {
			return nil, err
		}
		pf = projectViewFromAgent(snapshot, workspaceBusiness{})
	}
	item, err := normalizeWorkItem(root, &pf, workItem{
		ID:        "wi-feedback-" + ids[0],
		ProjectID: projectID, Title: in.Title, Notes: in.Notes, Source: "dingtalk",
		Priority: in.Priority, FeedbackPriorityReason: clipFeedbackText(strings.TrimSpace(in.PriorityReason), 600),
		ScheduledFor: in.ScheduledFor, DueDate: in.DueDate,
		FeedbackKind: in.Kind, FeedbackIDs: ids, FeedbackMissing: trimList(in.Missing),
	}, time.Now().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	file.Items = append(file.Items, item)
	return item, writeWorkItems(root, file)
}

func feedbackGroupScopeMatches(inbox feedbackInbox, ids []string) bool {
	var organization, account string
	groups := map[string]struct{}{}
	missingScope := false
	for _, id := range ids {
		if inbox.Origins[id].Private {
			continue // Explicitly staged local excerpts retain their existing attachment path.
		}
		message, exists := inbox.Messages[id]
		if !exists {
			continue // A historical source reference can outlive the local copy.
		}
		groups[message.ConversationID] = struct{}{}
		missingScope = missingScope || message.OrganizationID == "" || message.AccountID == ""
		if (organization != "" && message.OrganizationID != "" && organization != message.OrganizationID) ||
			(account != "" && message.AccountID != "" && account != message.AccountID) {
			return false
		}
		organization = fallbackValue(organization, message.OrganizationID)
		account = fallbackValue(account, message.AccountID)
	}
	return len(groups) < 2 || !missingScope
}

func prepareFeedbackHandoff(root string, in feedbackInput) (any, error) {
	if in.Route != "conversation" && in.Route != "mission" {
		return nil, errors.New("请选择项目对话或 Mission")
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
	at := -1
	for i := range file.Items {
		if file.Items[i].ID == in.WorkItemID {
			at = i
			break
		}
	}
	if at < 0 {
		return nil, errors.New("未找到工作项")
	}
	item := &file.Items[at]
	if prepared, exists := item.FeedbackHandoffs[in.Route]; exists {
		return map[string]any{"handoff": prepared}, nil
	}
	snapshot, err := loadAgentWorkspace(context.Background())
	if err != nil {
		return nil, err
	}
	projectID := fallbackValue(in.ProjectID, item.ProjectID)
	if projectID == "" && in.WorkspaceID == "" {
		return map[string]any{"workspaces": []agentWorkspaceBinding{}, "suggested": ""}, nil
	}
	if _, err := feedbackProject(snapshot, projectID); err != nil {
		return nil, err
	}
	choices := feedbackWorkspaces(snapshot, projectID)
	if in.WorkspaceID == "" {
		suggested := ""
		if projectID == item.ProjectID {
			if len(choices) == 1 {
				suggested = choices[0].ID
			} else if len(item.FeedbackIDs) > 0 {
				group := file.Feedback.Messages[item.FeedbackIDs[0]].ConversationID
				source := file.Feedback.Sources[group]
				if source.ProjectID == projectID && source.WorkspaceID != "" &&
					slices.ContainsFunc(choices, func(binding agentWorkspaceBinding) bool { return binding.ID == source.WorkspaceID }) &&
					!slices.ContainsFunc(item.FeedbackIDs, func(id string) bool {
						return file.Feedback.Messages[id].ConversationID != group
					}) {
					suggested = source.WorkspaceID
				}
			}
		}
		return map[string]any{"workspaces": choices, "suggested": suggested}, nil
	}
	for _, binding := range choices {
		if binding.ID != in.WorkspaceID {
			continue
		}
		if in.Route == "mission" && in.Permission != "workspace_write" && in.Permission != "full_access" {
			return nil, errors.New("请选择 Mission 工作区权限意图")
		}
		if in.Route == "conversation" {
			in.Permission = ""
		}
		prepared := buildFeedbackHandoff(file.Feedback, *item, in, projectID)
		if item.FeedbackHandoffs == nil {
			item.FeedbackHandoffs = map[string]feedbackHandoff{}
		}
		item.FeedbackHandoffs[in.Route] = prepared
		return map[string]any{"handoff": prepared}, writeWorkItems(root, file)
	}
	return nil, errors.New("该目录不再登记在所选 Agent 项目下")
}

func feedbackLog(root string, in feedbackInput) (any, error) {
	if !validDate(in.Date) {
		return nil, errors.New("请选择实际发生的日期")
	}
	switch in.Stage {
	case "跟进", "复现", "修复", "验证", "交付":
	default:
		return nil, errors.New("请选择日志阶段")
	}
	evidence := strings.TrimSpace(in.Evidence)
	if evidence == "" {
		return nil, errors.New("请填写实际证据")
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
	for index, item := range file.Items {
		if item.ID != in.WorkItemID {
			continue
		}
		if in.Complete && item.Status == "cancelled" {
			return nil, errors.New("工作项已取消，请先恢复再完成")
		}
		record := entry{
			EntryID: "feedback-log-" + shortHash(item.ID+"|"+in.Date+"|"+in.Stage+"|"+evidence),
			Source:  "manual", ProjectID: item.ProjectID, Title: in.Stage + " · " + item.Title,
			Summary: evidence, Refs: []ref{{Type: "work_item", Value: item.ID}},
		}
		// Write the idempotent log first. A failure saving the status leaves
		// the evidence available and the same request can finish the update.
		result, err := upsertLocked(root, in.Date, input{}, []entry{record})
		if err != nil {
			return nil, err
		}
		if in.Complete && item.Status != "done" {
			now := time.Now().Format(time.RFC3339)
			previous := item
			item.Status, item.CompletedAt, item.UpdatedAt = "done", now, now
			item.RemainingMinutes = 0
			item.WaitingOn, item.WaitingFor, item.FollowUpDate = "", "", ""
			item.ResumeCondition = ""
			recordWorkItemStatus(&item, previous, "", now)
			item.StatusHistory[len(item.StatusHistory)-1].EntryID = record.EntryID
			file.Items[index] = item
			if err := writeWorkItems(root, file); err != nil {
				return nil, fmt.Errorf("日志已保存，工作项状态更新失败，请重试：%w", err)
			}
		}
		return result, nil
	}
	return nil, errors.New("未找到要回链的工作项")
}
