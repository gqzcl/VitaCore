const utf = new TextEncoder();
const random = (n) => crypto.getRandomValues(new Uint8Array(n));
export const generate = () => b64(random(24));
const b64 = (bytes) => {
  let s = "";
  for (let i = 0; i < bytes.length; i += 8192)
    s += String.fromCharCode(...bytes.subarray(i, i + 8192));
  return btoa(s);
};
const bytes = (s) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0));
const aes = (raw) =>
  crypto.subtle.importKey("raw", raw, "AES-GCM", false, ["encrypt", "decrypt"]);
const params = (label, iv) => ({
  name: "AES-GCM",
  iv,
  additionalData: utf.encode("vitacore/v1/" + label),
});
async function seal(key, label, data) {
  const iv = random(12);
  const body = new Uint8Array(
    await crypto.subtle.encrypt(params(label, iv), key, data),
  );
  const out = new Uint8Array(12 + body.length);
  out.set(iv);
  out.set(body, 12);
  return b64(out);
}
async function read(key, label, text) {
  const data = bytes(text);
  return new Uint8Array(
    await crypto.subtle.decrypt(
      params(label, data.slice(0, 12)),
      key,
      data.slice(12),
    ),
  );
}
export async function derive(password, salt) {
  const base = await crypto.subtle.importKey(
    "raw",
    utf.encode(password),
    "PBKDF2",
    false,
    ["deriveBits"],
  );
  const root = await crypto.subtle.deriveBits(
    { name: "PBKDF2", hash: "SHA-256", salt: bytes(salt), iterations: 600000 },
    base,
    256,
  );
  const material = await crypto.subtle.importKey("raw", root, "HKDF", false, [
    "deriveBits",
  ]);
  const sub = async (label) =>
    new Uint8Array(
      await crypto.subtle.deriveBits(
        {
          name: "HKDF",
          hash: "SHA-256",
          salt: bytes(salt),
          info: utf.encode("vitacore/v1/" + label),
        },
        material,
        256,
      ),
    );
  return { proof: b64(await sub("proof")), key: await aes(await sub("key")) };
}
export const encrypt = (key, items) =>
  seal(key, "items", utf.encode(JSON.stringify(items)));
export async function create(password, items) {
  const salt = b64(random(32)),
    recoveryKey = random(32),
    raw = random(32);
  const { proof, key } = await derive(password, salt);
  const wrapped = await seal(key, "master", raw);
  const recovery = await seal(await aes(recoveryKey), "recovery", raw);
  const ciphertext = await encrypt(await aes(raw), items);
  return {
    proof,
    code: b64(recoveryKey),
    doc: { salt, wrapped, recovery, ciphertext },
  };
}
export async function decrypt(doc, master, code) {
  const raw = code
    ? await read(await aes(bytes(code)), "recovery", doc.recovery)
    : await read(master, "master", doc.wrapped);
  const key = await aes(raw);
  const items = JSON.parse(
    new TextDecoder().decode(await read(key, "items", doc.ciphertext)),
  );
  if (
    !Array.isArray(items) ||
    items.some(
      (i) =>
        !i.id || typeof i.secret !== "string" || typeof i.title !== "string",
    )
  )
    throw Error("备份内容无效");
  return { key, items };
}
