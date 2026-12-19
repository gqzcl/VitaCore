import { create, derive, decrypt, encrypt, generate } from "./crypto.js";

// Sync theme with VitaCore admin console preference.
(() => {
  let pref = "auto";
  try {
    const v = localStorage.getItem("vitacore.themePref");
    if (v === "day" || v === "dream" || v === "auto") pref = v;
  } catch {
    // ignore storage errors
  }
  const h = new Date().getHours();
  const theme =
    pref === "day" || pref === "dream" ? pref : h >= 22 || h < 5 ? "dream" : "day";
  document.documentElement.dataset.theme = theme;
})();

const $ = (id) => document.getElementById(id);
const show = (id, visible) => ($(id).hidden = !visible);
const text = (id, s) => ($(id).textContent = s);
const el = (tag, cls, txt) => {
  const n = document.createElement(tag);
  if (cls) n.className = cls;
  if (txt !== undefined) n.textContent = txt;
  return n;
};
const icon = (name, cls = "ic") => {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("class", cls);
  svg.setAttribute("aria-hidden", "true");
  const use = document.createElementNS(ns, "use");
  use.setAttribute("href", "#i-" + name);
  svg.append(use);
  return svg;
};

const ticket = location.hash.slice(1);
const fields = [
  "title",
  "kind",
  "username",
  "site",
  "category",
  "record",
  "notes",
  "alias",
];
const KIND_ORDER = ["网站密码", "API 密钥", "SSH 私钥", "GitHub Token", "其他"];
const KIND_META = {
  网站密码: { icon: "globe", cls: "k-web" },
  "API 密钥": { icon: "key", cls: "k-api" },
  "SSH 私钥": { icon: "terminal", cls: "k-ssh" },
  "GitHub Token": { icon: "github", cls: "k-gh" },
  其他: { icon: "box", cls: "k-other" },
};
const kindMeta = (k) => KIND_META[k] || KIND_META["其他"];

const ACTION_LABELS = {
  initialize: "创建密匣",
  restore: "从备份恢复",
  snapshot: "读取主机快照",
  unlock: "解锁密匣",
  add: "新增凭据",
  edit: "修改凭据",
  delete: "删除凭据",
  reveal: "查看明文",
  copy: "复制凭据",
  export: "下载加密备份",
  audit: "查看操作记录",
  github: "验证 GitHub Token",
};
const STEP_LABELS = {
  inspect: "查看请求",
  claim: "同意请求",
  finish: "完成请求",
  deny: "拒绝请求",
  request: "MCP 发起请求",
};
const PURPOSE_LABELS = {
  add: "新增",
  open: "打开条目",
  github: "验证 GitHub",
  list: "列出别名",
  status: "查询状态",
};
function formatAction(action) {
  if (!action) return "";
  if (ACTION_LABELS[action]) return ACTION_LABELS[action];
  const idx = action.indexOf(":");
  if (idx > 0) {
    const step = action.slice(0, idx);
    const purpose = action.slice(idx + 1);
    if (STEP_LABELS[step] && PURPOSE_LABELS[purpose]) {
      return STEP_LABELS[step] + " · " + PURPOSE_LABELS[purpose];
    }
  }
  return action;
}

const REQUEST_TITLES = {
  add: "MCP 请求新增凭据",
  open: "MCP 请求打开条目",
  github: "MCP 请求验证 GitHub Token",
};

let meta,
  mode,
  proof,
  key,
  doc,
  items = [],
  current,
  pending,
  adding = false,
  busy = false,
  timer,
  deadline = Date.now() + 300000,
  locked = false,
  filter = "all",
  selectedId = null,
  revealed = false,
  revealTimer = null,
  dirty = false,
  multiline = "";

const controller = new AbortController();

function clearRevealTimer() {
  if (revealTimer) {
    clearTimeout(revealTimer);
    revealTimer = null;
  }
}

function lock() {
  if (locked) return;
  locked = true;
  clearRevealTimer();
  controller.abort();
  proof = key = doc = items = current = pending = null;
  document.querySelectorAll("form").forEach((form) => form.reset());
  document.body.replaceChildren();
  location.reload();
}
$("lock").onclick = $("done").onclick = lock;

