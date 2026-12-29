package agent

import (
	"strings"
	"testing"
)

// JSON worker contracts must not be gated by human-only section headings that
// the same output contract does not request. This guards the class of mismatch
// where a valid engineering_v1 JSON response failed quality acceptance solely
// because it lacked "Implementation Summary" / "Files Changed" headings.
func TestJSONWorkerStagesAcceptTheirDeclaredJSONFields(t *testing.T) {
	for templateName, template := range builtInWorkflowTemplates() {
		for _, stage := range template.Graph.Stages {
			contract := strings.ToLower(strings.TrimSpace(stage.Params["worker_contract"]))
			outputContract := strings.ToLower(strings.TrimSpace(stage.Params["output_contract"]))
			if contract == "" || !strings.Contains(outputContract, "json") {
				continue
			}
			for _, criterion := range stage.AcceptanceCriteria {
				if strings.TrimSpace(criterion.Contains) == "" || len(criterion.ContainsAny) > 0 {
					continue
				}
				needle := strings.ToLower(strings.TrimSpace(criterion.Contains))
				field := strings.ReplaceAll(needle, " ", "_")
				if strings.Contains(outputContract, needle) || strings.Contains(outputContract, field) {
					continue
				}
				t.Fatalf("%s/%s worker_contract=%s requires %q but output_contract declares no such JSON field or section: %s", templateName, stage.Name, contract, criterion.Contains, stage.Params["output_contract"])
			}
		}
	}
}
