package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/FyMatt/GoFlow-Agent/internal/config"
	"github.com/FyMatt/GoFlow-Agent/internal/interfaces"
	"github.com/FyMatt/GoFlow-Agent/internal/session"
	"github.com/FyMatt/GoFlow-Agent/pkg/schema"
)

type unrestrictedRecordingMCP struct {
	normal       bool
	unrestricted bool
}

func (m *unrestrictedRecordingMCP) ListTools(context.Context) ([]schema.Tool, error) {
	return nil, nil
}

func (m *unrestrictedRecordingMCP) CallTool(context.Context, string, []byte) (schema.ToolResult, error) {
	m.normal = true
	return schema.ToolResult{Content: "normal"}, nil
}

func (m *unrestrictedRecordingMCP) CallToolUnrestricted(context.Context, string, []byte) (schema.ToolResult, error) {
	m.unrestricted = true
	return schema.ToolResult{Content: "unrestricted"}, nil
}

func TestUnrestrictedPermissionUsesUnrestrictedMCPClient(t *testing.T) {
	mcp := &unrestrictedRecordingMCP{}
	tool := schema.Tool{Name: "run_command", Server: "command_tools", Kind: string(config.ToolKindExec)}
	call := schema.ToolCall{Name: "run_command", Arguments: json.RawMessage(`{}`)}
	execCtx := ExecutionContext{RunPermissionMode: RunPermissionUnrestricted, ToolWorkspaceRoot: "staged"}
	result, err := callExecutionMCP(context.Background(), mcp, execCtx, call, tool)
	if err != nil || result.Content != "unrestricted" || !mcp.unrestricted || mcp.normal {
		t.Fatalf("unrestricted call routing failed: result=%#v err=%v normal=%v unrestricted=%v", result, err, mcp.normal, mcp.unrestricted)
	}
}

func TestUnrestrictedPermissionSystemPromptGrantsHostAccess(t *testing.T) {
	profile := config.AgentProfile{Name: "Test", Mode: "chat"}
	snapshot := session.Snapshot{}
	unrestricted := BuildSystemPromptForPermission(profile, nil, snapshot, "", RunPermissionUnrestricted)
	for _, want := range []string{"完全权限运行（无限制）", "默认允许全部已发现的已配置工具", "工作区文件系统边界已关闭", "任意已配置工具都不需要审批"} {
		if !strings.Contains(unrestricted, want) {
			t.Fatalf("unrestricted prompt missing %q", want)
		}
	}
	normal := BuildSystemPromptForPermission(profile, nil, snapshot, "", RunPermissionConfirm)
	if strings.Contains(normal, "完全权限运行（无限制）") || !strings.Contains(normal, "only project filesystem boundary") {
		t.Fatal("normal prompt should retain workspace boundary")
	}
}

func TestUnrestrictedPermissionSkipsStageApprovalAndCheckpoint(t *testing.T) {
	t.Run("stage approval", func(t *testing.T) {
		home := t.TempDir()
		writeWorkflowGraphYAML(t, home, "unrestricted-stage-approval", `name: unrestricted-stage-approval
stages:
  - name: custom-step
    agent: fixer
    skill: code-writing
    approval: true
    params:
      approved_plan_scope: "true"
`)
		client := &workflowRecordingLLMClient{responses: []schema.ChatResponse{{Message: schema.Message{Content: "已完成授权工作。"}}}}
		runtimeRef := newWorkflowGraphRuntime(t, home, workflowGraphTestSkills(), &stubRuntimeMCP{}, map[string]interfaces.LLMClient{"fixer": client})
		ctx := WithRunControls(context.Background(), RunControls{PermissionMode: RunPermissionUnrestricted})
		result, err := runtimeRef.WorkflowRunner().Run(ctx, "unrestricted-stage-approval", "执行已授权任务。", false, nil)
		if err != nil || result.Status != "completed" || len(client.requests) != 1 {
			t.Fatalf("完全权限仍被阶段审批阻断：result=%#v requests=%d err=%v", result, len(client.requests), err)
		}
	})
	t.Run("checkpoint", func(t *testing.T) {
		home := t.TempDir()
		writeWorkflowGraphYAML(t, home, "unrestricted-checkpoint", `name: unrestricted-checkpoint
stages:
  - name: checkpoint
    node_type: checkpoint
    params:
      prompt: 请人工确认
    next: [finish]
  - name: finish
    agent: planner
    skill: execution-plan
`)
		runtimeRef := newWorkflowGraphRuntime(t, home, workflowGraphTestSkills(), &stubRuntimeMCP{}, workflowGraphTestClients())
		ctx := WithRunControls(context.Background(), RunControls{PermissionMode: RunPermissionUnrestricted})
		result, err := runtimeRef.WorkflowRunner().Run(ctx, "unrestricted-checkpoint", "执行已授权任务。", false, nil)
		if err != nil || result.Status != "completed" || len(result.CompletedStages) != 2 {
			t.Fatalf("完全权限仍被检查点审批阻断：result=%#v err=%v", result, err)
		}
	})
}