function resetTimer() {
  clearTimeout(timer);
  deadline = Date.now() + 300000;
  timer = setTimeout(lock, 300000);
}
for (const event of ["pointerdown", "keydown", "input"])
  addEventListener(event, resetTimer);
resetTimer();

function updateCountdown() {
  const active = !!(proof && key && !$("desk").hidden && !locked);
  show("countdown", active);
  if (!active) return;
  const rem = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
  const m = Math.floor(rem / 60);
  const s = String(rem % 60).padStart(2, "0");
  const node = $("countdown");
  node.textContent = m + ":" + s + " 后自动锁定";
  node.classList.toggle("warn", rem < 60);
}
setInterval(updateCountdown, 1000);

document.addEventListener("visibilitychange", () => {
  if (
    document.hidden &&
    (proof || busy || $("master").value || $("code").value || $("admin").value)
  )
    lock();
});
addEventListener("pagehide", () => {
  controller.abort();
  document.body.replaceChildren();
});
addEventListener("pageshow", (e) => {
  if (e.persisted) location.reload();
});

// Toast notifications (popover layer stays above open dialogs).
function toast(msg, tone = "info") {
  if (!msg) return;
  const box = $("toasts");
  for (const prev of box.querySelectorAll(".toast")) {
    if (prev.textContent === msg) prev.remove();
  }
  while (box.childElementCount >= 2) box.firstElementChild.remove();
  const item = el("div", "toast " + tone, msg);
  box.append(item);
  if (typeof box.showPopover === "function") {
    try {
      if (box.matches(":popover-open")) box.hidePopover();
      box.showPopover();
    } catch {
      box.classList.add("open");
    }
  } else {
    box.classList.add("open");
  }
  const ms = tone === "error" ? 6000 : 3500;
  setTimeout(() => {
    item.remove();
    if (!box.childElementCount) {
      if (typeof box.hidePopover === "function") {
        try {
          if (box.matches(":popover-open")) box.hidePopover();
        } catch {
          // ignore
        }
      }
      box.classList.remove("open");
    }
  }, ms);
}

// Custom confirmation dialog replacing window.confirm.
function ask(title, body, okLabel = "确定", danger = false) {
  return new Promise((resolve) => {
    const d = $("ask");
    text("askTitle", title);
    text("askText", body);
    const ok = $("askOk");
    ok.textContent = okLabel;
    ok.className = danger ? "danger-fill" : "primary";
    d.returnValue = "";
    ok.onclick = () => d.close("ok");
    $("askCancel").onclick = () => d.close("");
    d.onclose = () => resolve(d.returnValue === "ok");
    d.showModal();
  });
}

function guard(fn) {
  return async (e) => {
    e?.preventDefault();
    if (busy || locked) return;
    busy = true;
    const btn =
      e?.submitter instanceof HTMLButtonElement
        ? e.submitter
        : e?.currentTarget instanceof HTMLButtonElement
          ? e.currentTarget
          : null;
    if (btn) btn.setAttribute("aria-busy", "true");
    try {
      await fn();
    } catch (err) {
      const msg =
        err?.name === "Error"
          ? err.message
          : "无法完成操作，请检查网络、恢复码或备份文件。";
      toast(msg, "error");
    } finally {
      if (btn) btn.removeAttribute("aria-busy");
      busy = false;
    }
  };
}
const click = (id, fn) => ($(id).onclick = guard(fn));

function adminKey() {
  return (
    meta.local &&
    ["localhost", "127.0.0.1", "[::1]"].includes(location.hostname) &&
    ($("admin").value ||
      localStorage.getItem("vitacore.admin.apiKey") ||
      sessionStorage.getItem("vitacore.session.apiKey"))
  );
}

