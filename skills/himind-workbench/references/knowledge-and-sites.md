# 知识库检索、托管站点与异步操作

## 1. 组织知识库检索（`workbench.knowledge.search`）

- 适用于查询团队沉淀的架构方案、排障记录、标准规范与历史复盘；
- 尽量缩小范围：已知关联 `space_ids`、`project_id` 或 `exhibit_id` 时显式传入，避免泛查噪音；
- `workbench.knowledge.search` 返回原文片段、稳定引用与 `Trace ID`（不额外调用模型）；回答用户问题时优先保留原文依据与引用来源，不篡改原文数字或结论。

## 2. 静态托管站点（Hosted Sites）

- 工作台提供静态站点托管与多版本切换能力，适合托管文档预览站、H5 演示包与内部静态工具页；
- 发布新站点版本前先确认目标站点 ID、访问策略（站内鉴权 vs 对外公开）及产物目录完整性，避免覆盖线上生产站点别名；
- 若出现异常，优先通过工作台版本指针回滚到上一已验证版本。

## 3. 异步长任务管理

- 对返回 `operation_id` 的工作台异步操作：
  1. 使用 `workbench.operation.get` 轮询状态（`pending` / `running` / `succeeded` / `failed` / `cancelled`）与进度详情；
  2. 用户要求中止或确认参数错误时，调用 `workbench.operation.cancel` 请求取消；
  3. 遇到超时或网络抖动时，先用 `workbench.operation.get` 核对原操作是否已在服务端完成，再决定是否重试，避免重复创建资源。
