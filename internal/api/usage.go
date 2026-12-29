package api

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/FyMatt/GoFlow-Agent/internal/config"
	"github.com/FyMatt/GoFlow-Agent/internal/session"
)

type usageTotals struct {
	PromptTokens  int64   `json:"prompt_tokens"`
	OutputTokens  int64   `json:"output_tokens"`
	CachedTokens  int64   `json:"cached_tokens"`
	TotalTokens   int64   `json:"total_tokens"`
	ModelCalls    int     `json:"model_calls"`
	CacheHitRate  float64 `json:"cache_hit_rate"`
	EstimatedCost float64 `json:"estimated_cost,omitempty"`
	CostCurrency  string  `json:"cost_currency,omitempty"`
	Runs          int     `json:"runs"`
}

type usageBucket struct {
	Start string `json:"start"`
	usageTotals
}

type usageAgent struct {
	AgentID string `json:"agent_id"`
	usageTotals
}

type usageStage struct {
	Stage         string  `json:"stage"`
	AgentID       string  `json:"agent_id,omitempty"`
	Model         string  `json:"model,omitempty"`
	ModelCalls    int     `json:"model_calls"`
	PromptTokens  int64   `json:"prompt_tokens"`
	OutputTokens  int64   `json:"output_tokens"`
	CachedTokens  int64   `json:"cached_tokens"`
	TotalTokens   int64   `json:"total_tokens"`
	CacheHitRate  float64 `json:"cache_hit_rate"`
	EstimatedCost float64 `json:"estimated_cost,omitempty"`
	CostCurrency  string  `json:"cost_currency,omitempty"`
	CostBasis     string  `json:"cost_basis,omitempty"`
	recordedCost  bool    `json:"-"`
	estimatedCost bool    `json:"-"`
}

type usageTask struct {
	RunID         string       `json:"run_id"`
	RunType       string       `json:"run_type"`
	Title         string       `json:"title"`
	Status        string       `json:"status"`
	StartedAt     string       `json:"started_at,omitempty"`
	CompletedAt   string       `json:"completed_at,omitempty"`
	ModelCalls    int          `json:"model_calls"`
	PromptTokens  int64        `json:"prompt_tokens"`
	OutputTokens  int64        `json:"output_tokens"`
	CachedTokens  int64        `json:"cached_tokens"`
	TotalTokens   int64        `json:"total_tokens"`
	CacheHitRate  float64      `json:"cache_hit_rate"`
	EstimatedCost float64      `json:"estimated_cost"`
	CostCurrency  string       `json:"cost_currency,omitempty"`
	CostBasis     string       `json:"cost_basis,omitempty"`
	Stages        []usageStage `json:"stages"`
}

type usageCoverage struct {
	EarliestAt   string `json:"earliest_at,omitempty"`
	LatestAt     string `json:"latest_at,omitempty"`
	Samples      int    `json:"samples"`
	RetainedRuns int    `json:"retained_runs"`
}

type usageResponse struct {
	GeneratedAt string        `json:"generated_at"`
	Range       string        `json:"range"`
	BucketUnit  string        `json:"bucket_unit"`
	Timezone    string        `json:"timezone"`
	Lifetime    usageTotals   `json:"lifetime"`
	Period      usageTotals   `json:"period"`
	Buckets     []usageBucket `json:"buckets"`
	Agents      []usageAgent  `json:"agents"`
	Tasks       []usageTask   `json:"tasks"`
	Coverage    usageCoverage `json:"coverage"`
}

type usageRecord struct {
	At            time.Time
	RunID         string
	RunType       string
	AgentID       string
	Stage         string
	Model         string
	Prompt        int
	Output        int
	Cached        int
	EstimatedCost float64
	CostCurrency  string
	CostEstimated bool
}

type usageRangeSpec struct {
	Name       string
	BucketUnit string
	Count      int
}

