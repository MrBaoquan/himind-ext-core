# 素材套图生产

`com.himind.workflow.media-kit-production` 把「一句话 + 风格包」变成一批可交付的素材，
生图和复核分别请求授权，服务与模型由 Agent 配置。默认从 `check` 进入。已有准备信息时可从 `produce` 进入。按需要选择检查、生成或复核出口。重试复核应回到原运行，沿用已登记的批次清单。

`com.himind.media-studio` 0.1.1 提供 `media.studio.runtime.status` 与 `media.studio.batch.start`。提示词发送给经授权的生图服务。审核服务只收到单元格清单和结果格式。

## 输入

| 字段 | 说明 |
| --- | --- |
| `workspace_root` | 工作区，产物默认落在 `<工作区>/.himind/media` |
| `prompt` | 要生成什么（主体、场景、用途），风格交给风格包 |
| `styles` | 风格包 ID 列表，例如 `clean-product`、`night-city`；留空等于不加风格包 |
| `sizes` | 尺寸列表，例如 `1024x1024`；留空用风格包默认尺寸 |
| `variants` | 每格张数（1–4） |
| `filename_prefix` | 文件名前缀，留空按时间命名 |
| `output_dir` | 产物目录，留空用工作区默认目录 |

矩阵总量 = 风格数 × 尺寸数 × 每格张数，上限 36 张；超限时 MK-PRODUCE 会直接失败并
说明超了多少，不会悄悄裁掉一部分。

## 产物

- `media-kit-batch` 包含作业编号、状态、失败数、单元格编号、风格与尺寸。编号 `cell-i-j` 对应本地作业第 i 个单元格的第 j 张图片，序号从 0 开始。
- `media-kit-review` 给出用途与缺项建议。文件路径、提示词、原始错误与图片保留在本地作业记录中。画质由人工看图确认。

## 失败与降级

| 现象 | 含义 | 处理 |
| --- | --- | --- |
| MK-CHECK 通过但 MK-PRODUCE 立即失败 | 没有可用的生图服务 | 在 Agent 的 AI 服务里为某个服务绑定 `image.generate` |
| 单个单元格失败 | 该组合生图失败，其余继续 | 按作业编号查看相应单元格的本地错误 |
| 作业状态 `interrupted` | Agent 退出打断了生成 | 已完成的产物仍保留，重跑缺的部分 |
| 全批失败 | 服务不可用或提示词被平台拒绝 | 先跑 `check` 入口确认服务 |

MK-REVIEW 的 `on_failure: continue`：择优建议失败不影响已经生成的素材。

## 生成血缘

每一张产物都在媒体创作工具里留有生成血缘（提示词、风格包、能力、模型、服务、摘要）。
事后可以按 media_id 或路径反查，也可以从媒体资源库的素材详情一路回溯到当时的配方。

## 开发与验证

```text
himind-agent workflow validate workflows/media-kit-production
himind-agent workflow doctor workflows/media-kit-production
```

`doctor` 在未安装媒体创作工具时会报 `capability.unavailable` 与 `plugin.unavailable`，
这是预期行为：先装插件，再跑工作流。
