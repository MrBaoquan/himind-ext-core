package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/MrBaoquan/himind-extensions/internal/productfeedback"
)

func queryFixture(t *testing.T, root string, in feedbackInput) map[string]any {
	t.Helper()
	value, err := feedbackAction("work-log.feedback.list", root, in)
	if err != nil {
		t.Fatal(err)
	}
	return value.(map[string]any)
}

func TestTriageKeepsRepliesAndLinkedTasksIndependent(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HIMIND_PLUGIN_SETTINGS_FILE", root+"/settings.json")
	now := time.Now()
	tomorrow := now.AddDate(0, 0, 1).Format(time.DateOnly)
	file := workItemsFile{Feedback: feedbackInbox{
		Messages: map[string]productfeedback.Message{"bug": {ConversationID: "support", Kind: "bug", Title: "登录故障", OccurredAt: "2026-01-01T02:00:00Z"}},
		Origins:  map[string]streamFeedbackOrigin{"bug": {SubscriptionID: "sub", RequestID: "request"}},
		Replies:  map[string]supportReply{"bug": {State: "draft"}},
	}}
	if err := writeWorkItems(root, file); err != nil {
		t.Fatal(err)
	}
	decide := func(op, date string, ids ...string) error {
		_, err := feedbackAction("work-log.feedback.triage", root, feedbackInput{Operation: op, FeedbackIDs: ids, Date: date})
		return err
	}
	check := func(pending, later int) {
		t.Helper()
		summary := queryFixture(t, root, feedbackInput{View: "summary", StreamRefs: []inboxStreamRef{{"sub", "request", "", true, true}, {"sub", "other", "", true, true}}})
		counts := summary["counts"].(map[string]int)
		if counts["pending"] != pending || counts["later"] != later || counts["queue"] != 2 || counts["replies"] != 2 || len(summary) != 1 {
			t.Fatalf("unexpected summary %+v", summary)
		}
		rows, err := desktopStreamStatuses(root, []string{"sub"})
		if err != nil || len(rows) != 1 || !rows[0].Reply || rows[0].Pending != (pending == 1) {
			t.Fatalf("desktop statuses: %+v %v", rows, err)
		}
	}
	if decide("dismiss", "", "bug", "gone") == nil || decide("snooze", now.Format(time.DateOnly), "bug") == nil {
		t.Fatal("invalid or partial decision accepted")
	}
	check(1, 0)
	if err := decide("snooze", tomorrow, "bug"); err != nil {
		t.Fatal(err)
	}
	check(0, 1)
	saved, err := readWorkItems(root)
	if err != nil || !projectFeedback(saved.Feedback, "bug", "", tomorrow).Pending {
		t.Fatalf("reminder did not expire: %v", err)
	}
	if err := decide("restore", "", "bug"); err != nil {
		t.Fatal(err)
	}
	if err := decide("dismiss", "", "bug"); err != nil {
		t.Fatal(err)
	}
	check(0, 0)
	if err := decide("restore", "", "bug"); err != nil {
		t.Fatal(err)
	}
	check(1, 0)
	in := feedbackInput{FeedbackIDs: []string{"bug"}, Unassigned: true, Title: "修复登录", Kind: "bug", ScheduledFor: tomorrow, DueDate: tomorrow, Priority: "P0"}
	result, err := confirmFeedback(root, in)
	if err != nil {
		t.Fatal(err)
	}
	item := result.(workItem)
	if item.DueDate != tomorrow || item.ScheduledFor != tomorrow || item.Priority != "P0" {
		t.Fatalf("lost scheduling fields: %+v", item)
	}
	if _, err = confirmFeedback(root, in); err != nil {
		t.Fatal(err)
	}
	if decide("dismiss", "", "bug") == nil {
		t.Fatal("linked feedback accepted a stale decision")
	}
	check(0, 0)
	if _, err := workItemDeleteCap(input{LogRoot: root, WorkItemID: item.ID}); err != nil {
		t.Fatal(err)
	}
	check(0, 0)
	if err := decide("restore", "", "bug"); err != nil {
		t.Fatal(err)
	}
	check(1, 0)
}

