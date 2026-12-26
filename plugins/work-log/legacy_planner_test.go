package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Fixture builders for historical records. Excluded from production binaries.
func nextStepID(projectID, text string) string {
	return "ns-" + shortHash(strings.TrimSpace(projectID)+"|"+strings.TrimSpace(text))
}

func normalizeNextSteps(projectID string, steps []nextStep, now string) []nextStep {
	out := make([]nextStep, 0, len(steps))
	seen := map[string]bool{}
	for _, step := range steps {
		text := strings.TrimSpace(step.Text)
		if text == "" {
			continue
		}
		id := strings.TrimSpace(step.ID)
		if id == "" {
			id = nextStepID(projectID, text)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		due := strings.TrimSpace(step.Due)
		if due != "" && !validDate(due) {
			due = ""
		}
		createdAt := strings.TrimSpace(step.CreatedAt)
		if createdAt == "" {
			createdAt = now
		}
		completedAt := strings.TrimSpace(step.CompletedAt)
		if step.Done {
			if completedAt == "" {
				completedAt = now
			}
		} else {
			completedAt = ""
		}
		source := strings.TrimSpace(step.Source)
		if source == "" {
			source = "manual"
		}
		out = append(out, nextStep{
			ID:          id,
			Text:        text,
			Done:        step.Done,
			Due:         due,
			Source:      source,
			CreatedAt:   createdAt,
			CompletedAt: completedAt,
		})
	}
	return out
}

func nextStepsFromPatch(projectID string, value any, now string) []nextStep {
	arr, ok := value.([]any)
	if !ok {
		if raw, ok := value.([]nextStep); ok {
			return normalizeNextSteps(projectID, raw, now)
		}
		return []nextStep{}
	}
	steps := make([]nextStep, 0, len(arr))
	for _, node := range arr {
		switch item := node.(type) {
		case string:
			steps = append(steps, nextStep{Text: item})
		case map[string]any:
			steps = append(steps, nextStep{
				ID:          mapStr(item, "id"),
				Text:        firstNonEmpty(mapStr(item, "text"), mapStr(item, "title")),
				Done:        mapBool(item, "done"),
				Due:         mapStr(item, "due"),
				Source:      mapStr(item, "source"),
				CreatedAt:   mapStr(item, "created_at"),
				CompletedAt: mapStr(item, "completed_at"),
			})
		}
	}
	return normalizeNextSteps(projectID, steps, now)
}

func mapBool(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	switch v := m[key].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true") || strings.TrimSpace(v) == "1"
	case float64:
		return v != 0
	case int:
		return v != 0
	default:
		return false
	}
}

