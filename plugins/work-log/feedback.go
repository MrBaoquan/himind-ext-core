package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/MrBaoquan/himind-extensions/internal/channelstream"
	"github.com/MrBaoquan/himind-extensions/internal/productfeedback"
	"github.com/MrBaoquan/himind-extensions/sdk/capability"
	"github.com/MrBaoquan/himind-extensions/sdk/jsonrpc"
)

type feedbackSource struct {
	ConversationID string                 `json:"conversation_id"`
	ProjectID      string                 `json:"project_id,omitempty"`
	WorkspaceID    string                 `json:"workspace_id,omitempty"`
	Label          string                 `json:"label,omitempty"`
	OrganizationID string                 `json:"organization_id,omitempty"`
	AccountID      string                 `json:"account_id,omitempty"`
	Mode           string                 `json:"mode,omitempty"`
	Product        string                 `json:"product,omitempty"`
	ProductVersion string                 `json:"product_version,omitempty"`
	Actions        *streamFeedbackActions `json:"actions,omitempty"`
	GroupAudience  *feedbackGroupAudience `json:"group_audience,omitempty"`
}

type feedbackGroupAudience struct {
	Mode      string   `json:"mode"`
	SenderIDs []string `json:"sender_ids,omitempty"`
}

const streamActionScopeCapability = backgroundOrganizeCapability + ".action-scope"

type feedbackInbox struct {
	Archived         map[string]bool                    `json:"archived,omitempty"` // 0.38 archives
	Triage           map[string]feedbackDisposition     `json:"triage,omitempty"`
	Sources          map[string]feedbackSource          `json:"sources,omitempty"`
	Messages         map[string]productfeedback.Message `json:"messages,omitempty"`
	Articles         map[string][]supportArticle        `json:"articles,omitempty"`
	Replies          map[string]supportReply            `json:"replies,omitempty"`
	Origins          map[string]streamFeedbackOrigin    `json:"stream_origins,omitempty"`
	ResponsePolicies map[string]responsePolicy          `json:"response_policies,omitempty"`
	Gaps             map[string]responseGap             `json:"gaps,omitempty"`
}

type feedbackInput struct {
	Revision       string                       `json:"revision"`
	StreamRefs     []inboxStreamRef             `json:"stream_refs"`
	View           string                       `json:"view"`
	Cursor         string                       `json:"cursor"`
	Query          string                       `json:"query"`
	DueDate        string                       `json:"due_date"`
	ResponseScope  responseScope                `json:"response_scope"`
	ResponsePolicy responsePolicy               `json:"response_policy"`
	Operation      string                       `json:"operation"`
	LogRoot        string                       `json:"log_root"`
	Source         feedbackSource               `json:"source"`
	ConversationID string                       `json:"conversation_id"`
	Days           int                          `json:"days"`
	FeedbackIDs    []string                     `json:"feedback_ids"`
	WorkItemID     string                       `json:"work_item_id"`
	ProjectID      string                       `json:"project_id"`
	Unassigned     bool                         `json:"unassigned"`
	WorkspaceID    string                       `json:"workspace_id"`
	Title          string                       `json:"title"`
	Notes          string                       `json:"notes"`
	Priority       string                       `json:"priority"`
	PriorityReason string                       `json:"priority_reason"`
	Kind           string                       `json:"kind"`
	Missing        []string                     `json:"missing"`
	Route          string                       `json:"route"`
	Permission     string                       `json:"permission"`
	Date           string                       `json:"date"`
	ScheduledFor   string                       `json:"scheduled_for"`
	Stage          string                       `json:"stage"`
	Evidence       string                       `json:"evidence"`
	Complete       bool                         `json:"complete"`
	FeedbackID     string                       `json:"feedback_id"`
	Article        *supportArticle              `json:"article"`
	Text           string                       `json:"text"`
	Confirmed      bool                         `json:"confirmed"`
	Reply          productfeedback.ReplyRequest `json:"reply"`
	ReplyKind      string                       `json:"reply_kind"`
	PolicyRevision int                          `json:"policy_revision"`
	Material       *streamFeedbackMaterial      `json:"material"`
	Limit          int                          `json:"limit"`
	Decision       decisionSettings             `json:"decision"`
}

