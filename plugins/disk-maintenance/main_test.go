package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MrBaoquan/himind-extensions/sdk/jsonrpc"
)

func TestCleanupRequiresExplicitPreviewAndConfirmation(t *testing.T) {
	for _, params := range []string{
		`{}`,
		`{"groups":["nvidia"],"as_of":1,"plan_id":"invalid","confirmed":true}`,
		`{"groups":["C:\\\\Users"],"as_of":1,"confirmed":true}`,
		`{"groups":["nvidia","nvidia"]}`,
	} {
		_, err := handle(jsonrpc.Request{Method: prefix + "delete", Params: []byte(params)})
		if err == nil {
			t.Fatalf("apply accepted invalid parameters: %s", params)
		}
	}
}

func TestSizeTreeReportsObservedDirectory(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "sample")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "file.bin"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	watched := map[string]row{strings.ToLower(child): {Name: "sample", Path: child}}
	var result scanResult
	bytes, err := sizeTree(root, 0, watched, &result)
	if err != nil || bytes != 4 || len(result.Review) != 1 || result.Review[0].Bytes != 4 {
		t.Fatalf("unexpected scan: bytes=%d report=%+v error=%v", bytes, result, err)
	}
}
