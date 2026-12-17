import { create, derive, decrypt, encrypt, generate } from "./crypto.js";
const $ = (id) => document.getElementById(id);
const show = (id, visible) => ($(id).hidden = !visible);
const text = (id, s) => ($(id).textContent = s);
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
let meta,
  mode,
  proof,
  key,
  doc,
  items,
  current,
  pending,
  adding = false,
  busy = false,
  timer,
  locked = false;
const controller = new AbortController();
function lock() {
  if (locked) return;
  locked = true;
  controller.abort();
  proof = key = doc = items = current = pending = null;
  document.querySelectorAll("form").forEach((form) => form.reset());
  document.body.replaceChildren();
  location.reload();
}
$("lock").onclick = $("done").onclick = lock;
function resetTimer() {
  clearTimeout(timer);
  timer = setTimeout(lock, 300000);
}
for (const event of ["pointerdown", "keydown", "input"])
  addEventListener(event, resetTimer);
resetTimer();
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
function notify(s) {
  text("message", s);
  show("message", !!s);
}
function guard(fn) {
  return async (e) => {
    e?.preventDefault();
    if (busy || locked) return;
    busy = true;
    notify("");
    try {
      await fn();
    } catch (err) {
      const msg =
        err.name === "Error"
          ? err.message
          : "无法完成操作，请检查网络、恢复码或备份文件。";
      if (document.querySelector("dialog[open]")) alert(msg);
      else notify(msg);
    } finally {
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
  if (!meta.owner && (action === "initialize" || action === "restore" || action === "snapshot"))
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
        : "仅在自己的设备上解锁。请勿把主密码发到对话里。",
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
      if (
        !confirm(
          "用备份中的 " +
            rows.length +
            " 条凭据替换整个密匣？当前数据将被覆盖，旧恢复码无法解开新备份。",
        )
      )
        return;
    }
    const fresh = await create(pass, rows);
    proof = fresh.proof;
    doc = fresh.doc;
    await api(mode, { ...doc, aliases: aliases(rows) });
    $("access").reset();
    show("gate", false);
    show("receipt", true);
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
  show("gate", false);
  show("desk", true);
  show("lock", true);
  render();
  if (ticket) {
    pending = await api("inspect", { ticket });
    const purpose = {
      add: "打开新增表单，保存后回报完成。",
      open: "打开条目，内容仅在这里显示。",
      github:
        "向 https://api.github.com/user 发送所选 GitHub Token，验证是否有效。模型仅收到成功或失败。",
    };
    text(
      "purpose",
      (pending.alias ? "「" + pending.alias + "」 · " : "") +
        purpose[pending.purpose],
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
}
click("export", download);
click("download", download);
function render() {
  const q = $("search").value.toLowerCase();
  $("list").replaceChildren();
  for (const i of items.filter((row) =>
    fields.some((f) => f !== "notes" && row[f]?.toLowerCase().includes(q)),
  )) {
    const b = document.createElement("button"),
      small = document.createElement("small");
    b.textContent = i.title;
    small.textContent = [i.category, i.kind, i.alias ? "已共享别名" : "私有"]
      .filter(Boolean)
      .join(" · ");
    b.append(small);
    b.onclick = guard(() => edit(i));
    $("list").append(b);
  }
  if (!$("list").childElementCount)
    text(
      "list",
      items.length ? "没有匹配的凭据" : "密匣还是空的。点击「新增凭据」开始。",
    );
}
$("search").oninput = render;
let multiline = "";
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
  text("show", visible ? "隐藏" : "显示");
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
click("generate", () => {
  if (!value() || confirm("替换输入框中的内容？")) display(generate(), false);
});
click("copy", async () => {
  if (current) await api("copy", { item: current.id });
  await navigator.clipboard.writeText(value());
  alert("已复制。请注意系统剪贴板历史和跨设备同步。");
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
  notify(ok ? "已完成请求。" : "请求未完成。");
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
  if (
    !remove &&
    row.alias &&
    row.alias !== current?.alias &&
    !confirm("允许 MCP 查询别名「" + row.alias + "」？别名将以明文保存。")
  )
    return;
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
  clearEditor();
  render();
  notify("已保存变更，请及时更新加密备份。");
  if (report) await finish(true);
}
$("entry").onsubmit = guard(() => save(false));
click("remove", () => {
  if (confirm("删除这条凭据？已有的离线备份仍保留原内容。")) return save(true);
});
click("deny", async () => {
  await api("deny", { ticket });
  show("request", false);
  notify("已拒绝请求。");
});
click("allow", async () => {
  const i = items.find((row) => row.alias === pending.alias && row.alias);
  if (pending.purpose !== "add" && !i) throw Error("别名已撤销。");
  if (pending.purpose === "github") {
    if (i.kind !== "GitHub Token") throw Error("仅允许使用 GitHub Token。");
    if (
      !confirm(
        "允许将「" +
          i.title +
          "」的令牌发送一次到 https://api.github.com/user 吗？",
      )
    )
      return;
  }
  await api("claim", { ticket, item: i?.id });
  show("request", false);
  if (pending.purpose === "add") {
    adding = true;
    edit(null);
    return;
  }
  if (pending.purpose === "open") {
    edit(i);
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
click("audit", async () => {
  const { events } = await api("audit");
  $("events").replaceChildren();
  for (const e of events) {
    const p = document.createElement("p");
    p.textContent = [
      new Date(e.occurred_at).toLocaleString(),
      e.client,
      e.action,
      items.find((i) => i.id === e.item)?.title,
    ]
      .filter(Boolean)
      .join(" · ");
    $("events").append(p);
  }
  $("history").showModal();
});
click("close", () => $("history").close());
guard(async () => {
  if (!crypto.subtle) throw Error("请通过 HTTPS 或本机回环地址打开。");
  const r = await fetch("./api", { credentials: "same-origin", redirect: "error" });
  if (!r.ok) throw Error("密匣暂不可用");
  meta = await r.json();
  gate(meta.revision ? "unlock" : "initialize");
})();