func TestTriageDoesNotDuplicateDirectOrCrossAccountMessages(t *testing.T) {
	root := t.TempDir()
	m := streamFeedbackMaterial{SubscriptionID: "sub", Kind: "group", OrganizationID: "org", AccountID: "a"}
	m.Message.ConversationID, m.Message.MessageID, m.Message.SenderID, m.Message.RequestID = "group", "msg", "peer", "r1"
	m.Message.OccurredAtMS = time.Now().UnixMilli()
	m.Message.ReceivedAt = time.Now().Unix()
	organize := func() map[string]any {
		t.Helper()
		value, err := organizeChannelMessage(root, &m)
		if err != nil {
			t.Fatal(err)
		}
		return value.(map[string]any)
	}
	m.Message.Text = "@小王 收到，谢谢！"
	if organize()["state"] != "record_only" {
		t.Fatal("ack created a task candidate")
	}
	m.Message.Text = "收到，谢谢，请检查清单"
	first := organize()["feedback_id"]
	m.AccountID, m.SubscriptionID, m.Message.RequestID = "b", "sub-b", "r2"
	second := organize()["feedback_id"]
	if first == nil || second == nil || first == second {
		t.Fatal("two accounts collided")
	}
	m.Kind = "direct"
	m.Message.MessageID, m.Message.RequestID = "private", "private-r"
	m.Message.Text = "午饭吃什么"
	if organize()["state"] != "record_only" {
		t.Fatal("idle private message was copied")
	}
	m.Message.Text = "今天请核对演示资料"
	id := organize()["feedback_id"]
	excerpt := m
	excerpt.Message.SenderID = ""
	excerpt.Message.Text = "核对演示资料"
	staged, err := stageStreamFeedback(root, &excerpt)
	if err != nil || staged.(map[string]any)["feedback_id"] != id {
		t.Fatalf("duplicate private registration: %+v %v", staged, err)
	}
	if organize()["feedback_id"] != id {
		t.Fatal("replay changed identity")
	}
	file, err := readWorkItems(root)
	if err != nil || len(file.Feedback.Messages) != 3 {
		t.Fatalf("unexpected copies: %v, %v", len(file.Feedback.Messages), err)
	}
	msg := file.Feedback.Messages[id.(string)]
	if msg.Text != excerpt.Message.Text || msg.AccountID != "" || msg.SenderID != "" || msg.ConversationID != "" {
		t.Fatal("private excerpt was replaced or exposed metadata")
	}
}

func TestFeedbackWindowAndCursor(t *testing.T) {
	root := t.TempDir()
	f := workItemsFile{Feedback: feedbackInbox{Messages: map[string]productfeedback.Message{}}}
	for i := range 122 {
		id := fmt.Sprintf("msg-%03d", i)
		f.Feedback.Messages[id] = productfeedback.Message{Title: id, OccurredAt: "2026-12-01T03:00:00Z", Text: strings.Repeat("待核对", 2500)}
	}
	if err := writeWorkItems(root, f); err != nil {
		t.Fatal(err)
	}
	in := feedbackInput{View: "pending", Limit: 500}
	seen := map[string]bool{}
	for {
		out := queryFixture(t, root, in)
		buf, _ := json.Marshal(out)
		page := out["feedback"].([]feedbackRow)
		if len(page) > 50 || len(page) == 0 || len(buf) > 512*1024 {
			t.Fatalf("oversize page: %d messages, %d bytes", len(page), len(buf))
		}
		for _, r := range page {
			if seen[r.ID] {
				t.Fatalf("repeated on next page: %s", r.ID)
			}
			seen[r.ID] = true
		}
		in.Cursor, _ = out["next_cursor"].(string)
		if in.Cursor == "" {
			break
		}
	}
	if len(seen) != 122 {
		t.Fatalf("lost rows: %d", len(seen))
	}
	out := queryFixture(t, root, feedbackInput{View: "pending", Query: "MSG-120"})
	if rows := out["feedback"].([]feedbackRow); len(rows) != 1 || rows[0].ID != "msg-120" {
		t.Fatal("query was applied after paging")
	}
	if _, err := queryFeedback(root, feedbackInput{View: "pending", Cursor: "bad"}); err == nil {
		t.Fatal("malformed cursor accepted")
	}
}

func TestWorkItemBlockerDoesNotRequirePerson(t *testing.T) {
	item := workItem{Title: "调试", Status: "blocked", WaitingFor: "等待硬件到货"}
	if _, err := normalizeWorkItem(t.TempDir(), &projectsFile{}, item, time.Now().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	item.WaitingFor = ""
	if _, err := normalizeWorkItem(t.TempDir(), &projectsFile{}, item, time.Now().Format(time.RFC3339)); err == nil {
		t.Fatal("missing reason accepted")
	}
}