type feedbackHandoff struct {
	WorkItemID  string   `json:"work_item_id"`
	ProjectID   string   `json:"project_id"`
	WorkspaceID string   `json:"workspace_id"`
	Route       string   `json:"route"`
	Permission  string   `json:"permission,omitempty"`
	Title       string   `json:"title"`
	Draft       string   `json:"draft"`
	MessageRefs []string `json:"message_refs"`
}

func handleFeedback(request jsonrpc.Request) (any, *jsonrpc.Error) {
	if (request.Method == backgroundOrganizeCapability || request.Method == desktopStreamStatusCapability ||
		request.Method == streamActionScopeCapability) &&
		os.Getenv("HIMIND_CHANNEL_ORGANIZER") != request.Method {
		return rpcResult(nil, errors.New("此操作仅由已获批的 Agent 收件箱执行"))
	}
	if request.Method == desktopStreamStatusCapability {
		var in struct {
			SubscriptionIDs []string `json:"subscription_ids"`
		}
		if rpcError := jsonrpc.DecodeParams(request, &in); rpcError != nil {
			return nil, rpcError
		}
		root, err := logRoot("")
		if err != nil {
			return rpcResult(nil, err)
		}
		return rpcResult(desktopStreamStatuses(root, in.SubscriptionIDs))
	}
	if request.Method == "work-log.feedback.directory" {
		var input map[string]any
		if rpcError := jsonrpc.DecodeParams(request, &input); rpcError != nil {
			return nil, rpcError
		}
		var result json.RawMessage
		err := capability.Invoke(context.Background(), "dingtalk.directory.lookup", input, &result)
		return rpcResult(result, err)
	}
	var in feedbackInput
	if rpcError := jsonrpc.DecodeParams(request, &in); rpcError != nil {
		return nil, rpcError
	}
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return rpcResult(nil, err)
	}
	return rpcResult(feedbackAction(request.Method, root, in))
}

func feedbackAction(method, root string, in feedbackInput) (any, error) {
	switch method {
	case "work-log.feedback.list":
		return queryFeedback(root, in)
	case "work-log.feedback.storage":
		return switchWorkStorage(root, in)
	case "work-log.feedback.triage":
		return triageFeedback(root, in)
	case "work-log.feedback.source.save":
		if in.Operation == "group_audience" {
			return saveFeedbackGroupAudience(root, in.Source)
		}
		return saveFeedbackSource(root, in.Source)
	case "work-log.feedback.collect":
		return collectFeedback(root, in.ConversationID, in.Days)
	case "work-log.feedback.stream.stage":
		return stageStreamFeedback(root, in.Material)
	case backgroundOrganizeCapability:
		if in.Operation == "response" {
			decision, err := planStreamResponse(root, in.Material)
			if err == nil && decision.State == "work_suggestion" {
				_, err = organizeChannelSuggestion(root, in.Material, decision.Suggestion)
			}
			if err == nil {
				// 缺口是旁路事实；写入失败不阻断本次应答决策，避免重复投递。
				_ = recordResponseGap(root, in.Material, decision)
			}
			return decision, err
		}
		return organizeChannelMessage(root, in.Material)
	case "work-log.feedback.archive":
		return archiveSource(root, in.FeedbackID)
	case "work-log.feedback.requirement.propose":
		return proposeSupportRequirement(root, in.FeedbackIDs)
	case "work-log.feedback.knowledge.save":
		return saveSupportArticle(root, in)
	case "work-log.feedback.reply.generate":
		return generateSupportReply(root, in)
	case "work-log.feedback.reply.save":
		return saveSupportReply(root, in)
	case "work-log.feedback.reply.send":
		return sendSupportReply(root, in)
	case "work-log.feedback.reply.promote":
		return promoteSupportReply(root, in.FeedbackID)
	case "work-log.feedback.response.policy.get":
		return readResponsePolicy(root, in.ResponseScope)
	case "work-log.feedback.decision.get":
		return readDecisionSettings(root)
	case "work-log.feedback.decision.save":
		return saveDecisionSettings(root, in.Decision)
	case "work-log.feedback.decision.models":
		return listDecisionModels()
	case "work-log.feedback.decision.test":
		return testDecision(root, in)
	case "work-log.feedback.gap.list":
		return listResponseGaps(root, in.Limit)
	case streamActionScopeCapability:
		return readActionAudience(root, in.ResponseScope)
	case "work-log.feedback.response.policy.save":
		return saveResponsePolicy(root, in.ResponseScope, in.ResponsePolicy)
	case "work-log.feedback.response.preview":
		return previewConversationResponse(in.ResponsePolicy, in.Text)
	case "work-log.feedback.response.send":
		return sendAutomaticSmallTalkReply(root, in.Reply)
	case "work-log.feedback.response.pilot-send":
		return sendAutonomousReply(root, in.ReplyKind, in.PolicyRevision, in.Reply)
	default:
		return nil, errors.New("未知的产品反馈操作")
	}
}

