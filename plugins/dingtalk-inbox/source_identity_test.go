package main

import "testing"

func TestSourceIdentityByConversationAndMessage(t *testing.T) {
	rows := dedupe([]Item{
		{ID: "mention:a", ConversationID: "one", MessageID: "a"},
		{ID: "feedback:b", ConversationID: "one", MessageID: "a"},
		{ID: "mention:a", ConversationID: "two", MessageID: "a"},
		{ID: "todo:7"}, {ID: "todo:7"},
	})
	if len(rows) != 3 || rows[1].ConversationID != "two" {
		t.Fatal(rows)
	}
}
