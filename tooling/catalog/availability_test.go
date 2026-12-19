package catalog

import "testing"

func TestAvailabilityDropsRetiredLocksAndIncompletePacks(t *testing.T) {
	c := New("local/demo", "stable", "public")
	packs := []FeaturePack{{ID: "x", SkillIDs: []string{"s"}, PluginIDs: []string{"p"}}}
	c.Plugins = []map[string]any{{"plugin_id": "p"}, {"plugin_id": "old"}}
	c.Workflows = []map[string]any{
		{"workflow_id": "broken", "extension_lock": map[string]any{"dependencies": []map[string]any{{"id": "old", "required": true}}}},
		{"workflow_id": "ok", "dependencies": []map[string]any{{"id": "old", "required": false}}},
	}
	if err := c.ApplyAvailability(packs, []string{"old"}); err != nil {
		t.Fatal(err)
	}
	if len(c.FeaturePacks) != 0 || len(c.Plugins) != 1 || len(c.Workflows) != 1 || c.Workflows[0]["workflow_id"] != "ok" {
		t.Fatal(c)
	}
	c.Skills = []map[string]any{{"skill_id": "s"}}
	if err := c.ApplyAvailability(packs, nil); err != nil || len(c.FeaturePacks) != 1 {
		t.Fatal(err, c)
	}
}
