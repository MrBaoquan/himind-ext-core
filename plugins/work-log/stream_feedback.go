package main

import (
	"errors"
	"strings"
	"time"

	"github.com/MrBaoquan/himind-extensions/internal/productfeedback"
)

type streamFeedbackActions struct {
	ProductAnswer bool `json:"product_answer"`
	SmallTalk     bool `json:"small_talk"`
	FollowUp      bool `json:"follow_up"`
	Feedback      bool `json:"feedback"`
}

func (a streamFeedbackActions) active() bool {
	return a.ProductAnswer || a.SmallTalk || a.FollowUp || a.Feedback
}

func streamActions(source feedbackSource) streamFeedbackActions {
	if source.Actions != nil {
		return *source.Actions
	}
	return streamFeedbackActions{
		ProductAnswer: source.Mode == "support", FollowUp: source.Mode != "support", Feedback: true,
	}
}

type streamFeedbackMaterial struct {
	SubscriptionID string `json:"subscription_id"`
	Kind           string `json:"kind"`
	OrganizationID string `json:"organization_id"`
	AccountID      string `json:"account_id"`
	Message        struct {
		RequestID      string `json:"request_id"`
		ConversationID string `json:"conversation_id"`
		SenderID       string `json:"sender_id"`
		MessageID      string `json:"message_id"`
		OccurredAtMS   int64  `json:"occurred_at_ms"`
		ReceivedAt     int64  `json:"received_at"`
		Text           string `json:"text"`
	} `json:"message"`
}

type streamFeedbackOrigin struct {
	SubscriptionID  string `json:"subscription_id"`
	RequestID       string `json:"request_id"`
	Private         bool   `json:"private,omitempty"`
	Organized       bool   `json:"organized,omitempty"`
	SuggestedDate   string `json:"suggested_date,omitempty"`
	ModelSuggestion bool   `json:"model_suggestion,omitempty"`
}

const desktopStreamStatusCapability = backgroundOrganizeCapability + ".status"

type desktopStreamStatus struct {
	SubscriptionID string `json:"subscription_id"`
	RequestID      string `json:"request_id"`
	FeedbackID     string `json:"feedback_id"`
	WorkItemID     string `json:"work_item_id,omitempty"`
	Pending        bool   `json:"pending"`
	Reply          bool   `json:"reply"`
}

// Project stored references only. No text, excerpts, reply body, or external IDs
// cross into Agent's desktop notification surface.
func desktopStreamStatuses(root string, subscriptions []string) ([]desktopStreamStatus, error) {
	allowed := make(map[string]bool, len(subscriptions))
	for _, id := range subscriptions {
		allowed[id] = true
	}
	file, err := readWorkItems(root)
	if err != nil {
		return nil, err
	}
	linked := feedbackLinks(file.Items)
	day := time.Now().Format(time.DateOnly)
	rows := make([]desktopStreamStatus, 0)
	for id, origin := range file.Feedback.Origins {
		if !allowed[origin.SubscriptionID] || origin.RequestID == "" {
			continue
		}
		_, exists := file.Feedback.Messages[id]
		if !exists {
			continue
		}
		row := projectFeedback(file.Feedback, id, linked[id], day)
		rows = append(rows, desktopStreamStatus{
			SubscriptionID: origin.SubscriptionID, RequestID: origin.RequestID,
			FeedbackID: id, WorkItemID: row.WorkItemID, Pending: row.Pending,
			Reply: row.NeedsReply && (row.Reply.State != "" || row.Reply.ChatDraft != ""),
		})
	}
	return rows, nil
}

// Preserve existing reference IDs. Shared groups may be read through
// several accounts, but their links and processing decisions must never mix.
func messageKeys(msg productfeedback.Message) []string {
	key := msg.Key()
	return []string{key, key + "-" + shortHash(msg.AccountID), privateFeedbackID(msg.AccountID, key)}
}

func batchMessageKeys(messages []productfeedback.Message) []string {
	var keys []string
	for _, msg := range messages {
		keys = append(keys, messageKeys(msg)...)
	}
	return keys
}

func groupFeedbackID(inbox feedbackInbox, msg productfeedback.Message) string {
	key := msg.Key()
	if old, ok := inbox.Messages[key]; ok && old.AccountID != msg.AccountID {
		return key + "-" + shortHash(msg.AccountID)
	}
	return key
}

func privateFeedbackID(account, key string) string {
	return shortHash("private-organized|" + account + "|" + key)
}

// Older manually selected excerpts used the unscoped key. Match the
// subscription and request before reusing a redacted legacy record.
func existingPrivateID(inbox feedbackInbox, id string, material *streamFeedbackMaterial) string {
	raw := productfeedback.Message{Platform: "dingtalk", OrganizationID: material.OrganizationID, ConversationID: material.Message.ConversationID, MessageID: material.Message.MessageID}
	key := raw.Key()
	if old := inbox.Origins[key]; old.Private && old.SubscriptionID == material.SubscriptionID && old.RequestID == material.Message.RequestID {
		return key
	}
	return id
}

