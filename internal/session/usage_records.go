package session

import (
	"strconv"
	"strings"

	"github.com/FyMatt/GoFlow-Agent/pkg/schema"
)

// UsageRecord is a reported model call, independent of replay retention.
// It contains no prompts, responses, tool arguments, or credentials.
type UsageRecord struct {
	RunID               string  `json:"run_id"`
	RunType             string  `json:"run_type"`
	Seq                 int     `json:"seq"`
	At                  string  `json:"at"`
	AgentID             string  `json:"agent_id,omitempty"`
	Stage               string  `json:"stage,omitempty"`
	Model               string  `json:"model,omitempty"`
	PromptTokens        int     `json:"prompt_tokens"`
	OutputTokens        int     `json:"output_tokens"`
	CachedTokens        int     `json:"cached_tokens"`
	EstimatedInputCost  float64 `json:"estimated_input_cost,omitempty"`
	EstimatedOutputCost float64 `json:"estimated_output_cost,omitempty"`
	EstimatedTotalCost  float64 `json:"estimated_total_cost,omitempty"`
	CostCurrency        string  `json:"cost_currency,omitempty"`
	PricingSource       string  `json:"pricing_source,omitempty"`
}

func WorkflowUsageRecords(run WorkflowRunSnapshot) []UsageRecord {
	eventRecords := make([]UsageRecord, 0, len(run.Events))
	for i, event := range run.Events {
		if strings.EqualFold(event.Type, "token_usage") {
			seq := event.Seq
			if seq == 0 {
				seq = i + 1
			}
			record := UsageRecord{
				RunID:        run.ID,
				RunType:      "workflow",
				Seq:          seq,
				At:           event.At,
				AgentID:      event.AgentID,
				Stage:        event.Stage,
				PromptTokens: maxInt(event.PromptTokens, event.BudgetReportedPromptTokens),
				OutputTokens: maxInt(event.OutputTokens, event.BudgetOutputTokens),
				CachedTokens: maxInt(event.CachedTokens, event.BudgetCachedTokens),
			}
			applyEventCost(&record, event)
			eventRecords = append(eventRecords, record)
		}
	}
	if len(run.UsageRecords) > 0 {
		return mergeUsageRecords(append([]UsageRecord(nil), run.UsageRecords...), eventRecords)
	}
	return eventRecords
}

func applyEventCost(record *UsageRecord, event WorkflowRunEventSnapshot) {
	record.EstimatedInputCost = event.BudgetEstimatedInputCost
	record.EstimatedOutputCost = event.BudgetEstimatedOutputCost
	record.EstimatedTotalCost = event.BudgetEstimatedTotalCost
	record.CostCurrency = event.BudgetCostCurrency
	record.PricingSource = event.BudgetPricingSource
	if event.PromptBudget != nil {
		applyPromptBudgetCost(record, event.PromptBudget)
	}
	if record.CostCurrency == "" {
		record.CostCurrency = "CNY"
	}
}

func AgentUsageRecords(run AgentRunSnapshot) []UsageRecord {
	eventRecords := make([]UsageRecord, 0, len(run.Events))
	for i, event := range run.Events {
		if strings.EqualFold(event.Type, "token_usage") {
			seq := event.Seq
			if seq == 0 {
				seq = i + 1
			}
			agentID := event.AgentID
			if strings.TrimSpace(agentID) == "" {
				agentID = run.AgentID
			}
			record := UsageRecord{
				RunID:        run.ID,
				RunType:      "agent",
				Seq:          seq,
				At:           event.At,
				AgentID:      agentID,
				Stage:        event.TaskStage,
				PromptTokens: event.PromptTokens,
				OutputTokens: event.OutputTokens,
				CachedTokens: event.CachedTokens,
			}
			applyPromptBudgetCost(&record, event.PromptBudget)
			eventRecords = append(eventRecords, record)
		}
	}
	if len(run.UsageRecords) > 0 {
		return mergeUsageRecords(append([]UsageRecord(nil), run.UsageRecords...), eventRecords)
	}
	return eventRecords
}

