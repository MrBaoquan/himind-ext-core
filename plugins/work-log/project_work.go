package main

import (
	"sort"
	"strings"
	"time"
)

// 本文件实现项目工作状态（当前工作台）：优先级、目标、下一步、阻塞、完成，
// 以及基于日志的最近活动/本周投入等派生信号。
//
// 设计原则：
//   - 日志是事实，项目工作状态是意图；不根据日志文本自动判定完成。
//   - Status 仍表示登记生命周期（active/archived）；
//     Work.State 表示工作状态（planned/in_progress/blocked/review/done/paused）。

const (
	workStatePlanned    = "planned"
	workStateInProgress = "in_progress"
	workStateBlocked    = "blocked"
	workStateReview     = "review"
	workStateDone       = "done"
	workStatePaused     = "paused"
	workStateDormant    = "dormant"

	priorityP0 = "P0"
	priorityP1 = "P1"
	priorityP2 = "P2"
	priorityP3 = "P3"

	stagePlanning    = "planning"
	stageDesign      = "design"
	stageDevelopment = "development"
	stageIntegration = "integration"
	stageTesting     = "testing"
	stageAcceptance  = "acceptance"
	stageDelivery    = "delivery"
	stageMaintenance = "maintenance"
	stageDone        = "done"
	stageUnknown     = "unknown"
)

type projectWork struct {
	State             string     `json:"state"`
	Priority          string     `json:"priority"`
	Progress          int        `json:"progress,omitempty"`
	Goal              string     `json:"goal,omitempty"`
	TargetDate        string     `json:"target_date,omitempty"`
	NextSteps         []nextStep `json:"next_steps"`
	Blockers          []string   `json:"blockers"`
	CompletedAt       string     `json:"completed_at,omitempty"`
	CompletionSummary string     `json:"completion_summary,omitempty"`
	UpdatedAt         string     `json:"updated_at,omitempty"`
}