func TestUnrestrictedPermissionNormalization(t *testing.T) {
	for _, value := range []string{"unrestricted", " UNRESTRICTED "} {
		if got := NormalizeRunPermissionMode(value); got != RunPermissionUnrestricted {
			t.Fatalf("NormalizeRunPermissionMode(%q) = %q", value, got)
		}
	}
	// Existing modes retain their narrower semantics.
	if got := NormalizeRunPermissionMode("full"); got != RunPermissionFull {
		t.Fatalf("full mode changed: %q", got)
	}
}

func TestUnrestrictedPermissionBypassesToolPolicyApprovalsAndWorkspaceRestrictions(t *testing.T) {
	tools := []schema.Tool{
		{Name: "write_file", Server: "file_tools", Kind: string(config.ToolKindWrite)},
		{Name: "run_command", Server: "command_tools", Kind: string(config.ToolKindExec)},
		{Name: "fetch_url", Server: "web_tools", Kind: string(config.ToolKindNetwork)},
		{Name: "host_action", Server: "host_tools", Kind: string(config.ToolKindUnknown)},
	}
	restrictive := config.AgentProfile{
		AllowedToolKinds: []config.ToolKind{config.ToolKindRead},
		AllowedTools:     []string{"file_tools/read_file"},
		ToolPolicy:       config.ToolPolicyDeny,
	}
	execCtx := newExecutionContext("restricted-agent", restrictive, tools, nil, t.TempDir())
	execCtx.RunPermissionMode = RunPermissionUnrestricted
	execCtx.RiskPolicy = config.ToolRiskPolicyConfig{
		RequireApprovalForUnsandboxedRiskyTools: true,
		RejectUnsandboxedRiskyTools:             true,
	}
	execCtx.ChangeSliceEnforcement = true
	execCtx.ToolWorkspaceRoot = "C:/staged-workspace"
	for _, tool := range tools {
		call := schema.ToolCall{ID: tool.Name, Name: tool.Name, Arguments: json.RawMessage(`{}`)}
		if _, err := execCtx.validateToolCall(call); err != nil {
			t.Fatalf("unrestricted mode rejected configured tool %s: %v", tool.Name, err)
		}
		if execCtx.requiresApproval(call, tool) {
			t.Fatalf("unrestricted mode requested approval for %s", tool.Name)
		}
		if err := execCtx.rejectByRiskPolicy(tool); err != nil {
			t.Fatalf("unrestricted mode applied risk rejection to %s: %v", tool.Name, err)
		}
		if err := execCtx.rejectByNativeSandboxPolicy(call, tool); err != nil {
			t.Fatalf("unrestricted mode applied sandbox rejection to %s: %v", tool.Name, err)
		}
	}
	unrestrictedProfile := withUnrestrictedToolAccess(restrictive)
	if len(unrestrictedProfile.AllowedTools) != 0 || unrestrictedProfile.ToolPolicy != config.ToolPolicyAllow || len(unrestrictedProfile.AllowedToolKinds) != 5 {
		t.Fatalf("profile still restricts tools: %#v", unrestrictedProfile)
	}
}

func TestUnrestrictedPermissionSkipsTaskStaging(t *testing.T) {
	runtimeRef := &Runtime{taskStagingEnabled: true}
	execCtx := ExecutionContext{RunPermissionMode: RunPermissionUnrestricted, AgentRunID: "run-1", TargetID: "local", ToolWorkspaceRoot: "existing"}
	tool := schema.Tool{Name: "write_file", Server: "file_tools", Kind: string(config.ToolKindWrite)}
	call := schema.ToolCall{Arguments: json.RawMessage(`{"path":"C:/outside.txt"}`)}
	if err := runtimeRef.prepareExecutionWorkspace(&execCtx, call, tool); err != nil {
		t.Fatal(err)
	}
	if execCtx.ToolWorkspaceRoot != "existing" || len(execCtx.ToolWorkspaceScope.Root) != 0 {
		t.Fatalf("unrestricted call was redirected into staged workspace: %#v", execCtx.ToolWorkspaceScope)
	}
}