func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rangeName := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("range")))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, buildUsageResponse(s.runtime.SessionSnapshot(), rangeName, time.Now(), s.runtime.UsagePricing()))
}

func buildUsageResponse(snapshot session.Snapshot, rangeName string, now time.Time, pricing ...config.PricingConfig) usageResponse {
	if now.IsZero() {
		now = time.Now()
	}
	location := now.Location()
	if location == nil {
		location = time.Local
	}
	now = now.In(location)
	spec := normalizeUsageRange(rangeName)
	start, bucketStarts := usageBucketStarts(now, spec)
	records := usageRecords(snapshot)
	_ = pricing // recorded cost only; provider billing is reported separately
	response := usageResponse{
		GeneratedAt: now.Format(time.RFC3339),
		Range:       spec.Name,
		BucketUnit:  spec.BucketUnit,
		Timezone:    location.String(),
		Buckets:     make([]usageBucket, len(bucketStarts)),
		Coverage: usageCoverage{
			RetainedRuns: len(snapshot.AgentRuns) + len(snapshot.WorkflowRuns),
		},
	}
	for index, bucketStart := range bucketStarts {
		response.Buckets[index].Start = bucketStart.Format(time.RFC3339)
	}
	periodRuns := map[string]struct{}{}
	lifetimeRuns := map[string]struct{}{}
	agents := map[string]*usageAgent{}
	agentRuns := map[string]map[string]struct{}{}
	for _, record := range records {
		addUsageRecord(&response.Lifetime, record)
		lifetimeRuns[record.RunID] = struct{}{}
		if response.Coverage.EarliestAt == "" || record.At.Before(parseUsageTime(response.Coverage.EarliestAt)) {
			response.Coverage.EarliestAt = record.At.Format(time.RFC3339)
		}
		if response.Coverage.LatestAt == "" || record.At.After(parseUsageTime(response.Coverage.LatestAt)) {
			response.Coverage.LatestAt = record.At.Format(time.RFC3339)
		}
		response.Coverage.Samples++
		if record.At.Before(start) || record.At.After(now) {
			continue
		}
		addUsageRecord(&response.Period, record)
		periodRuns[record.RunID] = struct{}{}
		agentID := strings.TrimSpace(record.AgentID)
		if agentID == "" {
			agentID = "unknown"
		}
		item := agents[agentID]
		if item == nil {
			item = &usageAgent{AgentID: agentID}
			agents[agentID] = item
			agentRuns[agentID] = map[string]struct{}{}
		}
		addUsageRecord(&item.usageTotals, record)
		agentRuns[agentID][record.RunID] = struct{}{}
		if index := usageBucketIndex(record.At.In(location), bucketStarts, spec.BucketUnit); index >= 0 {
			addUsageRecord(&response.Buckets[index].usageTotals, record)
		}
	}
	response.Lifetime.Runs = len(lifetimeRuns)
	response.Period.Runs = len(periodRuns)
	finalizeUsageTotals(&response.Lifetime)
	finalizeUsageTotals(&response.Period)
	for index := range response.Buckets {
		finalizeUsageTotals(&response.Buckets[index].usageTotals)
	}
	response.Agents = make([]usageAgent, 0, len(agents))
	for _, item := range agents {
		item.Runs = len(agentRuns[item.AgentID])
		finalizeUsageTotals(&item.usageTotals)
		response.Agents = append(response.Agents, *item)
	}
	sort.Slice(response.Agents, func(i, j int) bool {
		if response.Agents[i].TotalTokens != response.Agents[j].TotalTokens {
			return response.Agents[i].TotalTokens > response.Agents[j].TotalTokens
		}
		return response.Agents[i].AgentID < response.Agents[j].AgentID
	})
	response.Tasks = buildUsageTasks(snapshot, records)
	return response
}

type usageTaskAccumulator struct {
	task          usageTask
	stages        map[string]*usageStage
	recordedCost  bool
	estimatedCost bool
}