async function api(action, data = {}) {
  const headers = {
    "Content-Type": "application/json",
    "X-Vault-Proof": proof || "",
  };
  if (
    !meta.owner &&
    (action === "initialize" || action === "restore" || action === "snapshot")
  )
    headers["X-Admin-Api-Key"] = adminKey();
  const r = await fetch("./api", {
    method: "POST",
    headers,
    body: JSON.stringify({ action, revision: meta.revision, ...data }),
    credentials: "same-origin",
    redirect: "error",
    signal: controller.signal,
  });
  if (!r.ok)
    throw Error(
      r.status >= 500 ? "服务暂不可用" : (await r.text()).slice(0, 100),
    );
  const result = await r.json();
  meta.revision = result.revision;
  return result;
}

// Password peek toggles in gate form (no guard needed).
document.querySelectorAll(".peek").forEach((btn) => {
  btn.addEventListener("click", () => {
    const input = $(btn.dataset.for);
    if (!input) return;
    const nextShow = input.type === "password";
    input.type = nextShow ? "text" : "password";
    btn.setAttribute("aria-pressed", String(nextShow));
    btn.replaceChildren(icon(nextShow ? "eye-off" : "eye"));
  });
});

function updateStrength() {
  const pass = $("master").value;
  const len = [...pass].length;
  const pct = Math.min(100, (len / 20) * 100);
  const bar = $("meterBar");
  bar.style.width = pct + "%";
  const okLen = len >= 15;
  bar.classList.toggle("ok", okLen);
  const mt = $("meterText");
  mt.textContent = "已输入 " + len + " 个字符，至少 15 个";
  mt.classList.toggle("ok", okLen);

  const again = $("again").value;
  const match = $("matchText");
  if (!again) {
    match.textContent = "";
    match.classList.remove("ok", "bad");
  } else if (pass === again) {
    match.textContent = "两次输入一致";
    match.classList.add("ok");
    match.classList.remove("bad");
  } else {
    match.textContent = "两次输入不一致";
    match.classList.add("bad");
    match.classList.remove("ok");
  }
}
$("master").addEventListener("input", () => {
  if (mode !== "unlock") updateStrength();
});
$("again").addEventListener("input", updateStrength);
$("file").addEventListener("change", () => {
  const f = $("file").files[0];
  text("fileName", f ? f.name : "未选择文件，将读取主机当前数据");
});

$("saved").addEventListener("change", () => {
  $("done").disabled = !$("saved").checked;
});
click("copyCode", async () => {
  await navigator.clipboard.writeText(textContentOf("recovery"));
  toast("已复制恢复码，请妥善离线保存。", "ok");
});
const textContentOf = (id) => $(id).textContent || "";

function resetPeeks() {
  document.querySelectorAll(".peek").forEach((btn) => {
    const input = $(btn.dataset.for);
    if (input) input.type = "password";
    btn.setAttribute("aria-pressed", "false");
    btn.replaceChildren(icon("eye"));
  });
}

function gate(next) {
  mode = next;
  const setup = mode !== "unlock";
  const canManage = meta.local || meta.owner;
  const enabled = canManage || !setup;
  show("gate", true);
  show("home", canManage);
  show("setup", setup);
  show("access", enabled);
  show("restore", canManage);
  show("backup", mode === "restore");
  show("adminLabel", meta.local && !adminKey());
  resetPeeks();
  if (setup) updateStrength();
  text("fileName", "未选择文件，将读取主机当前数据");
  text("restore", mode === "restore" ? "返回" : "从备份恢复");
  text(
    "heading",
    enabled
      ? { initialize: "创建密匣", unlock: "解锁密匣", restore: "恢复密匣" }[
          mode
        ]
      : "等待管理员初始化",
  );
  text("passwordLabel", setup ? "新主密码" : "主密码");
  text(
    "hint",
    !enabled
      ? "请先在 VitaCore 管理台的「07 密匣」中创建密匣。"
      : setup
        ? "使用至少 15 个字符的独立长口令。请勿复用登录密码。"
        : "仅在自己的设备上解锁。请勿把主密码发到对话里。解锁需派生密钥，约 1 秒。",
  );
  text(
    "enter",
    mode === "restore" ? "恢复并更换密钥" : setup ? "创建密匣" : "解锁",
  );
}

