"use strict";

const host = window.HiMindView;
const invoke = window.__TAURI__?.core?.invoke;
const bridge = host?.callCapability
  ? (id, input, options) => host.callCapability(id, input, options)
  : invoke ? (id, input) => invoke("invoke_plugin_view_capability", { capabilityId: id, input }) : null;
const $ = id => document.getElementById(id);
const gib = 1024 ** 3;
const names = {
  directx: ["DirectX 着色器缓存", "运行图形应用时会重新生成"],
  nvidia: ["NVIDIA 着色器缓存", "包含 DXCache 和 GLCache"],
  "tool-temp": ["Go 与 Trivy 临时文件", "已进入白名单的编译与扫描临时目录"],
};
const selected = new Set();
let overviewPlan;
let currentPlan;
let scanController;
let working = false;
let previewing = false;

function bytes(value) {
  if (value > 0 && value < gib / 100) return `${(value / 1024 ** 2).toFixed(1)} MiB`;
  return `${(value / gib).toFixed(2)} GiB`;
}

function alertUser(text = "") {
  $("notice").hidden = !text;
  $("notice").textContent = text;
}

async function call(operation, input = {}, options) {
  if (!bridge) throw new Error("请在 HiMind Agent 中打开此插件。");
  return bridge(`disk.maintenance.${operation}`, input, options);
}

function showPage(page) {
  $("overview").hidden = page !== "overview";
  $("cleanup").hidden = page !== "cleanup";
  for (const button of document.querySelectorAll("[data-page]")) {
    if (button.dataset.page === page) button.setAttribute("aria-current", "page");
    else button.removeAttribute("aria-current");
  }
}

function setSummary(data) {
  const used = data.total - data.free;
  const percent = data.total > 0 ? used * 100 / data.total : 0;
  $("free").textContent = bytes(data.free);
  $("used").textContent = `已用 ${bytes(used)} · ${percent.toFixed(1)}%`;
  $("total").textContent = `总容量 ${bytes(data.total)}`;
  $("used-bar").style.width = `${Math.min(100, percent)}%`;
  $("used-bar").parentElement.setAttribute("aria-valuenow", percent.toFixed(1));
  $("health").textContent = percent >= 90 ? "空间偏紧" : "";
}

function createRow(label, value, path = "") {
  const li = document.createElement("li");
  const text = document.createElement("span");
  text.textContent = label;
  if (path) {
    const small = document.createElement("span");
    small.className = "path mono";
    small.textContent = path;
    text.append(small);
  }
  const size = document.createElement("strong");
  size.textContent = value;
  li.append(text, size);
  return li;
}

function showAudit(data) {
  $("ranking-empty").hidden = data.groups.length > 0;
  $("ranking-empty").textContent = "未找到达到 128 MiB 的一级目录或文件。";
  $("ranking").hidden = !data.groups.length;
  $("ranking-list").replaceChildren(...data.groups.map(row => createRow(row.name, bytes(row.bytes), row.path)));
  $("review").hidden = !data.review.length;
  $("review-list").replaceChildren(...data.review.map(row => createRow(row.name, bytes(row.bytes), row.path)));
  const time = new Date(data.scanned_at).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" });
  $("scan-meta").textContent = `扫描于 ${time} · 跳过 ${data.skipped.toLocaleString("zh-CN")} 个不可读项或链接`;
}

function totals(rows) {
  return rows.reduce((acc, row) => ({ bytes: acc.bytes + row.bytes, count: acc.count + row.count }), { bytes: 0, count: 0 });
}

function updateSelection() {
  const summary = totals((overviewPlan?.rows ?? []).filter(row => selected.has(row.group)));
  $("selected-summary").textContent = summary.count
    ? `已选 ${summary.count.toLocaleString("zh-CN")} 个文件 · 约 ${bytes(summary.bytes)}`
    : "请选择清理项";
  $("prepare").disabled = !summary.count || working || previewing;
}

function showCandidates(plan) {
  overviewPlan = plan;
  const all = totals(plan.rows);
  const skipped = plan.unreadable ? ` · ${plan.unreadable} 个目录未能读取` : "";
  $("candidate-size").textContent = bytes(all.bytes);
  $("candidate-note").textContent = `估算可清理 · ${all.count.toLocaleString("zh-CN")} 个文件${skipped}`;
  $("candidate-list").replaceChildren();
  $("choices").replaceChildren();
  for (const [id, [label, description]] of Object.entries(names)) {
    const summary = totals(plan.rows.filter(row => row.group === id));
    if (summary.count) $("candidate-list").append(createRow(label, bytes(summary.bytes)));
    else selected.delete(id);
    const choice = document.createElement("label");
    choice.className = "choice";
    const checkbox = document.createElement("input");
    checkbox.type = "checkbox";
    checkbox.checked = selected.has(id);
    checkbox.disabled = !summary.count;
    checkbox.addEventListener("change", () => {
      if (checkbox.checked) selected.add(id);
      else selected.delete(id);
      updateSelection();
    });
    const text = document.createElement("span");
    text.textContent = label;
    const detail = document.createElement("span");
    detail.className = "path";
    detail.textContent = description;
    text.append(detail);
    const size = document.createElement("span");
    size.className = "size";
    size.textContent = summary.count ? bytes(summary.bytes) : "无候选";
    choice.append(checkbox, text, size);
    $("choices").append(choice);
  }
  updateSelection();
}

