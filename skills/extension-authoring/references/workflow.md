# 工作流创作

1. 确定 `execution_policy`：`strict` 完整运行，`segmented` 从固定阶段入口运行，`flexible` 使用声明的入口和出口。用 `extension.workflow.scaffold` 创建工程。当前内置工具生成的是占位骨架，需核对模板、版本、最低 Agent 版本、更新说明和分发目标是否真正写入清单。
2. 在 `workflow.json` 声明步骤依赖、入口出口和失败行为；采集、写入和发布失败默认终止。Runtime Step 声明 provider、prompt 和工作区，纯推理设置 `runtime.tool_policy: "none"`。Loop 声明最大次数和继续或退出条件。需审批时设置 `approval_required`；凭据通过 `credential_handles` 引用。使用 Candidate 时声明唯一冻结动作与不可变 Artifact；Artifact 明确 Schema、校验方式、大小限制。`ui.entry` 指向真实的 `workflow_view.v1` 文件。
3. 调用 `extension.workflow.validate` 和 `extension.workflow.build` 检查契约；`extension.workflow.package` 可导出 `.hmwf`。`extension.workflow.candidate.save` 从 `source_root` 冻结候选，再执行共用候选测试。记录依赖锁、预检警告和发布阻塞。静态检查、替身和真实执行分别报告；针对关键交付、审批及失败行为运行验收用例，环境不具备就标记未验证。
4. 按共用候选流程，用 workspace_root 与 Candidate SHA 确认候选。提交属于外部组织审核，复用覆盖该目标的任务范围，缺失时再取得一次授权；提交成功后查询 `extension.workflow.submission.status`。

## 运行与材料

- 工作流使用 Agent 已配置的执行器。需要工具的步骤用 `provider: auto` 并声明实际支持的执行器。只读步骤指定 `risk_level: read_only`，不得用完全访问替代隔离。外部执行器不能保证离线或禁用工具时，保留预检失败并改为可审阅的交接方案。
- 纯推理使用 `himind.ai-service`，显式声明 `allow_network: true`、`tool_policy: none`、只读权限、1 至 600 秒超时、严格 JSON 材料和结果格式。使用 Agent 的服务配置或步骤模型别名。必须在传递材料前明确告知范围，按需设置 `approval_required: true`。循环和分工的审批放在外层，内部步骤保持各自的权限。
- 声明 `runtime.output_artifact` 时，引用本包 `artifacts` 的唯一 ID，使用 `validation: strict`，`schema` 与步骤 `result_schema` 一致。宿主按格式验证原始报告，在运行目录生成受控文件及 SHA-256 回执。仅传入 `step.input` 显式映射的字段和 `runtime.input_artifacts` 指定的材料。AI 服务仅接收说明、校验后的材料和对应的结果格式。能力步骤则返回包含 `artifact_id`、`artifact_type`、`uri`、`size_bytes` 与 `sha256` 的 `artifacts` 数组。
- 至少验证一次审批前停留、批准后执行、结果传入下一步和篡改拦截。续跑应沿用有回执的运行，不能将用户填写的本地路径当成已验证的产物。