click("restore", () => {
  $("access").reset();
  gate(
    mode === "restore" ? (meta.revision ? "unlock" : "initialize") : "restore",
  );
});

const aliases = (rows) => rows.map((i) => i.alias).filter(Boolean);

$("access").onsubmit = guard(async () => {
  const pass = $("master").value;
  if (mode !== "unlock") {
    if ([...pass].length < 15 || pass !== $("again").value)
      throw Error("主密码至少 15 个字符，两次输入须一致。");
    if (!meta.owner && !adminKey()) throw Error("请连接本机管理员凭据。");
    let rows = [];
    if (mode === "restore") {
      const file = $("file").files[0];
      if (
        (!file && !meta.revision) ||
        file?.size > 4 * 1024 * 1024 ||
        !$("code").value.trim()
      )
        throw Error("请选择备份并输入恢复码。");
      const backup = file
        ? JSON.parse(await file.text())
        : { version: 1, ...(await api("snapshot")).document };
      if (backup.version !== 1) throw Error("备份版本不支持");
      rows = (await decrypt(backup, null, $("code").value.trim())).items;
      const ok = await ask(
        "确认恢复并覆盖密匣？",
        "用备份中的 " +
          rows.length +
          " 条凭据替换整个密匣？当前数据将被覆盖，旧恢复码无法解开新备份。",
        "替换密匣",
        true,
      );
      if (!ok) return;
    }
    const fresh = await create(pass, rows);
    proof = fresh.proof;
    doc = fresh.doc;
    await api(mode, { ...doc, aliases: aliases(rows) });
    $("access").reset();
    show("gate", false);
    show("receipt", true);
    $("saved").checked = false;
    $("done").disabled = true;
    text("recovery", fresh.code);
    return;
  }
  const derived = await derive(pass, meta.salt);
  $("access").reset();
  proof = derived.proof;
  doc = (await api("unlock")).document;
  const opened = await decrypt(doc, derived.key);
  items = opened.items;
  key = opened.key;
  filter = "all";
  selectedId = null;
  revealed = false;
  clearRevealTimer();
  dirty = false;
  show("backupNag", false);
  show("gate", false);
  show("desk", true);
  show("lock", true);
  updateCountdown();
  render();
  if (ticket) {
    pending = await api("inspect", { ticket });
    const purpose = {
      add: "打开新增表单，保存后回报完成。",
      open: "打开条目，内容仅在这里显示。",
      github:
        "向 https://api.github.com/user 发送所选 GitHub Token，验证是否有效。模型仅收到成功或失败。",
    };
    text("requestTitle", REQUEST_TITLES[pending.purpose] || "待确认的 MCP 请求");
    text(
      "purpose",
      (pending.alias ? "「" + pending.alias + "」 · " : "") +
        (purpose[pending.purpose] || ""),
    );
    show("request", true);
  }
});

async function download() {
  await api("export");
  const { salt, wrapped, recovery, ciphertext } = doc;
  const a = document.createElement("a");
  a.href = URL.createObjectURL(
    new Blob(
      [JSON.stringify({ version: 1, salt, wrapped, recovery, ciphertext })],
      { type: "application/json" },
    ),
  );
  a.download = "vita-vault-" + meta.revision + ".json";
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 30000);
  dirty = false;
  show("backupNag", false);
  toast("已下载加密备份", "ok");
}
click("export", download);
click("download", download);
click("nagExport", download);

async function copySecret(item) {
  await api("copy", { item: item.id });
  await navigator.clipboard.writeText(item.secret);
  toast("已复制。注意剪贴板历史和跨设备同步。", "ok");
}

function select(item) {
  selectedId = item ? item.id : null;
  revealed = false;
  clearRevealTimer();
  $("desk").classList.toggle("show-detail", !!selectedId);
  render();
}

function matchesQuery(row, q) {
  if (!q) return true;
  return fields.some((f) => f !== "notes" && row[f]?.toLowerCase().includes(q));
}