async function refreshCandidates() {
  $("rescan").disabled = true;
  previewing = true;
  updateSelection();
  try {
    showCandidates(await call("preview"));
  } catch (error) {
    $("candidate-note").textContent = "暂时无法读取清理候选。";
    alertUser(String(error));
  } finally {
    previewing = false;
    $("rescan").disabled = working;
    updateSelection();
  }
}

async function scanDisk() {
  if (scanController) return;
  const controller = new AbortController();
  scanController = controller;
  alertUser();
  $("scan-button").disabled = true;
  $("cancel-scan").hidden = !host?.callCapability;
  $("scan-meta").textContent = "正在扫描 C 盘，可能需要几分钟";
  try {
    const data = await call("scan", {}, { signal: controller.signal });
    if (!controller.signal.aborted) showAudit(data);
  } catch (error) {
    if (!controller.signal.aborted) alertUser("扫描未完成。 " + String(error));
  } finally {
    scanController = null;
    $("scan-button").disabled = false;
    $("cancel-scan").hidden = true;
    if ($("scan-meta").textContent.startsWith("正在")) {
      $("scan-meta").textContent = controller.signal.aborted ? "已取消扫描" : "扫描未完成";
    }
  }
}

async function prepare() {
  alertUser();
  const groups = [...selected];
  previewing = true;
  updateSelection();
  try {
    const plan = await call("preview", { groups });
    const summary = totals(plan.rows);
    if (!summary.count) {
      alertUser("所选目录已无符合条件的文件。");
      await refreshCandidates();
      return;
    }
    currentPlan = { ...plan, groups };
    $("confirm-summary").textContent = `永久删除 ${summary.count.toLocaleString("zh-CN")} 个文件，预计释放 ${bytes(summary.bytes)}。`;
    $("plan-rows").replaceChildren(...plan.rows.map(row =>
      createRow(names[row.group][0], bytes(row.bytes), row.path)
    ));
    $("confirm-dialog").showModal();
  } catch (error) {
    alertUser(String(error));
  } finally {
    previewing = false;
    updateSelection();
  }
}

async function applyPlan() {
  if (working || !currentPlan) return;
  const { groups, as_of, plan_id } = currentPlan;
  working = true;
  $("apply").disabled = true;
  $("close-confirm").disabled = true;
  $("rescan").disabled = true;
  $("confirm-summary").textContent = "正在等待 HiMind 授权或执行清理。";
  updateSelection();
  try {
    const result = await call("delete", { groups, as_of, plan_id, confirmed: true });
    const sign = result.free_delta < 0 ? "−" : "+";
    $("receipt").textContent = `已删除 ${result.deleted} 个文件（${bytes(result.deleted_bytes)}），跳过 ${result.skipped} 个。本次运行期间 C 盘可用空间变化 ${sign}${bytes(Math.abs(result.free_delta))}。`;
    $("receipt").hidden = false;
    selected.clear();
    await Promise.all([refreshCandidates(), call("volume").then(setSummary).catch(error => alertUser(String(error)))]);
  } catch (error) {
    alertUser(String(error));
  } finally {
    working = false;
    $("apply").disabled = false;
    $("close-confirm").disabled = false;
    $("rescan").disabled = false;
    $("confirm-dialog").close();
    currentPlan = null;
    updateSelection();
  }
}

for (const button of document.querySelectorAll("[data-page]")) {
  button.addEventListener("click", () => showPage(button.dataset.page));
}
$("go-cleanup").addEventListener("click", () => {
  showPage("cleanup");
  document.querySelector('[data-page="cleanup"]').focus();
});
$("rescan").addEventListener("click", () => { alertUser(); refreshCandidates(); });
$("scan-button").addEventListener("click", scanDisk);
$("cancel-scan").addEventListener("click", () => scanController?.abort());
$("prepare").addEventListener("click", prepare);
$("apply").addEventListener("click", applyPlan);
$("close-confirm").addEventListener("click", () => $("confirm-dialog").close());
$("confirm-dialog").addEventListener("cancel", event => { if (working) event.preventDefault(); });
$("confirm-dialog").addEventListener("close", () => { if (!working) currentPlan = null; });

host?.ready?.();
if (bridge) {
  call("volume").then(setSummary).catch(error => alertUser(String(error)));
  refreshCandidates();
} else {
  alertUser("请在 HiMind Agent 中打开此插件。");
  $("used").textContent = "桌面宿主未连接";
  $("candidate-note").textContent = "等待 HiMind Agent 提供数据";
  $("scan-button").disabled = true;
  $("rescan").disabled = true;
}
