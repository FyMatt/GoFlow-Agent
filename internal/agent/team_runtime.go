package agent

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// RuntimeTeamRoleRunner adapts a Runtime AgentRunner to a TeamRoleRunner.
// The child receives only the scoped inputs and returns only its Produces map.
func (r *Runtime) TeamRoleRunner() TeamRoleRunner {
	return func(ctx context.Context, task TeamRoleTask, inputs map[string]string) (TeamRoleOutput, error) {
		if r == nil {
			return TeamRoleOutput{}, fmt.Errorf("runtime is not configured")
		}
		runner, ok := r.agentRunner(task.Agent)
		if !ok {
			return TeamRoleOutput{}, fmt.Errorf("team agent %q is not configured", task.Agent)
		}
		keys := make([]string, 0, len(inputs))
		for key := range inputs {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		var request strings.Builder
		for _, key := range keys {
			if key == "request" {
				request.WriteString(inputs[key])
				continue
			}
			request.WriteString("\n\n[" + key + "]\n" + inputs[key])
		}
		result, err := runner.RunStream(ctx, request.String(), r.skills, r.mcp, r.session, r.audit, r, nil)
		if err != nil {
			return TeamRoleOutput{}, err
		}
		artifacts := map[string]string{}
		for _, name := range task.Produces {
			artifacts[name] = result.Output
		}
		return TeamRoleOutput{Status: "completed", Summary: result.Output, Artifacts: artifacts}, nil
	}
}