func stageStreamFeedback(root string, material *streamFeedbackMaterial) (any, error) {
	if material == nil || material.SubscriptionID == "" ||
		(material.Kind != "group" && material.Kind != "direct") {
		return nil, errors.New("需要从实时收件箱选择消息")
	}
	msg := material.Message
	text := strings.TrimSpace(msg.Text)
	private := material.Kind == "direct"
	if msg.RequestID == "" || msg.ConversationID == "" || msg.MessageID == "" ||
		material.OrganizationID == "" || material.AccountID == "" || text == "" {
		return nil, errors.New("消息缺少来源或正文")
	}
	if private && (msg.SenderID != "" || len([]rune(text)) > 600) {
		return nil, errors.New("私聊材料只接受收件箱中明确选中的原文摘录")
	}
	message := productfeedback.Message{
		Platform: "dingtalk", OrganizationID: material.OrganizationID, AccountID: material.AccountID,
		ConversationID: msg.ConversationID, MessageID: msg.MessageID, SenderID: msg.SenderID,
		Text: clipFeedbackText(text, 8000), Title: clipFeedbackText(strings.SplitN(text, "\n", 2)[0], 100), Kind: "requirement",
	}
	if msg.OccurredAtMS > 0 {
		message.OccurredAt = time.UnixMilli(msg.OccurredAtMS).UTC().Format(time.RFC3339)
	}
	id := message.Key()
	origin := streamFeedbackOrigin{SubscriptionID: material.SubscriptionID, RequestID: msg.RequestID, Private: private}
	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	file, err := readSelected(root, workSelection{ids: messageKeys(message)})
	if err != nil {
		return nil, err
	}
	if private {
		id = existingPrivateID(file.Feedback, privateFeedbackID(material.AccountID, id), material)
	} else {
		id = groupFeedbackID(file.Feedback, message)
	}
	source, configured := file.Feedback.Sources[msg.ConversationID]
	if !private {
		if !configured {
			return nil, errors.New("请先在待办来源配置此群")
		}
		if (source.OrganizationID != "" && source.OrganizationID != material.OrganizationID) ||
			(source.AccountID != "" && source.AccountID != material.AccountID) {
			return nil, errors.New("实时接收账号与群配置不一致")
		}
	}
	if previous, ok := file.Feedback.Origins[id]; ok {
		if private && previous.Private && previous.Organized && previous.SubscriptionID == origin.SubscriptionID && previous.RequestID == origin.RequestID {
			prior := file.Feedback.Messages[id]
			if prior.Text == "" && feedbackLinks(file.Items)[id] == "" {
				prior.Text, prior.Title = text, "私聊摘录"
				file.Feedback.Messages[id] = prior
				file.Feedback.setDisposition(id, feedbackDisposition{})
				return map[string]any{"feedback_id": id, "can_analyze": false}, writeWorkItems(root, file)
			}
			if prior.Text == text {
				return map[string]any{"feedback_id": id, "can_analyze": false}, nil
			}
		}
		if !private && previous.Organized && file.Feedback.Messages[id].AccountID == material.AccountID {
			return map[string]any{"feedback_id": id, "can_analyze": false}, nil
		}
		if previous != origin || (private && file.Feedback.Messages[id].Text != text) {
			return nil, errors.New("已登记的来源或私聊摘录发生变化，请在待确认中审阅原记录")
		}
		return map[string]any{"feedback_id": id, "can_analyze": !private && streamActions(source).active()}, nil
	}
	if old, exists := file.Feedback.Messages[id]; exists {
		if private || old.AccountID != material.AccountID {
			return nil, errors.New("消息来源与已采集记录冲突")
		}
	} else {
		if private {
			message.OrganizationID, message.AccountID = "", ""
			message.ConversationID, message.MessageID = "", ""
			message.Title = "私聊摘录"
		}
		if file.Feedback.Messages == nil {
			file.Feedback.Messages = map[string]productfeedback.Message{}
		}
		file.Feedback.Messages[id] = message
	}
	if file.Feedback.Origins == nil {
		file.Feedback.Origins = map[string]streamFeedbackOrigin{}
	}
	file.Feedback.Origins[id] = origin
	if !private {
		source.OrganizationID, source.AccountID = material.OrganizationID, material.AccountID
		file.Feedback.Sources[msg.ConversationID] = source
	}
	return map[string]any{"feedback_id": id, "can_analyze": !private && streamActions(source).active()}, writeWorkItems(root, file)
}