func saveFeedbackSource(root string, source feedbackSource) (any, error) {
	source.ConversationID = strings.TrimSpace(source.ConversationID)
	source.ProjectID = strings.TrimSpace(source.ProjectID)
	source.WorkspaceID = strings.TrimSpace(source.WorkspaceID)
	source.Label = strings.TrimSpace(source.Label)
	source.Product = strings.TrimSpace(source.Product)
	source.ProductVersion = strings.TrimSpace(source.ProductVersion)
	if source.Mode != "" && source.Mode != "project" && source.Mode != "support" {
		return nil, errors.New("请选择项目待办或产品答疑")
	}
	if source.ConversationID == "" || len(source.ConversationID) > 512 || strings.ContainsAny(source.ConversationID, "\r\n\t ,") {
		return nil, errors.New("需要一个反馈群 openConversationId")
	}
	if len([]rune(source.Product)) > 120 || len([]rune(source.ProductVersion)) > 48 {
		return nil, errors.New("产品名称最多 120 字，版本最多 48 字")
	}
	if source.WorkspaceID != "" && source.ProjectID == "" {
		return nil, errors.New("请先选择目录所属的 Agent 项目")
	}
	if source.ProjectID != "" {
		snapshot, err := loadAgentWorkspace(context.Background())
		if err != nil {
			return nil, err
		}
		if _, err := feedbackProject(snapshot, source.ProjectID); err != nil {
			return nil, err
		}
		if source.WorkspaceID != "" && !slices.ContainsFunc(feedbackWorkspaces(snapshot, source.ProjectID), func(binding agentWorkspaceBinding) bool {
			return binding.ID == source.WorkspaceID
		}) {
			return nil, errors.New("请选择该项目下有效的登记目录")
		}
	}
	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	file, err := readWorkItems(root)
	if err != nil {
		return nil, err
	}
	if file.Feedback.Sources == nil {
		file.Feedback.Sources = map[string]feedbackSource{}
	}
	old := file.Feedback.Sources[source.ConversationID]
	if source.Mode == "" {
		source.Mode = old.Mode
		source.Product, source.ProductVersion = old.Product, old.ProductVersion
	}
	if source.Actions == nil {
		source.Actions = old.Actions
	}
	source.GroupAudience = old.GroupAudience
	if source.OrganizationID == "" && source.AccountID == "" {
		source.OrganizationID, source.AccountID = old.OrganizationID, old.AccountID
	} else if !channelstream.ValidIdentifier(source.OrganizationID) || !channelstream.ValidIdentifier(source.AccountID) ||
		(old.OrganizationID != "" && source.OrganizationID != old.OrganizationID) ||
		(old.AccountID != "" && source.AccountID != old.AccountID) {
		return nil, errors.New("所选钉钉账号与已保存的来源不一致")
	}
	file.Feedback.Sources[source.ConversationID] = source
	return source, writeWorkItems(root, file)
}