// buildUsageTasks breaks retained model usage down by task and by workflow
// stage/agent so operators can see where cost and cache misses come from.
func buildUsageTasks(snapshot session.Snapshot, records []usageRecord) []usageTask {
	tasks := make(map[string]*usageTaskAccumulator, len(snapshot.AgentRuns)+len(snapshot.WorkflowRuns))
	stageKey := func(stage, agentID string) string {
		return strings.TrimSpace(stage) + "\x00" + strings.TrimSpace(agentID)
	}
	ensure := func(runType, runID, title, status, started, completed string) *usageTaskAccumulator {
		key := runType + "\x00" + runID
		if existing, ok := tasks[key]; ok {
			return existing
		}
		entry := &usageTaskAccumulator{
			task: usageTask{
				RunID:       runID,
				RunType:     runType,
				Title:       title,
				Status:      status,
				StartedAt:   started,
				CompletedAt: completed,
				Stages:      []usageStage{},
			},
			stages: map[string]*usageStage{},
		}
		tasks[key] = entry
		return entry
	}
	for _, run := range snapshot.WorkflowRuns {
		title := strings.TrimSpace(run.Name)
		if title == "" {
			title = run.ID
		}
		ensure("workflow", run.ID, title, effectiveWorkflowRunStatus(run), run.StartedAt, run.CompletedAt)
	}
	for _, run := range snapshot.AgentRuns {
		title := strings.TrimSpace(run.Request)
		if len([]rune(title)) > 72 {
			title = string([]rune(title)[:72]) + "…"
		}
		if title == "" {
			title = strings.TrimSpace(run.AgentID)
		}
		if title == "" {
			title = run.ID
		}
		ensure("agent", run.ID, title, run.Status, run.StartedAt, run.CompletedAt)
	}
	for _, record := range records {
		entry, ok := tasks[record.RunType+"\x00"+record.RunID]
		if !ok {
			// Retained snapshots are the source of task titles/statuses; stale
			// ledger rows from runs no longer retained are excluded from this view.
			continue
		}
		entry.task.ModelCalls++
		entry.task.PromptTokens += int64(maxUsageInt(record.Prompt))
		entry.task.OutputTokens += int64(maxUsageInt(record.Output))
		entry.task.CachedTokens += int64(maxUsageInt(record.Cached))
		if record.EstimatedCost > 0 {
			entry.task.EstimatedCost += record.EstimatedCost
			if record.CostEstimated {
				entry.estimatedCost = true
			} else {
				entry.recordedCost = true
			}
			if entry.task.CostCurrency == "" {
				entry.task.CostCurrency = record.CostCurrency
			}
		}
		if entry.task.CostCurrency == "" && record.CostCurrency != "" {
			entry.task.CostCurrency = record.CostCurrency
		}
		stageName := strings.TrimSpace(record.Stage)
		if stageName == "" {
			stageName = "model"
		}
		key := stageKey(stageName, record.AgentID)
		stage, ok := entry.stages[key]
		if !ok {
			stage = &usageStage{Stage: stageName, AgentID: record.AgentID, Model: record.Model, CostCurrency: record.CostCurrency}
			entry.stages[key] = stage
		}
		stage.ModelCalls++
		stage.PromptTokens += int64(maxUsageInt(record.Prompt))
		stage.OutputTokens += int64(maxUsageInt(record.Output))
		stage.CachedTokens += int64(maxUsageInt(record.Cached))
		stage.EstimatedCost += record.EstimatedCost
		if record.CostEstimated {
			stage.estimatedCost = true
		} else if record.EstimatedCost > 0 {
			stage.recordedCost = true
		}
		if stage.Model == "" {
			stage.Model = record.Model
		}
	}
	out := make([]usageTask, 0, len(tasks))
	for _, entry := range tasks {
		task := entry.task
		task.TotalTokens = task.PromptTokens + task.OutputTokens
		if task.PromptTokens > 0 {
			task.CacheHitRate = float64(task.CachedTokens) / float64(task.PromptTokens)
			if task.CacheHitRate > 1 {
				task.CacheHitRate = 1
			}
		}
		task.CostBasis = usageCostBasis(entry.recordedCost, entry.estimatedCost)
		for _, stage := range entry.stages {
			stage.TotalTokens = stage.PromptTokens + stage.OutputTokens
			if stage.PromptTokens > 0 {
				stage.CacheHitRate = float64(stage.CachedTokens) / float64(stage.PromptTokens)
				if stage.CacheHitRate > 1 {
					stage.CacheHitRate = 1
				}
			}
			copied := *stage
			copied.CostBasis = usageCostBasis(stage.recordedCost, stage.estimatedCost)
			task.Stages = append(task.Stages, copied)
		}
		sort.Slice(task.Stages, func(i, j int) bool {
			if task.Stages[i].EstimatedCost != task.Stages[j].EstimatedCost {
				return task.Stages[i].EstimatedCost > task.Stages[j].EstimatedCost
			}
			return task.Stages[i].TotalTokens > task.Stages[j].TotalTokens
		})
		out = append(out, task)
	}
	sort.Slice(out, func(i, j int) bool {
		left := usageTaskOrderTime(out[i])
		right := usageTaskOrderTime(out[j])
		if !left.Equal(right) {
			return left.After(right)
		}
		if out[i].EstimatedCost != out[j].EstimatedCost {
			return out[i].EstimatedCost > out[j].EstimatedCost
		}
		return out[i].RunID > out[j].RunID
	})
	return out
}

