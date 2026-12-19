package workflowproject

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRuntimeArtifactContract(t *testing.T) {
	for _, slug := range []string{"media-kit-production", "video-to-motion"} {
		t.Run(slug, func(t *testing.T) {
			m, err := Build(filepath.Join("..", "..", "workflows", slug))
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for idx := range m.Steps {
				s := &m.Steps[idx]
				if s.Runtime == nil {
					continue
				}
				if !s.ApprovalRequired || s.Runtime.OutputArtifact == "" {
					t.Fatalf("%s missing gate or output", s.ID)
				}
				if !found {
					s.Runtime.OutputArtifact = "unknown-artifact"
					found = true
				}
			}
			if !found {
				t.Fatal("no producer")
			}
			if err := validateManifest(m, nil); err == nil || !strings.Contains(err.Error(), "output_artifact") {
				t.Fatalf("expected contract rejection, got %v", err)
			}
		})
	}
}
