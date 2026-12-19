#Requires -Version 7.0
param([switch] $Preview)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
[Console]::InputEncoding = [Text.UTF8Encoding]::new()
$options = [Console]::In.ReadToEnd() | ConvertFrom-Json
$models = @($options.labels)
if (-not $models.Count) { throw '没有模型选项' }

[Windows.Forms.Application]::EnableVisualStyles()
[void][Windows.Forms.Application]::SetHighDpiMode('PerMonitorV2')
$form = [Windows.Forms.Form]::new()
$form.Text = 'HiMind · 日报模型'
$form.Font = [Drawing.Font]::new('Microsoft YaHei UI', 10)
$form.ClientSize = [Drawing.Size]::new(536, 364)
$form.AutoScaleMode = 'Dpi'
$form.FormBorderStyle = 'FixedDialog'
$form.StartPosition = 'CenterScreen'
$form.MaximizeBox = $false
$form.MinimizeBox = $false
$form.BackColor = [Drawing.Color]::White
$form.ForeColor = [Drawing.ColorTranslator]::FromHtml('#20202A')

function Add-DialogControl($control, $x, $y, $width, $height, $label) {
    $control.Location = [Drawing.Point]::new($x, $y)
    $control.Size = [Drawing.Size]::new($width, $height)
    if ($label) { $control.Text = $label }
    $form.Controls.Add($control)
    return $control
}

function Add-WorkflowChoice([int]$y, $options) {
    $box = Add-DialogControl ([Windows.Forms.ComboBox]::new()) 26 $y 484 32 ''
    $box.DropDownStyle = 'DropDownList'
    $box.MaxDropDownItems = 12
    foreach ($option in $options) { [void]$box.Items.Add([string]$option) }
    $box.SelectedIndex = 0
    return $box
}

$heading = Add-DialogControl ([Windows.Forms.Label]::new()) 24 19 486 37 '选择日报使用的模型'
$heading.Font = [Drawing.Font]::new('Microsoft YaHei UI', 14, [Drawing.FontStyle]::Bold)
[void](Add-DialogControl ([Windows.Forms.Label]::new()) 24 69 484 24 '应用到')
$scope = Add-WorkflowChoice 94 @('开源热榜日报', '每日工作日志', '两个工作流')
[void](Add-DialogControl ([Windows.Forms.Label]::new()) 24 143 484 24 '服务与模型')
$model = Add-WorkflowChoice 168 $models
$scope.AccessibleName = '应用到'
$model.AccessibleName = '服务与模型'
$model.DropDownWidth = 600
$note = Add-DialogControl ([Windows.Forms.Label]::new()) 24 213 484 76 ''
$note.ForeColor = [Drawing.ColorTranslator]::FromHtml('#585968')
$refresh = {
    $data = @('公开仓库快照', '过滤后的工作会话摘要', '公开仓库快照和过滤后的工作会话摘要')[$scope.SelectedIndex]
    $note.Text = "所选服务将处理${data}。`r`n仅对本机生效，其他任务和运行时间保持不变。"
    $model.SelectedIndex = [int]$options.current[$scope.SelectedIndex]
}
$scope.Add_SelectedIndexChanged($refresh)
& $refresh
$cancel = Add-DialogControl ([Windows.Forms.Button]::new()) 298 302 92 36 '取消'
$cancel.DialogResult = 'Cancel'
$ok = Add-DialogControl ([Windows.Forms.Button]::new()) 401 302 109 36 '应用到本机'
$ok.DialogResult = 'OK'
$ok.BackColor = [Drawing.ColorTranslator]::FromHtml('#5339E8')
$ok.ForeColor = [Drawing.Color]::White
$ok.FlatStyle = 'Flat'
$ok.FlatAppearance.BorderSize = 0
$ok.Enabled = $model.SelectedIndex -ge 0
$model.Add_SelectedIndexChanged({ $ok.Enabled = $model.SelectedIndex -ge 0 })
$form.CancelButton = $cancel
$form.AcceptButton = $ok
try {
    if ($Preview) {
        $scope.SelectedIndex = 2
        $model.SelectedIndex = $models.Count - 1
        if ($note.Text -notmatch '公开仓库快照和过滤后的工作会话摘要') { throw '范围提示不匹配' }
    } elseif ($form.ShowDialog() -ne 'OK') { return }
    @{ scope = $scope.SelectedIndex; model = $model.SelectedIndex } | ConvertTo-Json -Compress
} finally {
    $form.Dispose()
}
