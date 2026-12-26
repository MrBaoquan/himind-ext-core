package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/MrBaoquan/himind-extensions/internal/productfeedback"
)

// A decision applies only to the task candidate. Reply review has its own lifecycle.
type feedbackDisposition struct {
	State string `json:"state"`
	Until string `json:"until,omitempty"`
}

func (inbox *feedbackInbox) setDisposition(id string, decision feedbackDisposition) {
	// New decisions supersede the 0.38 archive flag, including on restore.
	delete(inbox.Archived, id)
	if decision.State == "" {
		delete(inbox.Triage, id)
		return
	}
	if inbox.Triage == nil {
		inbox.Triage = map[string]feedbackDisposition{}
	}
	inbox.Triage[id] = decision
}

func feedbackLinks(items []workItem) map[string]string {
	linked := map[string]string{}
	for _, item := range items {
		for _, id := range item.FeedbackIDs {
			linked[id] = item.ID
		}
	}
	return linked
}

type feedbackRow struct {
	productfeedback.Message
	ID          string                `json:"id"`
	WorkItemID  string                `json:"work_item_id,omitempty"`
	Mode        string                `json:"mode,omitempty"`
	Reply       supportReply          `json:"reply,omitzero"`
	Private     bool                  `json:"private_material,omitempty"`
	Origin      *streamFeedbackOrigin `json:"stream_origin,omitempty"`
	Pending     bool                  `json:"pending"`
	Archived    bool                  `json:"archived,omitempty"`
	NeedsReply  bool                  `json:"needs_reply"`
	Disposition string                `json:"disposition,omitempty"`
	RemindOn    string                `json:"remind_on,omitempty"`
}

func projectFeedback(inbox feedbackInbox, id, linked, day string) feedbackRow {
	message, origin := inbox.Messages[id], inbox.Origins[id]
	mode := inbox.Sources[message.ConversationID].Mode
	if origin.Organized || origin.Private {
		mode = "project"
	} else if origin.RequestID != "" {
		mode = "support"
	}
	row := feedbackRow{Message: message, ID: id, WorkItemID: linked, Mode: mode, Reply: inbox.Replies[id], Private: origin.Private}
	if origin.RequestID != "" {
		row.Origin = &origin
	}
	if mark := inbox.Triage[id]; linked == "" && (mark.State == "dismissed" || (mark.State == "later" && mark.Until > day)) {
		row.Disposition, row.RemindOn = mark.State, mark.Until
	}
	row.Archived = inbox.Archived[id] || inbox.Triage[id].State == "dismissed"
	if row.Archived && linked == "" {
		row.Disposition, row.RemindOn = "dismissed", ""
	}
	row.Pending = linked == "" && row.Disposition == "" && (mode != "support" || message.Kind == "bug" || row.Reply.Promoted)
	row.NeedsReply = mode == "support" && message.ReplyState != "quoted_reply" && row.Reply.State != "sent" && row.Reply.State != "no_reply"
	return row
}

func historyCandidate(row feedbackRow) bool {
	if !row.Pending || row.NeedsReply || row.WorkItemID != "" || row.Mode == "support" || !reflect.ValueOf(row.Reply).IsZero() {
		return false
	}
	if row.Origin != nil && (row.Origin.ModelSuggestion || row.Origin.SuggestedDate != "") {
		return false
	}
	if row.Private {
		return row.Origin != nil && row.Origin.Organized && row.Title == "私聊待确认" && row.Text == ""
	}
	return row.Kind != "bug" && mentionReceipt.MatchString(strings.TrimSpace(dingMentionPrefix.ReplaceAllString(row.Text, "")))
}

func feedbackSearch(m productfeedback.Message, sources map[string]feedbackSource, draft, query string) bool {
	return strings.Contains(strings.ToLower(strings.Join([]string{m.Title, m.Text, m.Conversation, m.Sender, sources[m.ConversationID].Label, draft}, " ")), query)
}

func addFeedbackCounts(counts map[string]int, row feedbackRow, reply bool, delta int) {
	counts["records"] += delta
	if row.Pending {
		counts["pending"] += delta
	}
	if reply {
		counts["replies"] += delta
	}
	if reply || row.Pending {
		counts["queue"] += delta
	}
	if row.Disposition == "later" {
		counts["later"] += delta
	}
	if !reply && historyCandidate(row) {
		counts["history"] += delta
	}
}

