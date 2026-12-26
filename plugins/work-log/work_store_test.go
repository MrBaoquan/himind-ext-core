package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/MrBaoquan/himind-extensions/internal/productfeedback"
)

func storeFixture(t *testing.T, n int) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "个人工作台 #1")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HIMIND_PLUGIN_SETTINGS_FILE", root+"/settings.json")
	f := workItemsFile{Feedback: feedbackInbox{Messages: map[string]productfeedback.Message{}, Origins: map[string]streamFeedbackOrigin{}, Replies: map[string]supportReply{}}}
	for i := range n {
		id := fmt.Sprintf("m%03d", i)
		msg := productfeedback.Message{ConversationID: "group", AccountID: "a", OrganizationID: "o", Title: id, Text: "请核对" + id, Kind: "follow_up", OccurredAt: "2026-01-15T00:00:00Z"}
		origin := streamFeedbackOrigin{SubscriptionID: "s", RequestID: id, Organized: true}
		switch i {
		case 0:
			msg.Title = "私聊待确认"
			msg.Text = ""
			origin.Private = true
		case 1:
			msg.Text = "@我 收到，谢谢！"
		case 2:
			msg.Kind = "bug"
			origin.Organized = false
			f.Feedback.Replies[id] = supportReply{State: "draft", Text: "测试草稿"}
		case 3:
			f.Feedback.setDisposition(id, feedbackDisposition{State: "later", Until: "2999-12-01"})
		case 4:
			f.Feedback.setDisposition(id, feedbackDisposition{State: "dismissed"})
		case 5:
			f.Items = []workItem{{ID: "task", Title: "保留来源", Status: "todo", FeedbackIDs: []string{id}}}
		}
		f.Feedback.Messages[id] = msg
		f.Feedback.Origins[id] = origin
	}
	if err := writeWorkItems(root, f); err != nil {
		t.Fatal(err)
	}
	return root
}

