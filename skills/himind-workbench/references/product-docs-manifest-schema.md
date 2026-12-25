# `himind-docs/v1` 清单与 Frontmatter 规范

## 1. `himind-docs.json` 结构

```json
{
  "schema_version": "himind-docs/v1",
  "project": {
    "slug": "my-service",
    "name": "产品显示名称",
    "description": "一句话产品定位",
    "kind": "platform | backend-service | sdk-framework | desktop-app | internal-tool",
    "distribution_product_key": null,
    "owners": ["team-name"]
  },
  "versioning": {
    "source": "package.json",
    "contract_version": "1.0",
    "default_channel": "stable"
  },
  "audiences": {
    "external": {
      "title": "开发者对接文档",
      "share_policy_allowed": ["organization", "link", "public"],
      "forbidden_patterns": [
        "\\b192\\.168\\.\\d{1,3}\\.\\d{1,3}\\b",
        "\\b10\\.\\d{1,3}\\.\\d{1,3}\\.\\d{1,3}\\b",
        "BEGIN (RSA |EC |OPENSSH )?PRIVATE KEY"
      ]
    },
    "internal": {
      "title": "内部架构与运维文档",
      "share_policy_allowed": ["organization"]
    }
  },
  "sources": {
    "openapi": [
      { "id": "main-api", "title": "HTTP API 参考", "path": "openapi/api.yaml", "audience": "external" }
    ],
    "schemas": []
  },
  "related_software": [
    {
      "name": "HiMind Agent 桌面端",
      "kind": "market_product",
      "product_key": "himind-agent-installer",
      "min_version": "0.3.94",
      "audience": "internal",
      "purpose": "本机工具与安全凭证保管"
    },
    {
      "name": "官方 SDK",
      "kind": "package",
      "install_command": "npm install @org/sdk",
      "audience": "external",
      "purpose": "前端 / Node.js 接入 SDK"
    }
  ],
  "navigation": [
    { "group": "1. 起步（Get Started）", "audience": "external", "items": ["docs/developer/overview.md"] }
  ]
}
```

## 2. Markdown Frontmatter 规范（`external` 文档必填）

```yaml
---
title: 文档标题
audience: external        # external | internal
doc_type: how-to          # overview | quickstart | how-to | reference | troubleshooting | design | ops
owner: team-name
reviewed_at: 2026-12-25   # YYYY-MM-DD
---
```
