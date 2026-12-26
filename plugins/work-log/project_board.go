package main

import (
	"sort"
	"strings"
	"time"
)

// projectBoardCap 返回「当前工作台」所需的聚合视图。
func projectBoardCap(in input) (any, error) {
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return nil, err
	}
	pf, err := readProjects(root)
	if err != nil {
		return nil, err
	}
	stats, err := collectProjectStats(root, pf)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	today := now.Format("2006-01-02")
	weekStart := weekStartDate(now)
	recentDays := recentDaysFor(in)

	projects := make([]map[string]any, 0, len(pf.Projects))
	attention := make([]map[string]any, 0)
	type candidate struct {
		project project
		work    projectWork
		stat    *projectEntryStat
		current bool
	}
	candidates := make([]candidate, 0, len(pf.Projects))
	summary := map[string]int{
		"current": 0, "recent": 0, "history": 0, "other": 0, "done_recent": 0,
		"planned": 0, "in_progress": 0, "blocked": 0, "review": 0, "blocked_current": 0,
		"paused": 0, "done": 0, "done_this_week": 0, "minutes_this_week": 0,
	}

	for _, p := range pf.Projects {
		if strings.EqualFold(p.Status, "archived") {
			continue
		}
		stat := stats.Stats[p.ID]
		work := projectWorkFor(p, stat, now, recentDays)
		item := projectBoardItem(p, work, stat, now, recentDays)
		projects = append(projects, item)
		isCurrent := item["is_current"] == true
		candidates = append(candidates, candidate{project: p, work: work, stat: stat, current: isCurrent})
		if isCurrent {
			summary["current"]++
			switch work.State {
			case workStatePlanned:
				summary["planned"]++
			case workStateInProgress:
				summary["in_progress"]++
			case workStateBlocked:
				summary["blocked"]++
				summary["blocked_current"]++
			case workStateReview:
				summary["review"]++
			case workStatePaused:
				summary["paused"]++
			}
		} else if item["is_other"] == true {
			summary["other"]++
		}
		if item["is_done_recent"] == true {
			summary["done_recent"]++
		}
		if work.State == workStateDone {
			summary["done"]++
			if work.CompletedAt != "" {
				if t, ok := parseTimeAny(work.CompletedAt); ok && !t.Before(weekStart) {
					summary["done_this_week"]++
				}
			} else if stat != nil && stat.last >= weekStart.Format("2006-01-02") {
				summary["done_this_week"]++
			}
		}
		if stat != nil {
			summary["minutes_this_week"] += stat.minutes7d
		}

		if isCurrent {
			reasons := make([]string, 0, 3)
			if work.State == workStateBlocked {
				reasons = append(reasons, "blocked")
			}
			if item["stale"] == true {
				reasons = append(reasons, "stale")
			}
			if item["overdue"] == true {
				reasons = append(reasons, "overdue")
			}
			if len(reasons) > 0 {
				attention = append(attention, map[string]any{
					"project_id":  p.ID,
					"name":        p.Name,
					"priority":    work.Priority,
					"state":       work.State,
					"reasons":     reasons,
					"days":        item["days_since_activity"],
					"target_date": work.TargetDate,
				})
			}
		}
	}

	projectGroupRank := func(item map[string]any) int {
		if item["is_current"] == true {
			return 0
		}
		if item["activity_bucket"] == "planned" {
			return 1
		}
		if item["is_other"] == true {
			return 2
		}
		if item["is_done_recent"] == true {
			return 3
		}
		return 4
	}
	sort.SliceStable(projects, func(i, j int) bool {
		left, right := projects[i], projects[j]
		lg, rg := projectGroupRank(left), projectGroupRank(right)
		if lg != rg {
			return lg < rg
		}
		ls, rs := stateRank(mapStr(left, "state")), stateRank(mapStr(right, "state"))
		if ls != rs {
			return ls < rs
		}
		lp, rp := priorityRank(mapStr(left, "priority")), priorityRank(mapStr(right, "priority"))
		if lp != rp {
			return lp < rp
		}
		lt, rt := mapStr(left, "target_date"), mapStr(right, "target_date")
		if lt != rt {
			if lt == "" {
				return false
			}
			if rt == "" {
				return true
			}
			return lt < rt
		}
		return mapStr(left, "last_date") > mapStr(right, "last_date")
	})

	sort.SliceStable(attention, func(i, j int) bool {
		lp, rp := priorityRank(mapStr(attention[i], "priority")), priorityRank(mapStr(attention[j], "priority"))
		if lp != rp {
			return lp < rp
		}
		return mapStr(attention[i], "name") < mapStr(attention[j], "name")
	})

	focusCandidates := make([]candidate, 0, len(candidates))
	for _, c := range candidates {
		if !c.current {
			continue
		}
		switch c.work.State {
		case workStateInProgress, workStateBlocked, workStateReview:
			focusCandidates = append(focusCandidates, c)
		}
	}
	if len(focusCandidates) == 0 {
		for _, c := range candidates {
			if c.current && c.work.State == workStatePlanned && (c.work.Priority == priorityP0 || c.work.Priority == priorityP1) {
				focusCandidates = append(focusCandidates, c)
			}
		}
	}
	sort.SliceStable(focusCandidates, func(i, j int) bool {
		lp, rp := priorityRank(focusCandidates[i].work.Priority), priorityRank(focusCandidates[j].work.Priority)
		if lp != rp {
			return lp < rp
		}
		ls, rs := stateRank(focusCandidates[i].work.State), stateRank(focusCandidates[j].work.State)
		if ls != rs {
			return ls < rs
		}
		lt, rt := focusCandidates[i].work.TargetDate, focusCandidates[j].work.TargetDate
		if lt != rt {
			if lt == "" {
				return false
			}
			if rt == "" {
				return true
			}
			return lt < rt
		}
		li, ri := "", ""
		if focusCandidates[i].stat != nil {
			li = focusCandidates[i].stat.last
		}
		if focusCandidates[j].stat != nil {
			ri = focusCandidates[j].stat.last
		}
		return li > ri
	})
	focus := make([]string, 0, 3)
	for _, c := range focusCandidates {
		if len(focus) >= 3 {
			break
		}
		focus = append(focus, c.project.ID)
	}

	currentProjects := make([]map[string]any, 0)
	plannedProjects := make([]map[string]any, 0)
	recentProjects := make([]map[string]any, 0)
	doneProjects := make([]map[string]any, 0)
	historyCount := 0
	for _, item := range projects {
		switch mapStr(item, "activity_bucket") {
		case "current":
			currentProjects = append(currentProjects, item)
		case "planned":
			plannedProjects = append(plannedProjects, item)
		case "recent":
			recentProjects = append(recentProjects, item)
		case "done":
			if item["is_done_recent"] == true {
				doneProjects = append(doneProjects, item)
			} else {
				historyCount++
			}
		default:
			historyCount++
		}
	}
	summary["current"] = len(currentProjects)
	summary["planned"] = len(plannedProjects)
	summary["recent"] = len(recentProjects)
	summary["done_recent"] = len(doneProjects)
	summary["history"] = historyCount
	summary["other"] = len(recentProjects) + historyCount

	return map[string]any{
		"log_root":      root,
		"date":          today,
		"recent_days":   recentDays,
		"summary":       summary,
		"focus":         focus,
		"attention":     attention,
		"current":       currentProjects,
		"planned":       plannedProjects,
		"recent":        recentProjects,
		"done":          doneProjects,
		"history_count": historyCount,
		"projects":      projects,
		"unmatched":     unmatchedList(stats.Unmatched),
	}, nil
}

func unmatchedList(unmatched map[string]int) []map[string]any {
	out := make([]map[string]any, 0, len(unmatched))
	for name, count := range unmatched {
		out = append(out, map[string]any{"name": name, "entry_count": count})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if mapInt(out[i]["entry_count"]) != mapInt(out[j]["entry_count"]) {
			return mapInt(out[i]["entry_count"]) > mapInt(out[j]["entry_count"])
		}
		return mapStr(out[i], "name") < mapStr(out[j], "name")
	})
	return out
}
