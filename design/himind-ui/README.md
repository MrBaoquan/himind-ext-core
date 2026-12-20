# HiMind 独立扩展 UI 2.0

将本目录的 `variables.css` 复制到插件的 UI 资源目录，在视图入口通过相对路径加载。资源应随扩展包分发。独立窗口不用跨仓库路径读取主程序 CSS。[示例](example.html)可在本地查看，不连接生产服务。

- 默认配色为 HiMind，密度为紧凑，明暗跟随系统。根元素的 `data-visual-style` 支持 himind、graphite、paper，`data-density` 支持 compact、comfortable，`data-color-mode` 支持 light、dark。需要跟随系统时移除最后一个属性。
- 在视图的 <head> 内声明 `<meta name="himind-appearance" content="2">` 并通过相对路径引入包内 variables.css。Agent 在嵌入和独立窗口内同步根元素的主题、明暗和密度。明暗跟随系统时移除 data-color-mode。未声明的视图保留作者外观。插件不得直接读取宿主配置、用户凭据或其他扩展的存储。
- 页面主标题使用 `--fs-page-title`。常规控件使用 `--control-h`。危险操作先说明影响；错误和进度都有文字。列表仅正文滚动，长路径允许换行，禁用说明应可见。
- 业务图标保留用户覆盖、作者图和宿主类型回退的优先级。工作流表单、审批、运行列表及结果反馈由 Agent 宿主负责。
- 源文件来自 himind-agent/frontend/scripts/export-design-theme.mjs，随设计变量更新。运行 `node scripts/export-design-theme.mjs --check <本目录绝对路径>` 可核对。不要直接编辑导出的 CSS。

已有扩展按变更范围逐个接入。调整已发布插件资源时同步版本与说明，在开发工作区构建后检查包内资源和运行中的视图。浅色、深色、两档密度、键盘聚焦、窄窗、加载失败与重试都需检查。
