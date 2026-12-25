# 工作台开发文档接入与发布指南

> 通用文档写作、5 段式信息架构与防漂移审查请先遵循通用技能 `docs-as-code`。本文仅说明如何把文档接入 **HiMind 工作台「开发文档」模块**。

## 1. 检索与读取已有文档（AI 消费端）

优先使用工作台暴露的只读 MCP 能力，不手拼页面 URL 抓取：
1. `workbench.product_docs.list`：列出当前用户有权访问的文档项目（获取 `slug`、`kind` 与默认版本）；
2. `workbench.product_docs.search`：按关键词跨文档或限定 `project_slug` 检索 Markdown 与 OpenAPI；
3. `workbench.product_docs.get`：按 `project_slug`、`path`、`version`（默认 `latest`）和 `audience`（`internal` / `external`）读取原文。

## 2. 仓库接入工作台清单（`himind-docs.json`）

完整清单模板与 Frontmatter 字段见 [product-docs-manifest-schema.md](product-docs-manifest-schema.md)。在产品仓库根目录维护 `himind-docs.json`（`schema_version: "himind-docs/v1"`）：
- `project`：声明 `slug`、`name`、`description`、`kind`（`platform` / `backend-service` / `sdk-framework` / `desktop-app` / `internal-tool`）；`distribution_product_key` 可选，不强绑定软件市场；
- `audiences.external.forbidden_patterns`：登记应拦截的内网域名、IP 段、私有源与密钥特征；
- `sources.openapi` / `sources.schemas`：直接指向仓库内真实 OpenAPI / JSON Schema 路径；
- `related_software[]`：登记相关客户端、SDK 包或扩展，按 `audience`（`internal` / `external`）自动隔离。

## 3. 关联「使用 AI 开发」扩展（软性推荐，不设代码硬门禁）

工作台文档页顶部提供「使用 AI 开发」入口，自动聚合并展示该项目在工作台已审核上架的扩展，支持一键唤起本地 HiMind Agent 安装。建议作者遵循以下软性约定以降低使用者负担：
- **优先面向人的场景入口**：主推 1–3 个面向开发者的 **AI 技能（Skill）或工作流（Workflow）**，每个扩展描述清楚适用场景；
- **底层工具插件不平级铺开**：已被 Skill 声明为依赖的工具插件（Plugin）会在 Agent 安装 Skill 时自动随装，工作台抽屉也会自动将底层插件收拢到折叠区；
- **零硬编码版本号**：清单中只登记稳定 `extension_id`，由工作台后端实时读取已上架的最新版本、签名哈希与最新 `HiMind Agent` 安装器下载票据。

## 4. 校验与不可变版本发布

```powershell
# 1. 本地校验（断链、受众隔离、敏感模式）
node scripts/verify/validate-himind-docs.mjs --root "<产品仓库目录>"

# 2. 发布不可变版本到工作台渠道
node scripts/verify/publish-himind-docs.mjs `
  --root "<产品仓库目录>" `
  --api "<HIMIND_API_URL>" `
  --token "<DASHBOARD_BEARER_TOKEN>" `
  --version "<语义版本号>" `
  --ensure-project
```
