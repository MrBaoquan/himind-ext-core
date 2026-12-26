package main

import (
	"encoding/json"
	"os"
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
		"work-log.feedback.confirm", "work-log.feedback.handoff", "work-log.feedback.log", "work-log.feedback.svn.follow-up",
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