func usageTaskOrderTime(task usageTask) time.Time {
	for _, value := range []string{task.CompletedAt, task.StartedAt} {
		if parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(value)); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

func usageCostBasis(recorded, estimated bool) string {
	switch {
	case recorded && estimated:
		return "mixed"
	case estimated:
		return "estimated"
	case recorded:
		return "recorded"
	default:
		return ""
	}
}

func applyEstimatedUsageCost(records []usageRecord, pricing config.PricingConfig) {
	if len(records) == 0 || (pricing.InputPerMillionTokens <= 0 && pricing.OutputPerMillionTokens <= 0 && pricing.CachedInputPerMillionTokens <= 0) {
		return
	}
	for i := range records {
		record := &records[i]
		if record.EstimatedCost > 0 || (record.Prompt <= 0 && record.Output <= 0) {
			continue
		}
		prompt := float64(maxUsageInt(record.Prompt))
		cached := float64(maxUsageInt(record.Cached))
		if cached > prompt {
			cached = prompt
		}
		uncached := prompt - cached
		inputRate := pricing.InputPerMillionTokens
		cachedRate := pricing.CachedInputPerMillionTokens
		if cachedRate <= 0 {
			cachedRate = inputRate
		}
		cost := (uncached*inputRate + cached*cachedRate + float64(maxUsageInt(record.Output))*pricing.OutputPerMillionTokens) / 1_000_000
		if cost <= 0 {
			continue
		}
		record.EstimatedCost = cost
		record.CostEstimated = true
		if record.CostCurrency == "" {
			record.CostCurrency = pricing.Currency
		}
		if record.CostCurrency == "" {
			record.CostCurrency = "CNY"
		}
	}
}

func normalizeUsageRange(value string) usageRangeSpec {
	switch value {
	case "24h":
		return usageRangeSpec{Name: "24h", BucketUnit: "hour", Count: 24}
	case "30d":
		return usageRangeSpec{Name: "30d", BucketUnit: "day", Count: 30}
	default:
		return usageRangeSpec{Name: "7d", BucketUnit: "day", Count: 7}
	}
}

func usageBucketStarts(now time.Time, spec usageRangeSpec) (time.Time, []time.Time) {
	starts := make([]time.Time, spec.Count)
	if spec.BucketUnit == "hour" {
		last := now.Truncate(time.Hour)
		first := last.Add(-time.Duration(spec.Count-1) * time.Hour)
		for index := range starts {
			starts[index] = first.Add(time.Duration(index) * time.Hour)
		}
		return first, starts
	}
	last := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	first := last.AddDate(0, 0, -(spec.Count - 1))
	for index := range starts {
		starts[index] = first.AddDate(0, 0, index)
	}
	return first, starts
}

func usageBucketIndex(at time.Time, starts []time.Time, unit string) int {
	if len(starts) == 0 || at.Before(starts[0]) {
		return -1
	}
	if unit == "hour" {
		index := int(at.Sub(starts[0]) / time.Hour)
		if index >= 0 && index < len(starts) {
			return index
		}
		return -1
	}
	for index := len(starts) - 1; index >= 0; index-- {
		if !at.Before(starts[index]) {
			return index
		}
	}
	return -1
}

func usageRecords(snapshot session.Snapshot) []usageRecord {
	records := make([]usageRecord, 0)
	for _, sample := range session.SnapshotUsageRecords(snapshot) {
		if record, ok := usageRecordFromLedger(sample); ok {
			records = append(records, record)
		}
	}
	sort.Slice(records, func(i, j int) bool { return records[i].At.Before(records[j].At) })
	return records
}

func retainedAgentRunUsage(run session.AgentRunSnapshot) usageTotals {
	totals := usageTotals{}
	for _, sample := range session.AgentUsageRecords(run) {
		if record, ok := usageRecordFromLedger(sample); ok {
			addUsageRecord(&totals, record)
		}
	}
	finalizeUsageTotals(&totals)
	return totals
}

func retainedWorkflowRunUsage(run session.WorkflowRunSnapshot) usageTotals {
	totals := usageTotals{}
	for _, sample := range session.WorkflowUsageRecords(run) {
		if record, ok := usageRecordFromLedger(sample); ok {
			addUsageRecord(&totals, record)
		}
	}
	finalizeUsageTotals(&totals)
	return totals
}

func usageRecordFromLedger(sample session.UsageRecord) (usageRecord, bool) {
	at, err := time.Parse(time.RFC3339Nano, sample.At)
	if err != nil {
		return usageRecord{}, false
	}
	return usageRecord{
		At: at, RunID: sample.RunID, RunType: sample.RunType, AgentID: sample.AgentID, Stage: sample.Stage, Model: sample.Model,
		Prompt: sample.PromptTokens, Output: sample.OutputTokens, Cached: sample.CachedTokens,
		EstimatedCost: sample.EstimatedTotalCost, CostCurrency: sample.CostCurrency,
	}, true
}

func addUsageRecord(totals *usageTotals, record usageRecord) {
	if totals == nil {
		return
	}
	totals.PromptTokens += int64(maxUsageInt(record.Prompt))
	totals.OutputTokens += int64(maxUsageInt(record.Output))
	totals.CachedTokens += int64(maxUsageInt(record.Cached))
	totals.ModelCalls++
	if record.EstimatedCost > 0 {
		totals.EstimatedCost += record.EstimatedCost
		if totals.CostCurrency == "" {
			totals.CostCurrency = record.CostCurrency
		}
	}
	if totals.CostCurrency == "" && record.CostCurrency != "" {
		totals.CostCurrency = record.CostCurrency
	}
}

func finalizeUsageTotals(totals *usageTotals) {
	if totals == nil {
		return
	}
	totals.TotalTokens = totals.PromptTokens + totals.OutputTokens
	if totals.PromptTokens > 0 {
		totals.CacheHitRate = float64(totals.CachedTokens) / float64(totals.PromptTokens)
		if totals.CacheHitRate > 1 {
			totals.CacheHitRate = 1
		}
	}
}

func maxUsageInt(value int) int {
	if value < 0 {
		return 0
	}
	return value
}

func parseUsageTime(value string) time.Time {
	parsed, _ := time.Parse(time.RFC3339Nano, value)
	return parsed
}