// projectWorkUpdateCap 用 patch 语义更新项目工作状态；只改显式传入的字段。
func projectWorkUpdateCap(in input) (any, error) {
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return nil, err
	}
	if len(in.Patch) == 0 {
		return nil, errors.New("patch 不能为空：请至少提供一个要修改的字段")
	}
	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()

	pf, err := readProjects(root)
	if err != nil {
		return nil, err
	}
	index, err := projectIndexForReference(pf, in.ProjectID, firstNonEmpty(in.ProjectName, in.Project))
	if err != nil {
		return nil, err
	}

	stats, err := collectProjectStats(root, pf)
	if err != nil {
		return nil, err
	}
	p := &pf.Projects[index]
	work := projectWorkFor(*p, stats.Stats[p.ID], time.Now(), recentDaysFor(in))
	now := time.Now().Format(time.RFC3339)
	stateProvided := false
	progressProvided := false
	stateValue := work.State

	for key, raw := range in.Patch {
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "state", "work_state":
			value := strings.TrimSpace(asText(raw))
			if !validWorkState(value) {
				return nil, errors.New("无效的项目状态：" + value)
			}
			work.State = value
			stateValue = value
			stateProvided = true
		case "priority":
			value := strings.ToUpper(strings.TrimSpace(asText(raw)))
			if !validPriority(value) {
				return nil, errors.New("无效的优先级：" + value)
			}
			work.Priority = value
		case "progress":
			value := asInt(raw)
			if value < 0 {
				value = 0
			}
			if value > 100 {
				value = 100
			}
			work.Progress = value
			progressProvided = true
		case "goal":
			work.Goal = strings.TrimSpace(asText(raw))
		case "target_date":
			value := strings.TrimSpace(asText(raw))
			if value != "" && !validDate(value) {
				return nil, errors.New("target_date 必须是 YYYY-MM-DD")
			}
			work.TargetDate = value
		case "blockers":
			work.Blockers = trimList(asTextList(raw))
		case "next_steps":
			work.NextSteps = nextStepsFromPatch(p.ID, raw, now)
		case "completion_summary":
			work.CompletionSummary = strings.TrimSpace(asText(raw))
		case "completed_at":
			value := strings.TrimSpace(asText(raw))
			if value != "" {
				if _, ok := parseTimeAny(value); !ok {
					return nil, errors.New("completed_at 不是合法时间")
				}
			}
			work.CompletedAt = value
		default:
			return nil, errors.New("不支持的字段：" + key)
		}
	}

	if stateProvided {
		if stateValue == workStateDone {
			if strings.TrimSpace(work.CompletedAt) == "" {
				work.CompletedAt = now
			}
			if !progressProvided {
				work.Progress = 100
			}
		} else {
			work.CompletedAt = ""
			work.CompletionSummary = ""
		}
	}
	work.State = stateValue
	work.Priority = normalizePriority(work.Priority)
	work.NextSteps = normalizeNextSteps(p.ID, work.NextSteps, now)
	work.Blockers = nonNilStrings(work.Blockers)
	work.UpdatedAt = now
	p.Work = work
	p.UpdatedAt = now
	if err := writeProjects(root, pf); err != nil {
		return nil, err
	}
	return map[string]any{
		"log_root": root,
		"project":  *p,
		"work":     work,
	}, nil
}

func writePlan(root string, plan dailyPlan) error {
	if err := os.MkdirAll(filepath.Join(root, "plans"), 0o755); err != nil {
		return fmt.Errorf("计划目录创建失败：%w", err)
	}
	plan.SchemaVersion = planSchemaVersion
	payload, err := jsonMarshalIndent(plan)
	if err != nil {
		return errors.New("计划序列化失败")
	}
	if err := writeFileAtomic(planPath(root, plan.Date), append(payload, '\n')); err != nil {
		return fmt.Errorf("计划写入失败：%w", err)
	}
	return nil
}

func planSaveCap(in input) (any, error) {
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return nil, err
	}
	if in.Plan == nil {
		return nil, errors.New("需要 plan")
	}
	plan := *in.Plan
	if strings.TrimSpace(plan.Date) == "" {
		plan.Date = strings.TrimSpace(in.Date)
	}
	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if existing, err := readPlan(root, normalizeDate(plan.Date)); err == nil && existing.Revision > plan.Revision {
		plan.Revision = existing.Revision
	}
	normalized, validation := normalizePlan(root, plan, true)
	normalized.SchemaVersion = planSchemaVersion
	if len(validation.Errors) > 0 {
		return nil, errors.New(strings.Join(validation.Errors, "；"))
	}
	for _, warning := range validation.Warnings {
		found := false
		for _, risk := range normalized.Risks {
			if risk.Message == warning {
				found = true
				break
			}
		}
		if !found {
			normalized.Risks = append(normalized.Risks, planRisk{Level: "warning", Message: warning})
		}
	}
	if err := writePlan(root, normalized); err != nil {
		return nil, err
	}
	return map[string]any{
		"log_root": root,
		"plan":     normalized,
		"warnings": validation.Warnings,
	}, nil
}

func jsonMarshalIndent(value any) ([]byte, error) {
	return json.MarshalIndent(value, "", "  ")
}