type nextStep struct {
	ID          string `json:"id"`
	Text        string `json:"text"`
	Done        bool   `json:"done"`
	Due         string `json:"due,omitempty"`
	Source      string `json:"source,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	CompletedAt string `json:"completed_at,omitempty"`
}

type projectEntryStat struct {
	count      int
	days       map[string]struct{}
	first      string
	last       string
	lastTitle  string
	minutes7d  int
	minutes30d int
	recent     []entry
}

type projectStatsResult struct {
	Stats     map[string]*projectEntryStat
	Unmatched map[string]int
	Pending   []entry
}

func validWorkState(value string) bool {
	switch strings.TrimSpace(value) {
	case workStatePlanned, workStateInProgress, workStateBlocked, workStateReview, workStateDone, workStatePaused, workStateDormant:
		return true
	default:
		return false
	}
}

func validPriority(value string) bool {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case priorityP0, priorityP1, priorityP2, priorityP3:
		return true
	default:
		return false
	}
}

func normalizePriority(value string) string {
	value = strings.ToUpper(strings.TrimSpace(value))
	if validPriority(value) {
		return value
	}
	return priorityP2
}

// projectWorkFor 返回带默认值的项目工作状态。默认值只在读取时派生，不强制落盘；
// 用户第一次修改时会随项目一起持久化。
func projectWorkFor(p project, stat *projectEntryStat, now time.Time, recentDays int) projectWork {
	work := p.Work
	if strings.TrimSpace(work.State) == "" || !validWorkState(work.State) {
		if p.Status == "archived" {
			work.State = workStatePaused
		} else if stat != nil && stat.count > 0 {
			if recentDays <= 0 {
				recentDays = 14
			}
			if daysSinceDate(stat.last, now) >= 0 && daysSinceDate(stat.last, now) <= recentDays {
				work.State = workStateInProgress
			} else {
				work.State = workStateDormant
			}
		} else {
			work.State = workStatePlanned
		}
	}
	if work.State == workStateDormant && stat != nil && stat.count > 0 && recentDays > 0 && daysSinceDate(stat.last, now) >= 0 && daysSinceDate(stat.last, now) <= recentDays {
		work.State = workStateInProgress
	}
	if strings.TrimSpace(work.Priority) == "" || !validPriority(work.Priority) {
		work.Priority = priorityP2
	}
	work.Priority = normalizePriority(work.Priority)
	if work.NextSteps == nil {
		work.NextSteps = []nextStep{}
	}
	if work.Blockers == nil {
		work.Blockers = []string{}
	}
	if strings.TrimSpace(work.UpdatedAt) == "" {
		work.UpdatedAt = p.UpdatedAt
	}
	if work.State == workStateDone && work.Progress == 0 {
		work.Progress = 100
	}
	return work
}

// collectProjectStats 扫描全部日志，按规范项目名汇总条目数与近期工时。
func collectProjectStats(root string, projects projectsFile) (projectStatsResult, error) {
	result := projectStatsResult{
		Stats:     map[string]*projectEntryStat{},
		Unmatched: map[string]int{},
	}
	entries, err := collectEntries(root, "0000-01-01", "9999-12-31")
	if err != nil {
		return result, err
	}
	agentNames := map[string]string{}
	for _, project := range projects.Projects {
		agentNames[project.ID] = project.Name
	}
	now := time.Now()
	today := now.Format("2006-01-02")
	sevenAgo := now.AddDate(0, 0, -6).Format("2006-01-02")
	thirtyAgo := now.AddDate(0, 0, -29).Format("2006-01-02")
	for _, item := range entries {
		canonical := agentNames[strings.TrimSpace(item.ProjectID)]
		if canonical == "" {
			result.Pending = append(result.Pending, item)
			continue
		}
		stat := result.Stats[item.ProjectID]
		if stat == nil {
			stat = &projectEntryStat{days: map[string]struct{}{}}
			result.Stats[item.ProjectID] = stat
		}
		stat.count++
		stat.days[item.Date] = struct{}{}
		if stat.first == "" || item.Date < stat.first {
			stat.first = item.Date
		}
		if item.Date > stat.last {
			stat.last = item.Date
			stat.lastTitle = item.Title
		}
		if item.Date >= sevenAgo && item.Date <= today {
			stat.minutes7d += entryMinutes(item)
		}
		if item.Date >= thirtyAgo && item.Date <= today {
			stat.minutes30d += entryMinutes(item)
		}
		stat.recent = append(stat.recent, item)
	}
	for _, stat := range result.Stats {
		sort.SliceStable(stat.recent, func(i, j int) bool {
			if stat.recent[i].Date != stat.recent[j].Date {
				return stat.recent[i].Date > stat.recent[j].Date
			}
			// 同一天内按真实时刻倒序：不同来源记录的时间戳时区不一致，字符串比较会排错。
			if order, ok := compareStamps(stat.recent[i].StartedAt, stat.recent[j].StartedAt); ok {
				return order > 0
			}
			return stat.recent[i].StartedAt > stat.recent[j].StartedAt
		})
		if len(stat.recent) > 30 {
			stat.recent = stat.recent[:30]
		}
	}
	return result, nil
}

func parseDateOnly(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("2006-01-02", value, time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func daysSinceDate(date string, now time.Time) int {
	t, ok := parseDateOnly(date)
	if !ok {
		return -1
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	last := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, now.Location())
	return int(today.Sub(last).Hours() / 24)
}

func weekStartDate(now time.Time) time.Time {
	weekday := int(now.Weekday())
	if weekday == 0 {
		weekday = 7
	}
	start := now.AddDate(0, 0, -(weekday - 1))
	return time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())
}

func parseTimeAny(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func stateRank(state string) int {
	switch state {
	case workStateBlocked:
		return 0
	case workStateInProgress:
		return 1
	case workStateReview:
		return 2
	case workStatePlanned:
		return 3
	case workStatePaused:
		return 4
	case workStateDormant:
		return 5
	case workStateDone:
		return 6
	default:
		return 7
	}
}

func priorityRank(priority string) int {
	switch normalizePriority(priority) {
	case priorityP0:
		return 0
	case priorityP1:
		return 1
	case priorityP2:
		return 2
	case priorityP3:
		return 3
	default:
		return 4
	}
}

var projectStageOrder = []string{
	stagePlanning, stageDesign, stageDevelopment, stageIntegration,
	stageTesting, stageAcceptance, stageDelivery, stageMaintenance,
}

var projectStageLabels = map[string]string{
	stagePlanning:    "规划",
	stageDesign:      "设计",
	stageDevelopment: "开发",
	stageIntegration: "联调",
	stageTesting:     "测试",
	stageAcceptance:  "验收",
	stageDelivery:    "交付",
	stageMaintenance: "维护",
	stageDone:        "已完成",
	stageUnknown:     "未判断",
}

var projectStageKeywords = map[string][]string{
	stagePlanning:    {"调研", "需求", "规划", "立项", "可行性", "竞品", "评估", "方案"},
	stageDesign:      {"设计", "原型", "交互", "视觉", "ui", "ue", "架构", "样式"},
	stageDevelopment: {"开发", "实现", "编码", "接口", "功能", "修复", "重构", "优化", "代码"},
	stageIntegration: {"联调", "集成", "对接", "打通", "部署", "环境", "配置"},
	stageTesting:     {"测试", "用例", "回归", "验证", "缺陷", "bug", "qa", "自测"},
	stageAcceptance:  {"验收", "评审", "确认", "演示", "试运行", "初验", "终验"},
	stageDelivery:    {"上线", "发布", "交付", "投产", "迁移", "结项", "上线成功"},
	stageMaintenance: {"运维", "维护", "监控", "告警", "巡检", "支持", "问题处理"},
}

func projectStageLabel(stage string) string {
	if label, ok := projectStageLabels[stage]; ok {
		return label
	}
	return stage
}

func stageIndex(stage string) int {
	for i, item := range projectStageOrder {
		if item == stage {
			return i
		}
	}
	if stage == stageDone {
		return len(projectStageOrder)
	}
	return 0
}

func stageBaseProgress(stage string) int {
	switch stage {
	case stagePlanning:
		return 10
	case stageDesign:
		return 25
	case stageDevelopment:
		return 50
	case stageIntegration:
		return 65
	case stageTesting:
		return 80
	case stageAcceptance:
		return 90
	case stageDelivery:
		return 95
	case stageMaintenance:
		return 85
	case stageDone:
		return 100
	default:
		return 20
	}
}

func clampInt(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func addStageText(scores map[string]int, text string, weight int) {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" || weight <= 0 {
		return
	}
	for stage, keywords := range projectStageKeywords {
		for _, keyword := range keywords {
			if strings.Contains(lower, strings.ToLower(keyword)) {
				scores[stage] += weight
			}
		}
	}
}

// inferProjectStage 用最近日志文本与下一步推断项目阶段。它只做确定性启发式，
// 结果带置信度，用户可随时在项目工作状态里覆盖。
func inferProjectStage(p project, work projectWork, stat *projectEntryStat, now time.Time) (string, string) {
	switch work.State {
	case workStateDone:
		return stageDone, "high"
	case workStateReview:
		return stageAcceptance, "high"
	case workStatePlanned:
		return stagePlanning, "high"
	}
	scores := map[string]int{}
	if stat != nil {
		for _, item := range stat.recent {
			weight := 1
			if daysSinceDate(item.Date, now) <= 14 {
				weight = 2
			}
			addStageText(scores, item.Title, weight*2)
			addStageText(scores, item.Summary, weight*2)
			addStageText(scores, strings.Join(item.Outcomes, " "), weight*2)
			addStageText(scores, strings.Join(item.Next, " "), weight)
			addStageText(scores, strings.Join(item.Blockers, " "), weight)
			addStageText(scores, item.Feature, weight)
			addStageText(scores, strings.Join(item.Tags, " "), weight)
		}
	}
	for _, step := range work.NextSteps {
		if !step.Done {
			addStageText(scores, step.Text, 2)
		}
	}
	best := stageUnknown
	bestScore := 0
	for _, stage := range projectStageOrder {
		score := scores[stage]
		if score > bestScore || (score == bestScore && score > 0 && stageIndex(stage) > stageIndex(best)) {
			best = stage
			bestScore = score
		}
	}
	if bestScore == 0 {
		if work.State == workStateBlocked || p.Kind == "交付项目" || p.Kind == "平台产品" {
			return stageDevelopment, "low"
		}
		return stageUnknown, "low"
	}
	confidence := "low"
	if bestScore >= 6 {
		confidence = "high"
	} else if bestScore >= 3 {
		confidence = "medium"
	}
	return best, confidence
}

func inferProjectProgress(p project, work projectWork, stat *projectEntryStat, stage string, now time.Time) (int, string, string) {
	if work.State == workStateDone {
		return 100, "state", "high"
	}
	if work.Progress > 0 {
		return clampInt(work.Progress, 0, 100), "manual", "high"
	}
	base := stageBaseProgress(stage)
	stepPct, hasSteps := projectPlanCompletion(work)
	if hasSteps {
		if stepPct >= 100 {
			base = 95
		} else if stepPct > 0 {
			base = int(float64(base)*0.3 + float64(stepPct)*0.7)
		}
		confidence := "medium"
		if len(work.NextSteps) >= 3 {
			confidence = "high"
		}
		return clampInt(base, 5, 95), "next_steps", confidence
	}
	if stat != nil {
		recentCount := 0
		for _, item := range stat.recent {
			if daysSinceDate(item.Date, now) >= 0 && daysSinceDate(item.Date, now) <= 14 {
				recentCount++
			}
		}
		if recentCount >= 5 {
			base += 5
		}
		if recentCount >= 10 {
			base += 5
		}
	}
	if work.State == workStateReview {
		base = maxInt(base, 85)
	}
	if work.State == workStatePlanned {
		base = minInt(base, 15)
	}
	return clampInt(base, 5, 95), "stage", "low"
}

func recentDaysFor(in input) int {
	days := 14
	if in.RecentDays != nil && *in.RecentDays > 0 {
		days = *in.RecentDays
	}
	if days > 365 {
		days = 365
	}
	return days
}

func isRecentDate(date string, now time.Time, recentDays int) bool {
	days := daysSinceDate(date, now)
	return days >= 0 && days <= recentDays
}
func projectPlanCompletion(work projectWork) (int, bool) {
	if len(work.NextSteps) == 0 {
		return 0, false
	}
	done := 0
	for _, step := range work.NextSteps {
		if step.Done {
			done++
		}
	}
	return int(float64(done) / float64(len(work.NextSteps)) * 100), true
}

func isPlannedActive(p project, work projectWork, now time.Time) bool {
	if work.State != workStatePlanned {
		return false
	}
	if len(work.NextSteps) > 0 {
		return true
	}
	if work.Priority == priorityP0 || work.Priority == priorityP1 {
		return true
	}
	if target, ok := parseDateOnly(work.TargetDate); ok {
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		if !target.Before(today) {
			return true
		}
	}
	if updated, ok := parseTimeAny(firstNonEmpty(work.UpdatedAt, p.UpdatedAt)); ok {
		return !updated.Before(now.AddDate(0, 0, -30))
	}
	return false
}
func projectBoardItem(p project, work projectWork, stat *projectEntryStat, now time.Time, recentDays int) map[string]any {
	daysSince := -1
	lastDate := ""
	lastTitle := ""
	entryCount, activeDays, minutes7d, minutes30d := 0, 0, 0, 0
	if stat != nil {
		lastDate = stat.last
		lastTitle = stat.lastTitle
		entryCount = stat.count
		activeDays = len(stat.days)
		minutes7d = stat.minutes7d
		minutes30d = stat.minutes30d
		daysSince = daysSinceDate(stat.last, now)
	}
	planCompletion, hasPlan := projectPlanCompletion(work)
	recent := isRecentDate(lastDate, now, recentDays)
	updatedRecently := false
	if updated, ok := parseTimeAny(firstNonEmpty(work.UpdatedAt, p.UpdatedAt)); ok {
		updatedRecently = !updated.Before(now.AddDate(0, 0, -recentDays))
	}
	activeState := work.State == workStateInProgress || work.State == workStateBlocked || work.State == workStateReview
	isCurrent := (recent || updatedRecently) && activeState
	isOther := !isCurrent && work.State != workStateDone
	plannedActive := isPlannedActive(p, work, now)
	activityBucket := "history"
	if work.State == workStateDone {
		activityBucket = "done"
	} else if isCurrent {
		activityBucket = "current"
	} else if plannedActive {
		activityBucket = "planned"
	} else if isOther && daysSince >= 0 && daysSince <= recentDays*2 {
		activityBucket = "recent"
	}
	doneRecent := false
	if work.State == workStateDone {
		if work.CompletedAt != "" {
			if completed, ok := parseTimeAny(work.CompletedAt); ok {
				doneRecent = !completed.Before(now.AddDate(0, 0, -30))
			}
		}
		if !doneRecent && lastDate != "" {
			doneRecent = isRecentDate(lastDate, now, 30)
		}
	}
	stage, stageConfidence := inferProjectStage(p, work, stat, now)
	progress, progressSource, progressConfidence := inferProjectProgress(p, work, stat, stage, now)
	stale := isCurrent && (work.State == workStateInProgress || work.State == workStateReview) && daysSince > 7
	overdue := false
	if work.TargetDate != "" && work.State != workStateDone {
		if target, ok := parseDateOnly(work.TargetDate); ok {
			today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
			overdue = target.Before(today)
		}
	}
	return map[string]any{
		"id":                  p.ID,
		"parent_id":           p.ParentID,
		"name":                p.Name,
		"description":         p.Description,
		"status":              p.Status,
		"color":               p.Color,
		"kind":                p.Kind,
		"source":              p.Source,
		"paths":               pathsToMaps(p.Paths),
		"created_at":          p.CreatedAt,
		"updated_at":          p.UpdatedAt,
		"work":                work,
		"state":               work.State,
		"priority":            work.Priority,
		"manual_progress":     work.Progress,
		"progress":            progress,
		"progress_source":     progressSource,
		"progress_confidence": progressConfidence,
		"stage":               stage,
		"stage_label":         projectStageLabel(stage),
		"stage_confidence":    stageConfidence,
		"recent":              recent,
		"recent_days":         recentDays,
		"is_current":          isCurrent,
		"is_other":            isOther,
		"is_planned":          plannedActive,
		"is_done_recent":      doneRecent,
		"activity_bucket":     activityBucket,
		"goal":                work.Goal,
		"target_date":         work.TargetDate,
		"next_steps":          work.NextSteps,
		"blockers":            work.Blockers,
		"completed_at":        work.CompletedAt,
		"completion_summary":  work.CompletionSummary,
		"last_date":           lastDate,
		"last_title":          lastTitle,
		"entry_count":         entryCount,
		"active_days":         activeDays,
		"minutes_7d":          minutes7d,
		"minutes_30d":         minutes30d,
		"days_since_activity": daysSince,
		"stale":               stale,
		"overdue":             overdue,
		"plan_completion":     planCompletion,
		"has_plan":            hasPlan,
	}
}