func applyPromptBudgetCost(record *UsageRecord, budget *schema.PromptBudget) {
	if record == nil || budget == nil {
		return
	}
	if record.EstimatedInputCost == 0 && budget.EstimatedInputCost > 0 {
		record.EstimatedInputCost = budget.EstimatedInputCost
	}
	if record.EstimatedOutputCost == 0 && budget.EstimatedOutputCost > 0 {
		record.EstimatedOutputCost = budget.EstimatedOutputCost
	}
	if record.EstimatedTotalCost == 0 && budget.EstimatedTotalCost > 0 {
		record.EstimatedTotalCost = budget.EstimatedTotalCost
	}
	if record.CostCurrency == "" {
		record.CostCurrency = budget.CostCurrency
	}
	if record.PricingSource == "" {
		record.PricingSource = budget.PricingSource
	}
	if record.Model == "" {
		record.Model = budget.PricingModel
	}
	if record.CostCurrency == "" && record.EstimatedTotalCost > 0 {
		record.CostCurrency = "CNY"
	}
}

// mergeUsageRecords keeps the first occurrence order but fills cost details
// from the second source when the durable ledger predates cost attribution.
func mergeUsageRecords(primary, secondary []UsageRecord) []UsageRecord {
	index := make(map[string]int, len(primary))
	for i, record := range primary {
		index[record.RunType+":"+record.RunID+":"+strconv.Itoa(record.Seq)] = i
	}
	for _, record := range secondary {
		key := record.RunType + ":" + record.RunID + ":" + strconv.Itoa(record.Seq)
		if i, ok := index[key]; ok {
			mergeUsageRecord(&primary[i], record)
			continue
		}
		index[key] = len(primary)
		primary = append(primary, record)
	}
	return primary
}

func mergeUsageRecord(dst *UsageRecord, src UsageRecord) {
	if dst.EstimatedInputCost == 0 {
		dst.EstimatedInputCost = src.EstimatedInputCost
	}
	if dst.EstimatedOutputCost == 0 {
		dst.EstimatedOutputCost = src.EstimatedOutputCost
	}
	if dst.EstimatedTotalCost == 0 {
		dst.EstimatedTotalCost = src.EstimatedTotalCost
	}
	if dst.CostCurrency == "" {
		dst.CostCurrency = src.CostCurrency
	}
	if dst.PricingSource == "" {
		dst.PricingSource = src.PricingSource
	}
	if dst.Model == "" {
		dst.Model = src.Model
	}
	if dst.Stage == "" {
		dst.Stage = src.Stage
	}
	if dst.AgentID == "" {
		dst.AgentID = src.AgentID
	}
}

// SnapshotUsageRecords merges the durable ledger with readable legacy history.
// Deduplication also makes migration safe across repeated saves and restarts.
func SnapshotUsageRecords(snapshot Snapshot) []UsageRecord {
	seen := map[string]struct{}{}
	records := make([]UsageRecord, 0, len(snapshot.UsageRecords))
	add := func(items []UsageRecord) {
		for _, record := range items {
			key := record.RunType + ":" + record.RunID + ":" + strconv.Itoa(record.Seq)
			if _, ok := seen[key]; ok {
				for i := range records {
					if records[i].RunType+":"+records[i].RunID+":"+strconv.Itoa(records[i].Seq) == key {
						mergeUsageRecord(&records[i], record)
						break
					}
				}
				continue
			}
			seen[key] = struct{}{}
			records = append(records, record)
		}
	}
	add(snapshot.UsageRecords)
	for _, run := range snapshot.AgentRuns {
		add(AgentUsageRecords(run))
	}
	for _, run := range snapshot.WorkflowRuns {
		add(WorkflowUsageRecords(run))
	}
	return records
}
