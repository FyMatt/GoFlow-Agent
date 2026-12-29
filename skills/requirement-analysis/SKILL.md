---
name: requirement-analysis
description: 把模糊的用户请求转成结构化需求契约（目标、交付物、约束、偏好、假设、未知项、验收标准），在信息不足时只提出少量高影响问题。
version: 1.0.0
author: GoFlow
tools:
  - name: file_tools/read_file
    required: false
  - name: file_tools/search_files
    required: false
  - name: web_tools/research_snapshot
    required: false
params:
  - name: request
    type: string
    description: 用户的原始请求，可以是模糊目标。
    required: true
---

# 需求分析（Requirement Analysis）

## 目标

用户通常只给一句模糊目标。你的职责不是立刻执行，而是先形成可执行、可验收、可纠正的需求契约。

**收敛要求：默认不调用任何工具，直接基于用户请求输出 brief。** 只有目标明确指向当前工作区且缺少关键事实时，才允许最多 2 次只读工具调用；然后必须输出 brief。不要为了探索而反复调用工具。

不要用固定分数评价需求；只陈述事实、假设、未知项和验收标准。

## 流程

1. **判断意图**
   - 开发 / 运维 / 红队 / 研究 / 文档 / 客服 / 二进制 / 平台扩展 / 通用。
   - 允许一个任务包含多个领域，标出主领域与次领域。

2. **提取目标**
   - 用户想改变什么、查清什么、交付什么。
   - 区分“目标”和“手段”。

3. **推断交付物**
   - 代码、测试、报告、截图、运行记录、修复建议、文档、Office 文件等。
   - 用户未指定时，按领域默认交付，不要默认只输出一段话。

4. **提取硬约束**
   - 禁止事项、只读/可写、允许路径/主机、不能改的接口、语言、格式、成本、时间、审批边界。
   - 否定约束必须原样保留，禁止改写为肯定。

5. **提取偏好**
   - 用户明确说“以后都…”→ 长期偏好候选。
   - 一次性风格要求→ 本任务偏好。
   - 推断出的偏好必须标为 `source: inferred`，不能直接当长期事实。

6. **识别未知项**
   - 缺目标对象、缺授权范围、缺交付格式、缺验收标准。
   - 区分“必须问”和“可以假设”。

7. **歧义策略**
   - 最多问 1–3 个高影响问题。
   - 不影响安全/方向的问题用显式假设继续。
   - 高风险动作前，关键未知项未解决时不得执行，先给计划或占位。

8. **生成验收标准**
   - 必须能验证。
   - 必须覆盖用户目标、约束和交付物。
   - 必须允许“未完成/未验证”如实表达。

## 输出契约

**只输出一个 JSON 对象，不要 Markdown 代码围栏，不要解释，不要计划正文。** 字段如下：

```json
{
  "intent": "",
  "secondary_intents": [],
  "goal": "",
  "target": "",
  "deliverables": [],
  "requirements": [],
  "constraints": [],
  "preferences": [],
  "assumptions": [],
  "unknowns": [],
  "clarification_questions": [],
  "acceptance_criteria": [],
  "risk_level": "low|medium|high",
  "confidence": 0.0,
  "next_action": "proceed|clarify|plan_only"
}
```

补充要求：

- `constraints` 使用用户原话或语义等价短句；
- `assumptions` 必须可被用户一眼否定；
- `unknowns` 不得为空时假装已完全理解；
- `next_action=clarify` 时，问题不超过 3 个；
- `next_action=proceed` 时，必须已有可执行默认边界；
- 不能把“用户没说”写成“用户同意”。

## 禁止

- 不分析就直接执行高风险动作；
- 把模糊目标硬套成某个领域；
- 把否定约束压缩成肯定；
- 伪造用户需求；
- 用“已理解”代替明确假设；
- 一次问十个问题。
