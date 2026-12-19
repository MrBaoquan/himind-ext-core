package catalog

import (
	"encoding/json"
	"fmt"
)

// Index eligibility is separate from ownership in extensions.json. Never rewrite
// a published artifact, signature or lock to make an old release installable.
func (c *Catalog) ApplyAvailability(packs []FeaturePack, retired []string) error {
	type dependency struct {
		ID       string `json:"id"`
		Required *bool  `json:"required"`
	}
	type snapshot struct {
		Dependencies []dependency `json:"dependencies"`
	}
	removed := map[string]bool{}
	for _, id := range retired {
		removed[id] = true
	}
	available := map[string]bool{}
	for kind, rows := range map[string]*[]map[string]interface{}{"plugin": &c.Plugins, "skill": &c.Skills, "workflow": &c.Workflows} {
		kept := make([]map[string]interface{}, 0, len(*rows))
		for _, row := range *rows {
			id := IDOf(kind, row)
			if removed[id] {
				continue
			}
			var meta struct {
				Dependencies []dependency `json:"dependencies"`
				Lock         snapshot     `json:"extension_lock"`
			}
			raw, err := json.Marshal(row)
			if err != nil {
				return err
			}
			if err = json.Unmarshal(raw, &meta); err != nil {
				return fmt.Errorf("%s dependencies: %w", id, err)
			}
			blocked := false
			for _, d := range append(meta.Dependencies, meta.Lock.Dependencies...) {
				if removed[d.ID] && (d.Required == nil || *d.Required) {
					blocked = true
					break
				}
			}
			if blocked {
				continue
			}
			kept = append(kept, row)
			available[kind+":"+id] = true
		}
		*rows = kept
	}
	c.FeaturePacks = []FeaturePack{}
	for _, pack := range packs {
		ready := len(pack.PluginIDs)+len(pack.SkillIDs) > 0
		for _, id := range pack.PluginIDs {
			ready = ready && available["plugin:"+id]
		}
		for _, id := range pack.SkillIDs {
			ready = ready && available["skill:"+id]
		}
		if ready {
			c.FeaturePacks = append(c.FeaturePacks, pack)
		}
	}
	c.RefreshGeneration()
	return nil
}