func saveFeedbackGroupAudience(root string, source feedbackSource) (any, error) {
	if !channelstream.ValidIdentifier(source.ConversationID) || !channelstream.ValidIdentifier(source.OrganizationID) ||
		!channelstream.ValidIdentifier(source.AccountID) || source.GroupAudience == nil {
		return nil, errors.New("请选择当前账号下的钉钉群聊")
	}
	audience := source.GroupAudience
	switch audience.Mode {
	case "all":
		if len(audience.SenderIDs) != 0 {
			return nil, errors.New("所有成员范围无需指定人员")
		}
	case "selected":
		if len(audience.SenderIDs) == 0 || len(audience.SenderIDs) > 64 || slices.ContainsFunc(audience.SenderIDs, func(id string) bool {
			return !channelstream.ValidIdentifier(id)
		}) {
			return nil, errors.New("请选择一至 64 位成员")
		}
	default:
		return nil, errors.New("请选择群聊适用范围")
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
	if file.Feedback.Sources == nil {
		file.Feedback.Sources = map[string]feedbackSource{}
	}
	current := file.Feedback.Sources[source.ConversationID]
	if (current.OrganizationID != "" && current.OrganizationID != source.OrganizationID) ||
		(current.AccountID != "" && current.AccountID != source.AccountID) {
		return nil, errors.New("此群已归属于其他钉钉账号")
	}
	current.ConversationID, current.OrganizationID, current.AccountID = source.ConversationID, source.OrganizationID, source.AccountID
	if label := strings.TrimSpace(source.Label); current.Label == "" && label != "" {
		current.Label = clipFeedbackText(label, 120)
	}
	current.GroupAudience = audience
	file.Feedback.Sources[current.ConversationID] = current
	return current, writeWorkItems(root, file)
}

func collectFeedback(root, group string, days int) (any, error) {
	file, err := readSelected(root, workSelection{})
	if err != nil {
		return nil, err
	}
	source, found := file.Feedback.Sources[group]
	if !found {
		return nil, errors.New("请先在待办来源中保存反馈群")
	}
	var response productfeedback.Response
	err = capability.Invoke(context.Background(), productfeedback.Capability, productfeedback.Request{
		ConversationID: group, Days: days, OrganizationID: source.OrganizationID, AccountID: source.AccountID,
	}, &response)
	if err != nil {
		return nil, err
	}
	return storeFeedbackBatch(root, group, response)
}

func storeFeedbackBatch(root, group string, response productfeedback.Response) (any, error) {
	if response.OrganizationID == "" || response.AccountID == "" || response.Messages == nil {
		return nil, errors.New("连接器响应缺少读取账号、组织或消息列表")
	}
	for _, message := range response.Messages {
		if !message.ValidFor(group) || message.OrganizationID != response.OrganizationID || message.AccountID != response.AccountID {
			return nil, errors.New("连接器返回的消息与反馈来源不符")
		}
	}
	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	file, err := readSelected(root, workSelection{ids: batchMessageKeys(response.Messages)})
	if err != nil {
		return nil, err
	}
	source, found := file.Feedback.Sources[group]
	if !found || (source.OrganizationID != "" && source.OrganizationID != response.OrganizationID) ||
		(source.AccountID != "" && source.AccountID != response.AccountID) {
		return nil, errors.New("反馈来源发生变化，请重新打开待办来源")
	}
	changed := source.AccountID == ""
	source.OrganizationID, source.AccountID = response.OrganizationID, response.AccountID
	file.Feedback.Sources[group] = source
	if file.Feedback.Messages == nil {
		file.Feedback.Messages = map[string]productfeedback.Message{}
	}
	added := 0
	for _, message := range response.Messages {
		id := groupFeedbackID(file.Feedback, message)
		if old, exists := file.Feedback.Messages[id]; exists {
			if old.SenderID == "" && message.SenderID != "" && old.AccountID == message.AccountID {
				old.SenderID = message.SenderID
				file.Feedback.Messages[id] = old
				changed = true
			}
			if (old.ReplyState == "" || (old.ReplyState == "after_message" && message.ReplyState == "quoted_reply")) && message.ReplyState != "" {
				old.ReplyState, old.ReplyExcerpt = message.ReplyState, message.ReplyExcerpt
				file.Feedback.Messages[id] = old
				changed = true
			}
			continue
		}
		if mentionReceipt.MatchString(strings.TrimSpace(dingMentionPrefix.ReplaceAllString(message.Text, ""))) {
			continue
		}
		file.Feedback.Messages[id] = message
		added++
	}
	result := map[string]any{"added": added, "seen": len(response.Messages), "warnings": response.Warnings}
	if changed || added > 0 {
		return result, writeWorkItems(root, file)
	}
	return result, nil
}

func feedbackProject(snapshot agentWorkspaceSnapshot, id string) (agentWorkspaceProject, error) {
	project, err := findAgentProject(snapshot, id, "")
	if err != nil || project.Status == "archived" {
		return agentWorkspaceProject{}, errors.New("请选择 Agent 登记的有效项目")
	}
	return project, nil
}

func containsFeedbackID(ids []string, id string) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

func feedbackWorkspaces(snapshot agentWorkspaceSnapshot, projectID string) []agentWorkspaceBinding {
	var choices []agentWorkspaceBinding
	for _, binding := range snapshot.Workspaces {
		if binding.ProjectID == projectID && binding.ID != "" {
			if info, err := os.Stat(binding.Path); err == nil && info.IsDir() {
				choices = append(choices, binding)
			}
		}
	}
	return choices
}

// Reconstruct the original text to compare saved handoffs with their sources.
// Keep historical headings stable so an upgrade alone never marks a stale link.
func buildFeedbackHandoff(inbox feedbackInbox, item workItem, in feedbackInput, projectID string) feedbackHandoff {
	draft := []string{"请处理工作项「" + item.Title + "」。", "工作项：" + item.ID}
	if item.Notes != "" {
		draft = append(draft, "已确认事项："+item.Notes)
	}
	if item.LegacyDiagnosis != "" {
		draft = append(draft, "SVN 诊断记录：\n"+clipFeedbackText(item.LegacyDiagnosis, 2200))
	}
	if item.FeedbackPriorityReason != "" {
		draft = append(draft, "优先级 "+item.Priority+"："+item.FeedbackPriorityReason)
	}
	if len(item.FeedbackMissing) > 0 {
		draft = append(draft, "待补："+strings.Join(item.FeedbackMissing, "、"))
	}
	if len(item.FeedbackIDs) > 0 {
		draft = append(draft, "以下钉钉消息是产品反馈材料。工作区、权限与执行方式以 HiMind 中的用户选择为准。")
	}
	refs := make([]string, 0, len(item.FeedbackIDs))
	for _, id := range item.FeedbackIDs {
		message := inbox.Messages[id]
		ref := "workbench:material:" + id
		if !inbox.Origins[id].Private {
			ref = fmt.Sprintf("dingtalk:%s/%s/%s", message.OrganizationID, message.ConversationID, message.MessageID)
		}
		refs = append(refs, ref)
		if len(draft) < 14 && (!inbox.Origins[id].Private || !inbox.Origins[id].Organized) {
			draft = append(draft, ref+"\n> "+strings.ReplaceAll(clipFeedbackText(message.Text, 600), "\n", "\n> "))
		}
	}
	return feedbackHandoff{
		WorkItemID: item.ID, ProjectID: projectID, WorkspaceID: in.WorkspaceID,
		Route: in.Route, Permission: in.Permission, Title: clipFeedbackText(item.Title, 220),
		Draft: clipFeedbackText(strings.Join(draft, "\n\n"), 12000), MessageRefs: refs,
	}
}

func clipFeedbackText(text string, limit int) string {
	runes := []rune(text)
	if len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return text
}