func triageFeedback(root string, in feedbackInput) (any, error) {
	ids := appendUniqueStrings(nil, trimList(in.FeedbackIDs)...)
	if len(ids) == 0 || len(in.FeedbackIDs) > 200 || (in.Operation == "dismiss_history" && len(ids) > 50) {
		return nil, errors.New("请选择 1 到 200 条消息，历史整理每批最多 50 条")
	}
	today := time.Now().Format(time.DateOnly)
	var decision feedbackDisposition
	switch in.Operation {
	case "dismiss", "dismiss_history":
		decision.State = "dismissed"
	case "snooze":
		if !validDate(in.Date) || in.Date <= today {
			return nil, errors.New("请指定今天之后的提醒日期")
		}
		decision = feedbackDisposition{State: "later", Until: in.Date}
	case "restore":
	default:
		return nil, errors.New("未知的消息整理操作")
	}
	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	file, err := readSelected(root, workSelection{ids: ids})
	if err != nil {
		return nil, err
	}
	linked := feedbackLinks(file.Items)
	for _, id := range ids {
		if _, ok := file.Feedback.Messages[id]; !ok || linked[id] != "" {
			return nil, errors.New("消息不存在或已关联待办，请刷新后重试")
		}
		row := projectFeedback(file.Feedback, id, "", today)
		if in.Operation == "dismiss_history" && !historyCandidate(row) {
			return nil, errors.New("候选内容已改变，请重新预览后再整理")
		}
		if in.Operation != "restore" && !row.Pending {
			return nil, errors.New("消息已处理或仅需回复，请刷新后重试")
		}
		file.Feedback.setDisposition(id, decision)
	}
	return map[string]any{"count": len(ids)}, writeWorkItems(root, file)
}

// Join the Agent's recent receipt window with persisted messages by origin.
// These references are request-scoped. Do not copy host text into local storage.
type inboxStreamRef struct {
	SubscriptionID string `json:"subscription_id"`
	RequestID      string `json:"request_id"`
	OccurredAt     string `json:"occurred_at"`
	Draft          bool   `json:"draft"`
	Matches        bool   `json:"matches"`
}

func normalizedStamp(value string) string {
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05.000000000Z")
}

type feedbackPosition struct{ Stamp, ID string }

func (p feedbackPosition) before(next feedbackPosition) bool {
	if p.Stamp != next.Stamp {
		return p.Stamp > next.Stamp
	}
	return p.ID < next.ID
}