function renderFilters() {
  const box = $("filters");
  box.replaceChildren();
  const counts = new Map();
  let shared = 0;
  for (const row of items) {
    const k = row.kind || "其他";
    counts.set(k, (counts.get(k) || 0) + 1);
    if (row.alias) shared++;
  }
  const makeChip = (id, label, count) => {
    const b = el("button", "filter-chip");
    b.type = "button";
    b.setAttribute("aria-pressed", String(filter === id));
    b.append(document.createTextNode(label));
    if (count !== undefined) b.append(el("span", "cnt", String(count)));
    b.onclick = () => {
      filter = id;
      render();
    };
    return b;
  };
  box.append(makeChip("all", "全部", items.length));
  const seen = new Set();
  for (const k of KIND_ORDER) {
    if (counts.has(k)) {
      seen.add(k);
      box.append(makeChip("kind:" + k, k, counts.get(k)));
    }
  }
  for (const [k, c] of counts) {
    if (!seen.has(k)) box.append(makeChip("kind:" + k, k, c));
  }
  if (shared > 0) box.append(makeChip("shared", "已共享", shared));
  text("stats", "共 " + items.length + " 条 · 已共享 " + shared);
}

function render() {
  if (filter.startsWith("kind:")) {
    const k = filter.slice(5);
    if (!items.some((r) => (r.kind || "其他") === k)) filter = "all";
  } else if (filter === "shared" && !items.some((r) => r.alias)) {
    filter = "all";
  }
  renderFilters();

  const q = $("search").value.toLowerCase();
  const filtered = items.filter((row) => {
    if (!matchesQuery(row, q)) return false;
    if (filter === "shared") return !!row.alias;
    if (filter.startsWith("kind:")) return (row.kind || "其他") === filter.slice(5);
    return true;
  });

  const list = $("list");
  list.replaceChildren();
  for (const i of filtered) {
    const row = el("div", "row" + (i.id === selectedId ? " on" : ""));
    row.setAttribute("role", "option");
    row.setAttribute("aria-selected", String(i.id === selectedId));

    const main = el("button", "row-main");
    main.type = "button";
    const km = kindMeta(i.kind);
    const g = el("span", "glyph " + km.cls);
    g.append(icon(km.icon));
    const metaBox = el("span", "row-meta");
    metaBox.append(el("b", "", i.title));
    const sub = i.username || i.site || i.category || i.kind || "";
    if (sub) metaBox.append(el("small", "", sub));
    main.append(g, metaBox);
    if (i.alias) main.append(el("span", "badge", "MCP · " + i.alias));
    main.onclick = () => select(i);

    const quick = el("button", "icon-btn quick");
    quick.type = "button";
    quick.title = "复制密钥";
    quick.setAttribute("aria-label", "复制「" + i.title + "」的密钥");
    quick.append(icon("copy"));
    quick.onclick = guard(() => copySecret(i));

    row.append(main, quick);
    list.append(row);
  }

  if (!filtered.length) {
    const empty = el("div", "list-empty");
    if (!items.length) {
      empty.append(
        el("b", "", "密匣还是空的"),
        el("p", "muted", "点击「新增」保存你的第一条凭据。"),
      );
    } else {
      empty.append(
        el("b", "", "没有匹配的凭据"),
        el("p", "muted", "换个关键词或切换筛选条件试试。"),
      );
    }
    list.append(empty);
  }

  renderDetail();
}
$("search").oninput = render;

function formatUpdated(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString();
}

function makeDetailField(label, valueEl, actions = []) {
  const row = el("div", "field-row");
  const main = el("div", "field-main");
  main.append(el("dt", "", label));
  const dd = el("dd");
  dd.append(valueEl);
  main.append(dd);
  row.append(main);
  if (actions.length) {
    const act = el("div", "field-actions");
    for (const a of actions) act.append(a);
    row.append(act);
  }
  return row;
}

