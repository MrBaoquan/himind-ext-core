package workflowproject

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// Exercise the actual package roots used for local candidate creation. A valid
// step graph alone cannot detect a missing plugin lock or an inverted guard.
func TestDailyWorkflowContracts(t *testing.T) {
	for _, tc := range []struct{ workflow, plugin, input, report, exit string }{
		{"tech-radar", "tech-radar", "tech-radar-snapshot", "tech-radar.report", "published"},
		{"daily-work-log", "work-log", "session-summary-input", "work-log.report.render", "reported"},
	} {
		t.Run(tc.workflow, func(t *testing.T) {
			m, err := Build(filepath.Join("..", "..", "workflows", tc.workflow))
			if err != nil {
				t.Fatal(err)
			}
			if m.DefaultEntrypoint != "collect" || m.DefaultExitpoint != tc.exit {
				t.Fatal("a scheduled run must go from collection through reporting")
			}
			if !slices.ContainsFunc(m.Dependencies.Plugins, func(p DependencyRef) bool {
				return p.Required && p.ID == "com.himind."+tc.plugin && p.MinVersion != ""
			}) {
				t.Fatal("missing required, versioned plugin")
			}
			raw, err := os.ReadFile(filepath.Join("..", "..", "plugins", tc.plugin, "plugin.json"))
			if err != nil {
				t.Fatal(err)
			}
			var provider struct{ Capabilities []struct{ ID string } }
			if err := json.Unmarshal(raw, &provider); err != nil {
				t.Fatal(err)
			}
			steps := map[string]Step{}
			var ai, report int
			for _, s := range m.Steps {
				steps[s.ID] = s
				if s.Runtime != nil {
					ai++
					r := s.Runtime
					if r.Provider != "himind.ai-service" || r.ToolPolicy != "none" || r.AllowNetwork == nil || !*r.AllowNetwork ||
						r.ResultSchema == "" || !slices.Equal(r.InputArtifacts, []string{tc.input}) || s.OnFailure != "continue" {
						t.Fatalf("%s must isolate inference and allow deterministic reporting", s.ID)
					}
					continue
				}
				if !slices.ContainsFunc(provider.Capabilities, func(c struct{ ID string }) bool { return c.ID == s.CapabilityID }) {
					t.Fatalf("missing capability %s", s.CapabilityID)
				}
				if s.CapabilityID == tc.report {
					report++
				}
				if s.CapabilityID != "work-log.report.aggregate" && s.OnFailure == "continue" {
					t.Fatalf("cannot ignore a failure in %s", s.ID)
				}
			}
			if ai != 1 || report != 1 {
				t.Fatalf("inference steps %d, report steps %d", ai, report)
			}
			if tc.plugin != "work-log" {
				return
			}
			exists := map[string]any{"operator": "exists", "path": "steps.WL-SUMMARIZE.entries"}
			missing := map[string]any{"operator": "not", "conditions": []any{exists}}
			for _, test := range []struct {
				id, source string
				condition  map[string]any
			}{
				{"WL-FACTS", "WL-COLLECT", missing}, {"WL-WRITE", "WL-SUMMARIZE", exists},
			} {
				s := steps[test.id]
				if s.CapabilityID != "work-log.entry.upsert" || s.Input["entries_step"] != test.source ||
					!reflect.DeepEqual(test.condition, s.When) || s.Input["overwrite"] == true {
					t.Fatalf("unsafe or overlapping log write %s", test.id)
				}
			}
			if steps["WL-REPORT"].Input["period"] != "daily" || steps["WL-AGGREGATE"].Input["force"] != false {
				t.Fatal("unexpected reporting scope")
			}
		})
	}
}
