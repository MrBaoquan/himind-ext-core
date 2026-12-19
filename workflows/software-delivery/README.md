# 软件交付（多角色）

一个从需求到 PR 的多角色交付流程。每个阶段由不同角色执行，角色配置写在
`workflow.json` 的 `roles` 里。

## 流程

```
ANALYZE（需求分析）
  ↓
CONFIRM（人工确认歧义）        ← 审批闸门
  ↓
IMPLEMENT（实现）
  ↓
TEST（按批准的命令验证并修复）
  ↓
QUALITY-GATE（只读审查变更与测试证据）
  ↓
PREPARE-PR（只读整理 PR 说明）
```

## 审批与执行

Agent 按已配置的执行器选路，每个运行阶段开始前请求审批。测试修复在工作区进行，结束后审查员才开始核对证据。交付步骤只生成草稿，不创建或发送 PR。已有 Mission 沿用其分工和恢复点。

## 分段入口

`execution_policy` 是 `segmented`，可以从两个入口开始：

- `full`：从需求分析开始（默认）
- `implement`：已有明确需求，直接从实现开始

出口有两个：`reviewed`（审查通过）和 `pr_ready`（PR 说明就绪，默认）。

## 产物

审查结论和 PR 草稿可在步骤结果里查看。