// Keep the RPC and rendered page bounded even if old local archives are large.
// Cursor ordering survives removal of the last row of the preceding page.
func queryFeedback(root string, in feedbackInput) (any, error) {
	legacy := in.View == ""
	if legacy {
		in.View = "records"
	}
	switch in.View {
	case "storage":
		return inspectWorkStorage(root)
	case "summary", "sources", "records", "pending", "replies", "queue", "later", "history":
	case "references":
		if len(in.FeedbackIDs) == 0 || len(in.FeedbackIDs) > 200 {
			return nil, errors.New("请选择 1 到 200 条来源")
		}
	default:
		return nil, errors.New("未知的收件箱视图")
	}
	var cursor feedbackPosition
	if in.Cursor != "" {
		buf, err := base64.RawURLEncoding.DecodeString(in.Cursor)
		if err != nil || json.Unmarshal(buf, &cursor) != nil || cursor.ID == "" {
			return nil, errors.New("分页位置无效，请重新打开收件箱")
		}
	}
	if len(in.StreamRefs) > 500 {
		return nil, errors.New("实时消息索引超出查询上限")
	}
	day := time.Now().Format(time.DateOnly)
	file, err := readSelected(root, workSelection{page: &in, cursor: cursor, day: day})
	if err != nil {
		return nil, err
	}
	inbox := file.Feedback
	if in.View == "sources" {
		return map[string]any{"sources": inbox.Sources, "articles": inbox.Articles}, nil
	}
	counts := file.remaining
	if counts == nil {
		counts = map[string]int{"pending": 0, "replies": 0, "queue": 0, "later": 0, "records": 0, "history": 0}
	}
	out := map[string]any{"counts": counts}
	linked := feedbackLinks(file.Items)
	query := strings.ToLower(strings.TrimSpace(in.Query))
	wanted := map[string]bool{}
	for _, id := range in.FeedbackIDs {
		wanted[id] = true
	}
	streams := map[[2]string]int{}
	for i, ref := range in.StreamRefs {
		if ref.SubscriptionID != "" && ref.RequestID != "" {
			streams[[2]string{ref.SubscriptionID, ref.RequestID}] = i
		}
	}
	indexes := map[string]int{}
	var matches []feedbackPosition
	for id := range inbox.Messages {
		row := projectFeedback(inbox, id, linked[id], day)
		reply, streamMatch := row.NeedsReply, false
		if origin := row.Origin; origin != nil {
			key := [2]string{origin.SubscriptionID, origin.RequestID}
			if idx, ok := streams[key]; ok {
				delete(streams, key)
				indexes[id] = idx
				reply = reply || in.StreamRefs[idx].Draft
				streamMatch = in.StreamRefs[idx].Matches
			}
		}
		queue, later := row.Pending || reply, row.Disposition == "later"
		addFeedbackCounts(counts, row, reply, 1)
		if in.View == "summary" || (in.View == "history" && (reply || !historyCandidate(row))) || (in.View == "queue" && !queue) || (in.View == "pending" && !row.Pending) ||
			(in.View == "replies" && !reply) || (in.View == "later" && !later) || (in.View == "references" && !wanted[id]) {
			continue
		}
		pos := feedbackPosition{normalizedStamp(row.OccurredAt), id}
		if cursor.ID != "" && !cursor.before(pos) {
			continue
		}
		if query != "" && !streamMatch && !feedbackSearch(row.Message, inbox.Sources, row.Reply.ChatDraft, query) {
			continue
		}
		matches = append(matches, pos)
	}
	for key, idx := range streams {
		ref := in.StreamRefs[idx]
		counts["records"]++
		if ref.Draft {
			counts["replies"]++
			counts["queue"]++
		}
		if in.View != "records" && !((in.View == "queue" || in.View == "replies") && ref.Draft) {
			continue
		}
		if query != "" && !ref.Matches {
			continue
		}
		pos := feedbackPosition{normalizedStamp(ref.OccurredAt), "live:" + shortHash(key[0]+"\x00"+key[1])}
		if cursor.ID != "" && !cursor.before(pos) {
			continue
		}
		indexes[pos.ID] = idx
		matches = append(matches, pos)
	}
	if in.View == "summary" {
		return out, nil
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].before(matches[j]) })
	limit := in.Limit
	if limit <= 0 || limit > 50 {
		limit = 50
	}
	rows := make([]feedbackRow, 0, limit)
	size := 0
	live := []int{}
	for i, pos := range matches {
		var encoded []byte
		var row feedbackRow
		_, stored := inbox.Messages[pos.ID]
		if stored {
			row = projectFeedback(inbox, pos.ID, linked[pos.ID], day)
			encoded, err = json.Marshal(row)
			if err != nil {
				return nil, err
			}
		}
		if i >= limit || (i > 0 && size+len(encoded) > 448*1024) {
			buf, _ := json.Marshal(matches[i-1])
			out["next_cursor"] = base64.RawURLEncoding.EncodeToString(buf)
			break
		}
		if idx, ok := indexes[pos.ID]; ok {
			live = append(live, idx)
		}
		if stored {
			rows = append(rows, row)
		}
		size += len(encoded)
	}
	out["storage_bytes"] = workStorageSize(root, file)
	out["live_indexes"] = live
	out["feedback"] = rows
	if legacy || in.View == "records" {
		out["sources"] = inbox.Sources
	} else if in.View != "references" {
		sources := map[string]feedbackSource{}
		for _, r := range rows {
			if source, ok := inbox.Sources[r.ConversationID]; ok {
				sources[r.ConversationID] = source
			}
		}
		out["sources"] = sources
	}
	if legacy {
		items := []workItem{}
		for _, item := range file.Items {
			if len(item.FeedbackIDs) > 0 {
				items = append(items, item)
			}
		}
		out["items"], out["articles"] = items, inbox.Articles
	}
	return out, nil
}
