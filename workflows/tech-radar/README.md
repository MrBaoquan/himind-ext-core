# 开源热榜日报

工作流 0.7.1 需要 HiMind Agent 0.3.95 及以上，依赖 `com.himind.tech-radar` 0.6.6。安装时按候选锁核对实际插件版本和摘要。更新插件后需重新冻结并验证工作流。

## 定时运行

在定时任务中选择「开源热榜日报」，选择工作区和运行时间。使用默认起点 `collect` 和终点 `published`，报告日期留空。每次使用运行当天的日期，报告归档在插件的「历史归档」中。工作流不发送群消息。

使用 `interest_groups` 设置 1 至 4 个采集组。每组有唯一的 id、名称和 GitHub 主题列表。表单默认选择「综合 AI」。按跨组去重后的主题数估算请求预算，上限 24 次。可设置语言、排除组织、时间窗口、每段条数、基础盘和新星的星数门槛。归档目录可留空，手动指定目录会被插件记住。

```json
{
  "interest_groups": [
    {"id": "default-group", "name": "综合 AI", "topics": ["machine-learning"]}
  ],
  "window_days": 7,
  "top_n": 10,
  "min_stars": 800,
  "new_min_stars": 150
}
```

## 执行与验收

1. `TR-COLLECT` 采集公开仓库并与历史快照对比。检查 `tech-radar-snapshot` 的摘要和结构。没有条目时检查主题、星数门槛及 GitHub 限流。
2. `TR-INSIGHT` 使用 Agent 的 `himind.ai-service` 读取校验后的快照，不挂载工具，输出受 JSON Schema 约束的解读。认证失败、超时或结果不合格时，Agent 保留该步的错误记录，报告改为按确定性规则排序并标注「规则稿」。不切换到其他模型服务。
3. `TR-REPORT` 归档 HTML、JSON、快照和解读。验收时检查 `tech-radar-report`、条目数、归档日期、可读 HTML 和快照对应关系。手动执行单段时，`insight` 和 `publish` 需要已有的快照。

运行前检查只能确认依赖和配置。实际推理、网络采集与文件归档应分别检查运行记录和产物。
