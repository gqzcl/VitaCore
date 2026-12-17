import test from "node:test";
import assert from "node:assert/strict";
import { create, derive, decrypt, encrypt, generate } from "./ui/crypto.js";

test("v1 password, recovery, corruption and key separation", async () => {
  const pass = generate(),
    items = [{ id: "1", title: "测试", secret: generate() }];
  const { doc, proof, code } = await create(pass, items);
  const auth = await derive(pass, doc.salt);
  assert.equal(proof, auth.proof);
  for (const s of [pass, proof, code, items[0].secret])
    assert(!JSON.stringify(doc).includes(s));
  const opened = await decrypt(doc, auth.key);
  assert.deepEqual(opened.items, items);
  assert.notEqual(await encrypt(opened.key, items), doc.ciphertext);
  assert.deepEqual((await decrypt(doc, null, code)).items, items);
  await assert.rejects(decrypt(doc, null, proof));
  await assert.rejects(decrypt(doc, (await derive(generate(), doc.salt)).key));
  await assert.rejects(
    decrypt({ ...doc, ciphertext: doc.ciphertext.slice(4) }, auth.key),
  );
});