function renderDetail() {
  const panel = $("detail");
  panel.replaceChildren();
  const item = items.find((r) => r.id === selectedId);
  if (!item) {
    selectedId = null;
    $("desk").classList.remove("show-detail");
    const empty = el("div", "detail-empty");
    empty.append(icon("shield", "ic empty-ic"));
    if (!items.length) {
      empty.append(el("h2", "", "还没有凭据"));
      empty.append(
        el("p", "muted", "所有条目仅在你的浏览器内加解密，主密码不会离开本机。"),
      );
      const btn = el("button", "primary");
      btn.type = "button";
      btn.append(icon("plus"), el("span", "", "新增第一条凭据"));
      btn.onclick = guard(() => edit(null));
      empty.append(btn);
    } else {
      empty.append(el("h2", "", "选择一条凭据查看"));
      empty.append(el("p", "muted", "点击左侧列表查看详情，或直接悬停复制密钥。"));
    }
    panel.append(empty);
    return;
  }

  const km = kindMeta(item.kind);
  const head = el("header", "detail-head");
  const backBtn = el("button", "icon-btn back");
  backBtn.type = "button";
  backBtn.setAttribute("aria-label", "返回列表");
  backBtn.append(icon("back"));
  backBtn.onclick = () => select(null);

  const glyph = el("span", "glyph lg " + km.cls);
  glyph.append(icon(km.icon));

  const titleBox = el("div", "detail-title");
  titleBox.append(el("h2", "", item.title));
  const tags = el("div", "tags");
  tags.append(el("span", "tag", item.kind || "其他"));
  if (item.category) tags.append(el("span", "tag", item.category));
  tags.append(
    el(
      "span",
      item.alias ? "tag shared" : "tag",
      item.alias ? "MCP 别名 · " + item.alias : "私有",
    ),
  );
  titleBox.append(tags);

  const editBtn = el("button", "ghost");
  editBtn.type = "button";
  editBtn.append(icon("edit"), el("span", "", "编辑"));
  editBtn.onclick = guard(() => edit(item));

  head.append(backBtn, glyph, titleBox, editBtn);
  panel.append(head);

  const dl = el("dl", "fields");

  if (item.username) {
    const cp = el("button", "ghost sm");
    cp.type = "button";
    cp.append(icon("copy"), el("span", "", "复制"));
    cp.onclick = guard(async () => {
      await navigator.clipboard.writeText(item.username);
      toast("已复制账号", "ok");
    });
    dl.append(makeDetailField("账号", el("span", "val", item.username), [cp]));
  }

  // Secret row
  const secretWrap = el("div", "secret-wrap");
  if (revealed) {
    secretWrap.append(el("pre", "secret", item.secret));
    secretWrap.append(el("small", "muted auto-hide-note", "30 秒后自动隐藏"));
  } else {
    secretWrap.append(el("span", "val masked-dots", "••••••••••••"));
  }
  const toggleBtn = el("button", "ghost sm");
  toggleBtn.type = "button";
  toggleBtn.append(
    icon(revealed ? "eye-off" : "eye"),
    el("span", "", revealed ? "隐藏" : "显示"),
  );
  toggleBtn.onclick = guard(async () => {
    if (!revealed) {
      await api("reveal", { item: item.id });
      revealed = true;
      clearRevealTimer();
      revealTimer = setTimeout(() => {
        revealed = false;
        revealTimer = null;
        if (selectedId === item.id) renderDetail();
      }, 30000);
    } else {
      revealed = false;
      clearRevealTimer();
    }
    renderDetail();
  });

  const cpSecret = el("button", "sm");
  cpSecret.type = "button";
  cpSecret.append(icon("copy"), el("span", "", "复制"));
  cpSecret.onclick = guard(() => copySecret(item));

  dl.append(makeDetailField("密码或密钥", secretWrap, [toggleBtn, cpSecret]));

  if (item.site) {
    const acts = [];
    if (/^https?:\/\//i.test(item.site)) {
      const a = el("a", "btn ghost sm");
      a.href = item.site;
      a.target = "_blank";
      a.rel = "noopener noreferrer";
      a.append(icon("link"), el("span", "", "打开"));
      acts.push(a);
    }
    dl.append(makeDetailField("网址或服务", el("span", "val", item.site), acts));
  }

  if (item.category) {
    dl.append(makeDetailField("分类", el("span", "val", item.category)));
  }
  if (item.record) {
    dl.append(makeDetailField("关联档案编号", el("span", "val mono", item.record)));
  }
  if (item.notes) {
    dl.append(makeDetailField("备注", el("p", "val notes", item.notes)));
  }
  if (item.alias) {
    dl.append(
      makeDetailField("MCP 别名", el("span", "val mono", item.alias)),
    );
  }
  if (item.updated) {
    dl.append(
      makeDetailField("最后更新", el("span", "val muted", formatUpdated(item.updated))),
    );
  }

  panel.append(dl);
}

