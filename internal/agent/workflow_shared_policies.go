package agent

import "strings"

// Built-in workflow YAML references shared policies by token. The full text is
// expanded once here when a template is loaded, so the API and runtime still
// receive the complete prompt contract without duplicating it in every stage.
const (
	workflowSharedPolicyTokenPublicDocs = "@shared/public_docs"
	workflowPublicDocsPolicyText        = "When public technical docs are requested, use public queries and URLs with web_search, fetch_url or research_snapshot as needed; record source URL, product/version and fetched_at time. Honor local-only, offline or supplied-evidence-only requests without Internet calls. Never upload private logs, credentials, configuration, source code or incident evidence to public services. Fresh docs do not authorize target scanning, host access or modifications."
)

func expandWorkflowSharedStagePolicies(template *WorkflowTemplate) {
	if template == nil {
		return
	}
	for i := range template.Graph.Stages {
		params := template.Graph.Stages[i].Params
		if len(params) == 0 {
			continue
		}
		if strings.TrimSpace(params["docs_policy"]) == workflowSharedPolicyTokenPublicDocs {
			params["docs_policy"] = workflowPublicDocsPolicyText
		}
	}
}
