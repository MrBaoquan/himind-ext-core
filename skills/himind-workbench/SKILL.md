---
name: himind-workbench
description: 面向 HiMind 工作台通用控制面能力的 AI 协作指南，涵盖产品开发文档检索与发布接入（himind-docs.json 与「使用 AI 开发」软引导）、知识库检索、托管站点、异步长任务与安全边界。
---

# HiMind 工作台协作助手

本技能是连接 **HiMind 工作台通用控制面** 时的默认协作入口。它只覆盖**行业无关的通用平台能力**；遇到重型专项或公司定制业务时，按下方路由表转交对应专项技能，避免上下文冗余。

## 场景路由表（按需只读对应参考）

| 任务场景 | 参考文件 / 路由目标 |
| --- | --- |
| 检索、编写后打包并发布**产品开发文档**到工作台、关联「使用 AI 开发」扩展 | 先按通用技能 `docs-as-code` 写好文档，再读 [references/product-docs.md](references/product-docs.md) |
| 检索**组织知识库**或管理**静态托管站点**、轮询/取消异步长任务 | 读 [references/knowledge-and-sites.md](references/knowledge-and-sites.md) |
| 核对**权限边界、审批红线与专项路由规则** | 读 [references/governance-and-routing.md](references/governance-and-routing.md) |
| **软件制品打包、上传软件市场、多渠道发版与回滚** | 转专项技能 `software-distribution` |
| **HiMind Plugin / Skill / Workflow 研发、沙箱构建与提审上架** | 转专项技能 `extension-authoring` |
| **公司展馆项目、展项台账（`pid`）、制作人员与展项需求管理** | 转业务技能 `exhibit-management`（公司内部业务域） |

## 五条全局红线

1. **先确认工作台可用性与只读现态**：调用写能力前，先用只读接口核实当前项目、版本、权限与目标状态，不凭猜测构造 ID。
2. **严格遵守内外受众隔离**：工作台文档与知识检索默认按当前登录用户权限隔离；`external` 对外包严禁包含内网地址、私有制品源、测试密钥或指向 `internal` 文档的链接。
3. **版本号单一真源**：文档清单与扩展关联只引用稳定 `extension_id` / `product_key`，不在正文中硬编码一次性下载链接或过时版本号。
4. **不可逆与高风险操作须显式确认**：删除资源、覆盖线上渠道、修改组织权限或 R3 风险操作前，必须向用户列明影响范围并等待确认，禁止静默批量破坏。
5. **长耗时操作走异步状态轮询**：返回 `operation_id` 的异步任务，通过 `workbench.operation.get` 跟踪进度，必要时用 `workbench.operation.cancel` 取消，不盲目重试导致重复写入。
