# 扩展图标母版

`marks.json` 按目录收录本轮 27 个主体，值依次为配色、主题和 32 单位网格上的 SVG 图形。档案中的生成概念图只留作历史资料。Archify 插件沿用原标，配套技能复用三节点和深色底并加入书页。其他未列入的作者素材保持原样。

在扩展仓根目录运行以下命令，把参数换为安装过 Playwright 的 Agent 前端目录。Windows 默认使用 Edge。设置 `ICON_EVIDENCE` 为本地证据目录可输出 59 项清单、摘要和浅深底对照图。

```powershell
node design/identity/render.mjs 'F:/WebProjects/项目看板/himind-agent/frontend'
```

默认只做读取和解码。作者确认要根据母版重新生成时追加 `--write`，只写入已明确列出的包内图标。路径、格式、尺寸和小尺寸验收见[创作规范](../../skills/extension-authoring/references/conventions.md)。此脚本不构建或发布扩展。
