package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MrBaoquan/himind-extensions/sdk/jsonrpc"
)

// Build historical 0.37 fixtures using the original planner. These functions
// are not RPC endpoints. Historical overlap/date rejection tests stay intact.
func legacyOperation(t *testing.T, method, params string) (any, error) {
	t.Helper()
	var in input
	if err := json.Unmarshal([]byte(params), &in); err != nil {
		t.Fatal(err)
	}
	switch method {
	case "work-log.project.work.update":
		return projectWorkUpdateCap(in)
	case "work-log.item.upsert":
		return workItemUpsertCap(in)
	case "work-log.item.update":
		return workItemUpdateCap(in)
	case "work-log.plan.auto":
		return autoPlanCap(in)
	case "work-log.plan.save":
		return planSaveCap(in)
	default:
		t.Fatalf("Unexpected legacy method %s", method)
		return nil, nil
	}
}

func legacyFixture(t *testing.T, method, params string) map[string]any {
	t.Helper()
	result, err := legacyOperation(t, method, params)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err = json.Unmarshal(b, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func legacyError(t *testing.T, method, params string) string {
	t.Helper()
	_, err := legacyOperation(t, method, params)
	if err == nil {
		t.Fatalf("%s must reject invalid historical data", method)
	}
	return err.Error()
}

func TestNoLegacyMutationsFromManifestOrRPC(t *testing.T) {
	manifest, err := os.ReadFile("plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	withDataRoot(t)
	root := t.TempDir()
	for _, id := range []string{
		"work-log.item.upsert", "work-log.item.update", "work-log.item.delete", "work-log.item.references",
		"work-log.project.work.update", "work-log.plan.save", "work-log.plan.auto",
		"work-log.feedback.confirm", "work-log.feedback.handoff", "work-log.feedback.log",
		"work-log.feedback.svn.preview", "work-log.feedback.svn.inspect", "work-log.feedback.svn.follow-up",
	} {
		if strings.Contains(string(manifest), `"`+id+`"`) {
			t.Fatalf("retired capability still declared: %s", id)
		}
		request := jsonrpc.Request{Method: id, Params: []byte(`{"log_root":` + quote(root) + `}`)}
		result, rpcErr := handle(request)
		if result != nil || rpcErr == nil || !strings.Contains(rpcErr.Message, "只读") {
			t.Fatalf("did not explicitly reject %s: %v %v", id, result, rpcErr)
		}
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatalf("legacy writes created files: %v %v", files, err)
	}
}

func TestReadonlyHistoryAndArchiveAcrossMigration(t *testing.T) {
	withDataRoot(t)
	root := storeFixture(t, 9)
	file, err := readWorkItems(root)
	if err != nil {
		t.Fatal(err)
	}
	file.Feedback.Archived = map[string]bool{"m002": true}
	file.Items[0].LegacyDiagnosis = "原始记录"
	saved := buildFeedbackHandoff(file.Feedback, file.Items[0], feedbackInput{Route: "conversation"}, "")
	if !strings.Contains(saved.Draft, "SVN 诊断记录：\n原始记录") {
		t.Fatal("legacy handoff format changed")
	}
	file.Items[0].FeedbackHandoffs = map[string]feedbackHandoff{"conversation": saved, "mission": {Draft: "旧草稿"}}
	if err = writeWorkItems(root, file); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "result.txt")
	if err = os.WriteFile(path, []byte("result"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = saveWorkItemReferences(input{LogRoot: root, WorkItemID: "task", ResultPath: path}); err != nil {
		t.Fatal(err)
	}
	params := `{"log_root":` + quote(root) + `}`
	check := func(archived bool) {
		t.Helper()
		result := call(t, "work-log.item.list", params)
		items := result["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("missing historical task: %v", result)
		}
		item := items[0].(map[string]any)
		if item["id"] != "task" || item["status"] != "todo" || item["svn_diagnosis"] != "原始记录" ||
			item["source_time"] != file.Feedback.Messages["m005"].OccurredAt || item["stale_handoffs"].([]any)[0] != "mission" ||
			item["result_paths"].([]any)[0] != path {
			t.Fatalf("history or source link changed: %v", item)
		}
		out := queryFixture(t, root, feedbackInput{View: "references", FeedbackIDs: []string{"m002", "m005"}})
		rows := out["feedback"].([]feedbackRow)
		if len(rows) != 2 || rows[0].Archived != archived || rows[0].Pending == archived || !rows[0].NeedsReply ||
			rows[0].Reply.Text != "测试草稿" || rows[1].WorkItemID != "task" || rows[1].Pending {
			t.Fatalf("archive projection or reply changed: %+v", rows)
		}
		wantPending := 6
		if archived {
			wantPending--
		}
		if counts := out["counts"].(map[string]int); counts["pending"] != wantPending || counts["replies"] != 1 {
			t.Fatalf("queue indexes out of sync: %v", counts)
		}
	}
	check(true)
	before := changeStore(t, root, "migrate")
	check(true)
	for _, id := range []string{"work-log.item.update", "work-log.feedback.confirm", "work-log.feedback.handoff", "work-log.plan.auto"} {
		result, rpcErr := handle(jsonrpc.Request{Method: id, Params: []byte(params)})
		if result != nil || rpcErr == nil || !strings.Contains(rpcErr.Message, "只读") {
			t.Fatalf("historical write was not rejected: %s", id)
		}
	}
	if after, err := inspectWorkStorage(root); err != nil || after.Revision != before.Revision {
		t.Fatalf("read-only RPC changed storage: %v %v", after, err)
	}
	if _, err = triageFeedback(root, feedbackInput{Operation: "restore", FeedbackIDs: []string{"m002"}}); err != nil {
		t.Fatal(err)
	}
	check(false)
	if _, err = archiveSource(root, "m002"); err != nil {
		t.Fatal(err)
	}
	check(true)
	changeStore(t, root, "rollback")
	check(true)
}