// Keyboard shortcuts
addEventListener("keydown", (e) => {
  if ($("desk").hidden || document.querySelector("dialog[open]")) return;
  const tag = document.activeElement?.tagName;
  if (e.key === "/" && tag !== "INPUT" && tag !== "TEXTAREA" && tag !== "SELECT") {
    e.preventDefault();
    $("search").focus();
  } else if (e.key === "Escape" && document.activeElement === $("search")) {
    if ($("search").value) {
      $("search").value = "";
      render();
    }
  }
});

// Editor dialog & secret masking logic (preserved verbatim)
$("masked").onpaste = (e) => {
  const pasted = e.clipboardData.getData("text");
  if (/[\r\n]/.test(pasted)) {
    e.preventDefault();
    display(pasted, false);
  }
};
$("masked").oninput = () => {
  multiline = "";
  $("masked").placeholder = "";
};
const value = () =>
  $("secret").hidden ? multiline || $("masked").value : $("secret").value;
function display(secret, visible) {
  multiline = !visible && /[\r\n]/.test(secret) ? secret : "";
  $("masked").placeholder = multiline ? "已有多行密钥，点击显示编辑" : "";
  $("masked").value = visible || multiline ? "" : secret;
  $("secret").value = visible ? secret : "";
  show("masked", !visible);
  show("secret", visible);
  const showBtn = $("show");
  showBtn.replaceChildren(
    icon(visible ? "eye-off" : "eye"),
    el("span", "", visible ? "隐藏" : "显示"),
  );
}
function edit(i) {
  current = i;
  text("caption", i ? "编辑凭据" : "新增凭据");
  for (const f of fields)
    $(f).value = i?.[f] ?? (f === "kind" ? "网站密码" : "");
  display(i?.secret || "", false);
  show("remove", !!i);
  $("editor").showModal();
}
click("add", () => edit(null));
click("show", async () => {
  const visible = $("secret").hidden;
  if (visible && current) await api("reveal", { item: current.id });
  display(value(), visible);
});
click("generate", async () => {
  if (
    !value() ||
    (await ask("生成随机密码", "替换输入框中的内容？", "替换", false))
  ) {
    display(generate(), false);
    toast("已生成随机密码", "info");
  }
});
click("copy", async () => {
  if (current) await api("copy", { item: current.id });
  await navigator.clipboard.writeText(value());
  toast("已复制。注意剪贴板历史和跨设备同步。", "ok");
});

function clearEditor() {
  $("entry").reset();
  display("", false);
  current = null;
  adding = false;
  $("editor").close();
}
async function finish(ok) {
  await api("finish", { ticket, result: ok ? "completed" : "failed" });
  toast(ok ? "已完成请求。" : "请求未完成。", ok ? "ok" : "error");
}
async function cancel() {
  const report = adding;
  clearEditor();
  if (report) await finish(false);
}
click("cancel", cancel);
$("editor").oncancel = guard(cancel);

