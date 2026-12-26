package main

import (
	"testing"

	"github.com/MrBaoquan/himind-extensions/internal/productfeedback"
)

func TestSourceAckPreservesReplyAndLegacyHistory(t *testing.T) {
	root := t.TempDir()
	message := productfeedback.Message{ConversationID: "room", OrganizationID: "org", AccountID: "alice", MessageID: "message", Platform: "dingtalk", Kind: "bug", Title: "trigger"}
	id := message.Key()
	file := workItemsFile{Items: []workItem{{ID: "wi-legacy", Title: "Historical", Status: "done"}}, Feedback: feedbackInbox{
		Messages: map[string]productfeedback.Message{id: message},
		Origins:  map[string]streamFeedbackOrigin{id: {SubscriptionID: "sub", RequestID: "req"}},
		Replies:  map[string]supportReply{id: {State: "draft", Text: "review me"}},
	}}
	if err := writeWorkItems(root, file); err != nil {
		t.Fatal(err)
	}
	if _, err := archiveSource(root, "missing"); err == nil {
		t.Fatal("accepted unknown message")
	}
	for _, want := range []bool{true, false, false} {
		rows, err := desktopStreamStatuses(root, []string{"sub"})
		if err != nil || len(rows) != 1 || rows[0].Pending != want || !rows[0].Reply || rows[0].WorkItemID != "" {
			t.Fatalf("unexpected projection: %v %v", rows, err)
		}
		if _, err = feedbackAction("work-log.feedback.archive", root, feedbackInput{FeedbackID: id}); err != nil {
			t.Fatal(err)
		}
	}
	after, err := readWorkItems(root)
	if err != nil || len(after.Items) != 1 || after.Items[0].Status != "done" || after.Feedback.Messages[id].MessageID != "message" || after.Feedback.Replies[id].Text != "review me" {
		t.Fatalf("source ACK changed facts: %v %v", after, err)
	}
}
