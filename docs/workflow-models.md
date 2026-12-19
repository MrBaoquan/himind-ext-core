# 两个日报工作流的本机模型选择

「开源热榜日报」和「每日工作日志」可以使用不同的对话模型。同一工作流的手动运行和定时计划共享所选模型。选择只影响这台电脑上的该工作流，其他工作流和 Agent 的主对话设置不变。

## 更换或恢复

在 Windows 上双击 [选择日报模型](../tools/选择日报模型.cmd)。启动时会先读取本机服务，窗口出现后选择范围和模型，再点「应用到本机」。图形界面需要 Node.js 22 和 PowerShell 7。

也可以在扩展仓根目录运行以下命令，按序号选择。

~~~powershell
node tools/configure-workflow-model.mjs
~~~

1. 选择「开源热榜日报」「每日工作日志」或「两个工作流」。
2. 从 Agent 已配置的服务和模型中选择。选第一项「跟随 Agent 默认模型」可取消单独指定。开源热榜会发送公开仓库快照，工作日志会发送经过过滤的会话摘要，请按数据权限选择服务。
3. 等待所选工作流逐个显示「已在本机启用」。脚本自动校验、构建、测试、确认并启用本机候选，不会立即执行计划，也不发布到工作台或 GitHub。两项独立生效，一项失败时只重试未成功的那项。

如需非交互使用，先列出可用服务。服务 ID 在括号中显示。下例使用变量指定模型。

~~~powershell
node tools/configure-workflow-model.mjs --list
node tools/configure-workflow-model.mjs --workflow tech-radar --service $serviceId --model $modelName
node tools/configure-workflow-model.mjs --workflow daily-work-log --follow-agent
~~~

## 生效范围

公开源码不指定账号、模型、服务地址或密钥。脚本通过本机 Agent 读取可用模型，只在被 Git 忽略的 .himind-data/workflow-models 下生成本机副本。选择特定模型时，副本的 runtime.model 使用 Agent 认可的模型别名。认证凭据始终由 Agent 管理。每个副本使用独立版本号，验证通过后核对激活摘要，记录选择和回执到该工作流的 selection.json。

更换插件版本、更新工作流源码或更改服务后，请重新运行配置命令。原有定时计划按工作流 ID 寻址，不需要重建。服务已删除或配置缺失时先检查运行前提示。服务能加载但推理失败时，保留本地规则稿或事实日志并记录步骤错误，不自动将素材改发其他服务。采集或归档失败时应检查失败步骤并修复后再运行。

## 验收

在 Agent 的定时任务中选择相应计划，点击「立即运行」。核对本次运行对应的工作流版本、AI 步骤、生成的文件和日期。日志区分 AI 写入与事实写入，两者互斥。部分来源读取超时或缺少活动时间会在会话摘要中标出，不能将其视为全来源覆盖。