func changeStore(t *testing.T, root, op string) storagePreview {
	t.Helper()
	preview, err := inspectWorkStorage(root)
	if err != nil {
		t.Fatal(err)
	}
	result, err := switchWorkStorage(root, feedbackInput{Operation: op, Confirmed: true, Revision: preview.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if result.Format == preview.Format || result.Revision != preview.Revision || result.Backup == "" {
		t.Fatalf("bad format transition %+v", result)
	}
	return result
}

func TestWorkStorageCompression(t *testing.T) {
	var codec feedbackCodec
	for _, body := range []string{"short", strings.Repeat("用户已确认的来源", 1500), strings.Repeat("核对交付结果", 1300)} {
		value := storedFeedback{Message: productfeedback.Message{Text: body}}
		encoded, err := codec.encode(value)
		if err != nil {
			t.Fatal(err)
		}
		if len(body) > 1000 && len(encoded) > len(body)/2 {
			t.Fatal("large body not compressed")
		}
		var decoded storedFeedback
		if err = codec.decode(encoded, &decoded); err != nil || !reflect.DeepEqual(value, decoded) {
			t.Fatal("codec lost data", err)
		}
	}
	if err := codec.decode([]byte{1, 2}, &storedFeedback{}); err == nil {
		t.Fatal("invalid message accepted")
	}
}

func TestWorkStorageMigrationParity(t *testing.T) {
	root := storeFixture(t, 132)
	refs := []inboxStreamRef{{"s", "m002", "", true, true}, {"s", "m100", "", true, false}, {"s", "other", "2026-01-16T00:00:00Z", true, true}}
	inputs := []feedbackInput{{View: "summary", StreamRefs: refs}, {View: "history"}, {View: "records", StreamRefs: refs}, {View: "pending", Query: "M12"}, {View: "replies", StreamRefs: refs}, {View: "queue", StreamRefs: refs}, {View: "later"}, {View: "sources"}, {View: "references", FeedbackIDs: []string{"m001", "m130"}}}
	read := func() []string {
		var got []string
		for _, in := range inputs {
			for {
				page := queryFixture(t, root, in)
				delete(page, "storage_bytes")
				buf, err := json.Marshal(page)
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, string(buf))
				if in.Cursor, _ = page["next_cursor"].(string); in.Cursor == "" {
					break
				}
			}
		}
		return got
	}
	before := read()
	migration := changeStore(t, root, "migrate")
	if migration.Linked != 1 || migration.Messages != 132 || migration.Replies != 1 {
		t.Fatal(migration)
	}
	after := read()
	if !reflect.DeepEqual(before, after) {
		for i := range before {
			if i >= len(after) || before[i] != after[i] {
				t.Fatalf("page %d changed across migration", i)
			}
		}
	}
	if _, err := triageFeedback(root, feedbackInput{Operation: "dismiss_history", FeedbackIDs: []string{"m000", "m002"}}); err == nil {
		t.Fatal("included a real bug in bulk dismissal")
	}
	if _, err := triageFeedback(root, feedbackInput{Operation: "dismiss_history", FeedbackIDs: []string{"m000", "m001"}}); err != nil {
		t.Fatal(err)
	}
	check := queryFixture(t, root, feedbackInput{View: "summary"})["counts"].(map[string]int)
	if check["history"] != 0 || check["replies"] != 1 || check["pending"] != 127 {
		t.Fatal(check)
	}
	if _, err := confirmFeedback(root, feedbackInput{FeedbackIDs: []string{"m030"}, Title: "新任务", Priority: "P0", Kind: "follow_up", Unassigned: true}); err != nil {
		t.Fatal(err)
	}
	result := changeStore(t, root, "rollback")
	if result.Linked != 2 || result.Decisions != 4 || result.Messages != 132 {
		t.Fatal(result)
	}
	file, err := readWorkItems(root)
	if err != nil || len(file.Items) != 2 || file.Feedback.Replies["m002"].Text != "测试草稿" || file.Feedback.Messages["m120"].Text != "请核对m120" {
		t.Fatalf("lost untouched or recently updated record: %v", err)
	}
}

func TestWorkStorageBackupRestoreAndReplay(t *testing.T) {
	root := storeFixture(t, 20)
	migration := changeStore(t, root, "migrate")
	m := streamFeedbackMaterial{Kind: "group", SubscriptionID: "s", AccountID: "a", OrganizationID: "o"}
	m.Message.ConversationID, m.Message.SenderID, m.Message.MessageID, m.Message.RequestID = "group", "sender", "new", "request"
	m.Message.Text = "请核对周报"
	m.Message.OccurredAtMS = time.Now().UnixMilli()
	m.Message.ReceivedAt = time.Now().Unix()
	for range 2 {
		if _, err := organizeChannelMessage(root, &m); err != nil {
			t.Fatal(err)
		}
	}
	changed, err := inspectWorkStorage(root)
	if err != nil || changed.Messages != 21 {
		t.Fatalf("stream replay %+v %v", changed, err)
	}
	if _, err := switchWorkStorage(root, feedbackInput{Confirmed: true, Operation: "rollback", Revision: migration.Revision}); err == nil {
		t.Fatal("accepted stale preview")
	}
	backup, _, _, err := writeBackupArchive(root)
	if err != nil {
		t.Fatal(err)
	}
	restore := func(dir, archive string, want storagePreview, format string) {
		t.Helper()
		if _, err := archiveRestoreCap(input{LogRoot: dir, BackupPath: archive}); err != nil {
			t.Fatal(err)
		}
		result, err := inspectWorkStorage(dir)
		if err != nil || result.Revision != want.Revision || result.Format != format {
			t.Fatalf("restore failed %+v %v", result, err)
		}
	}
	restore(root, migration.Backup, migration, "sqlite")
	restore(root, backup, changed, "sqlite")
	restore(t.TempDir(), backup, changed, "json")
}

func TestWorkStorageInterruptedImportAndMissingDB(t *testing.T) {
	root := storeFixture(t, 10)
	f, err := readWorkItems(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = importWorkDatabase(root, f, []byte("invalid snapshot")); err == nil {
		t.Fatal("bad import accepted")
	}
	if meta, err := inspectWorkStorage(root); err != nil || meta.Format != "json" {
		t.Fatal("original library changed")
	}
	migration := changeStore(t, root, "migrate")
	f, err = readWorkItems(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(filepath.Join(root, f.database), filepath.Join(root, "held.sqlite")); err != nil {
		t.Fatal(err)
	}
	if _, err = readWorkItems(root); err == nil {
		t.Fatal("missing store opened as empty")
	}
	if _, err = archiveRestoreCap(input{LogRoot: root, BackupPath: migration.Backup}); err != nil {
		t.Fatal(err)
	}
	if restored, err := inspectWorkStorage(root); err != nil || restored.Revision != migration.Revision || restored.Format != "sqlite" {
		t.Fatalf("recovery: %+v %v", restored, err)
	}
	if _, err := databaseMarker([]byte(`["work-log.sqlite.v1","../outside.sqlite"]`)); err == nil {
		t.Fatal("accepted foreign filename")
	}
	if _, err := decodeSnapshot([]byte(`{"schema_version":"work-log-work-items.v1","extra":1}`)); err == nil {
		t.Fatal("unknown fields silently discarded")
	}
}