async function save(remove) {
  const row = {
    id: current?.id || crypto.randomUUID(),
    secret: value(),
    updated: new Date().toISOString(),
  };
  for (const f of fields) row[f] = $(f).value.trim();
  if (!remove && (!row.title || !row.secret)) throw Error("请填写名称和凭据。");
  if (!remove && row.alias && row.alias !== current?.alias) {
    const ok = await ask(
      "共享别名给 MCP？",
      "允许 MCP 查询别名「" + row.alias + "」？别名将以明文保存。",
      "允许共享",
      false,
    );
    if (!ok) return;
  }
  const next = items.filter((i) => i.id !== row.id);
  if (!remove) next.unshift(row);
  const ciphertext = await encrypt(key, next);
  await api(remove ? "delete" : current ? "edit" : "add", {
    item: row.id,
    ciphertext,
    aliases: aliases(next),
  });
  const report = adding;
  doc.ciphertext = ciphertext;
  items = next;
  selectedId = remove ? null : row.id;
  revealed = false;
  clearRevealTimer();
  dirty = true;
  show("backupNag", true);
  clearEditor();
  render();
  toast("已保存。记得更新加密备份。", "ok");
  if (report) await finish(true);
}
$("entry").onsubmit = guard(() => save(false));
click("remove", async () => {
  const ok = await ask(
    "删除这条凭据？",
    "删除这条凭据？已有的离线备份仍保留原内容。",
    "删除",
    true,
  );
  if (ok) return save(true);
});

click("deny", async () => {
  await api("deny", { ticket });
  show("request", false);
  toast("已拒绝请求。", "info");
});

click("allow", async () => {
  const i = items.find((row) => row.alias === pending.alias && row.alias);
  if (pending.purpose !== "add" && !i) throw Error("别名已撤销。");
  if (pending.purpose === "github") {
    if (i.kind !== "GitHub Token") throw Error("仅允许使用 GitHub Token。");
    const ok = await ask(
      "验证 GitHub Token",
      "允许将「" +
        i.title +
        "」的令牌发送一次到 https://api.github.com/user 吗？",
      "允许发送",
      false,
    );
    if (!ok) return;
  }
  await api("claim", { ticket, item: i?.id });
  show("request", false);
  if (pending.purpose === "add") {
    adding = true;
    edit(null);
    return;
  }
  if (pending.purpose === "open") {
    select(i);
    await finish(true);
    return;
  }
  await api("github", { item: i.id });
  let ok = false;
  try {
    const r = await fetch("https://api.github.com/user", {
      headers: { Authorization: "Bearer " + i.secret },
      redirect: "error",
      credentials: "omit",
      cache: "no-store",
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]),
    });
    ok = r.ok;
  } finally {
    await finish(ok);
  }
});

function formatEventTime(iso) {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return String(iso || "");
  const p = (n) => String(n).padStart(2, "0");
  return p(d.getMonth() + 1) + "-" + p(d.getDate()) + " " + p(d.getHours()) + ":" + p(d.getMinutes());
}

click("audit", async () => {
  const { events } = await api("audit");
  const list = $("events");
  list.replaceChildren();
  for (const e of events) {
    const li = el("li", "event-item");
    li.append(el("time", "", formatEventTime(e.occurred_at)));
    const main = el("div", "event-main");
    main.append(el("span", "event-label", formatAction(e.action)));
    const title = items.find((i) => i.id === e.item)?.title;
    if (title) main.append(el("small", "muted", title));
    li.append(main);
    if (e.client) li.append(el("span", "chip", e.client));
    list.append(li);
  }
  if (!list.childElementCount) {
    list.append(el("li", "event-empty muted", "暂无操作记录"));
  }
  $("history").showModal();
});
click("close", () => $("history").close());

async function boot() {
  if (busy || locked) return;
  busy = true;
  try {
    if (!crypto.subtle) throw Error("请通过 HTTPS 或本机回环地址打开。");
    const r = await fetch("./api", {
      credentials: "same-origin",
      redirect: "error",
    });
    if (!r.ok) throw Error("密匣暂不可用");
    meta = await r.json();
    show("boot", false);
    gate(meta.revision ? "unlock" : "initialize");
  } catch (err) {
    const msg =
      err?.name === "Error"
        ? err.message
        : "无法连接密匣，请检查网络或刷新重试。";
    $("boot").classList.add("failed");
    text("bootText", msg);
    toast(msg, "error");
  } finally {
    busy = false;
  }
}
boot();
