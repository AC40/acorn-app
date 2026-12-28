import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { afterEach, test } from "node:test";
import relay, { FIELDS, plain, read } from "./relay.js";

const real = globalThis.fetch;
afterEach(() => { globalThis.fetch = real; });

const limiter = (success, keys = []) => ({ limit: async ({ key }) => { keys.push(key); return { success }; } });

async function send(input, { status = 201, env = {}, method = "POST" } = {}) {
  const calls = [];
  globalThis.fetch = async (url, o) => { calls.push({ url, method: o.method, auth: o.headers.authorization, data: JSON.parse(o.body) }); return new Response("{}", { status }); };
  const request = new Request("https://relay.test/", { method, headers: { "cf-connecting-ip": "203.0.113.9" }, body: method === "POST" ? (typeof input === "string" ? input : JSON.stringify(input)) : undefined });
  const answer = await relay.fetch(request, { REPO: "me/feedback", GITHUB_TOKEN: "secret", PER_SENDER: limiter(true), ALL: limiter(true), ...env });
  return { status: answer.status, text: await answer.text(), calls };
}
const report = { kind: "problem", text: "The pairing code was refused.\nTwice.", app: { version: "0.2.0 (512)", system: "macOS 26.1", device: "Mac" } };

test("a report becomes an issue", async () => {
  const r = await send({ ...report, contact: "tom@example.com" });
  assert.equal(r.status, 201);
  assert.equal(r.calls.length, 1);
  const { url, auth, data } = r.calls[0];
  assert.equal(url, "https://api.github.com/repos/me/feedback/issues");
  assert.equal(auth, "Bearer secret");
  assert.equal(data.title, "Problem: The pairing code was refused.");
  assert.deepEqual(data.labels, ["problem"]);
  assert.match(data.body, /^> The pairing code was refused\.\n> Twice\.\n\n- Acorn: 0\.2\.0 \(512\)\n- System: macOS 26\.1\n- Device: Mac\n- Answer to: tom@\u200bexample\.com$/);
});

test("the address of the sender and unknown fields are not stored", async () => {
  const r = await send({ ...report, app: { ...report.app, host: "my-server.example" }, extra: "x9x9" });
  assert.doesNotMatch(JSON.stringify(r.calls), /203\.0\.113|my-server|x9x9/);
});

test("a picture is stored first and shown in the issue", async () => {
  const r = await send({ ...report, picture: "/9j/4AAQSkZJRg==" });
  assert.equal(r.status, 201);
  assert.match(r.calls[0].url, /\/contents\/pictures\/\d{4}-\d\d-\d\d-[0-9a-f-]{36}\.jpg$/);
  assert.equal(r.calls[0].method, "PUT");
  const path = r.calls[0].url.split("/contents/")[1];
  assert.ok(r.calls[1].data.body.includes(`![Screenshot](https://github.com/me/feedback/blob/main/${path}?raw=true)`));
});

test("diagnostics are a text file of their own", async () => {
  const r = await send({ ...report, diagnostics: "Server\n  Äcorn <b>\u0007 0.3.0\r\n" + "x".repeat(20_000) });
  assert.equal(r.status, 201);
  assert.match(r.calls[0].url, /\/contents\/diagnostics\/\d{4}-\d\d-\d\d-[0-9a-f-]{36}\.txt$/);
  assert.equal(Buffer.from(r.calls[0].data.content, "base64").toString(), "Server\n  Äcorn <b> 0.3.0\n" + "x".repeat(20_000));
  const path = r.calls[0].url.split("/contents/")[1];
  assert.ok(r.calls[1].data.body.endsWith(`[Diagnostics](https://github.com/me/feedback/blob/main/${path})`));
});

test("docs/PRIVACY.md lists every field", () => {
  const doc = readFileSync(new URL("../docs/PRIVACY.md", import.meta.url), "utf8");
  const feedback = doc.slice(doc.indexOf("## Feedback"), doc.indexOf("## Anonymous numbers"));
  assert.deepEqual([...feedback.matchAll(/^\| `(\w+)` \|/gm)].map((m) => m[1]), FIELDS);
  assert.deepEqual(Object.keys(read({ ...report, contact: "x", picture: "/9j/4AAQSkZJRg==", diagnostics: "x" })).sort(), [...FIELDS].sort());
});

test("text of a stranger stays text", () => {
  const out = plain("@everyone <!-- hidden --> ![x](https://evil.test/a.png) `run`");
  assert.doesNotMatch(out, /@everyone|<!--|(?<!\\)!\[|(?<!\\)`/);
});

test("what is no feedback is refused, and GitHub is not asked", async () => {
  const bad = ["{", "null", {}, { ...report, kind: "toString" }, { ...report, text: "  " }, { ...report, text: "a".repeat(5001) }, { ...report, picture: "iVBORw0KGgo=" }, { ...report, picture: "/9j/" + "A".repeat(2_600_000) }, { ...report, diagnostics: "a".repeat(100_001) }];
  for (const input of bad) {
    const r = await send(input);
    assert.equal(r.status, 400, JSON.stringify(input).slice(0, 60));
    assert.equal(r.calls.length, 0);
  }
  assert.equal((await send({ ...report, picture: "/9j/" + "A".repeat(4_100_000) })).status, 413);
  assert.equal((await send(null, { method: "GET" })).calls.length, 0);
});

test("too much at once is refused", async () => {
  for (const [name, key] of [["PER_SENDER", "203.0.113.9"], ["ALL", "all"]]) {
    const keys = [];
    const r = await send(report, { env: { [name]: limiter(false, keys) } });
    assert.equal(r.status, 429);
    assert.equal(r.calls.length, 0);
    assert.deepEqual(keys, [key]);
  }
});

test("a deployment without its limits stores nothing", async () => {
  for (const name of ["PER_SENDER", "ALL"]) await assert.rejects(send(report, { env: { [name]: undefined } }));
});

test("a problem at GitHub is told without details", async () => {
  const r = await send(report, { status: 401 });
  assert.equal(r.status, 502);
  assert.doesNotMatch(r.text, /401|secret|GitHub/);
});

test("odd app facts do no harm", () => {
  assert.deepEqual(read({ ...report, app: "x" }).app, []);
  assert.deepEqual(read({ ...report, app: { version: 3, system: "a\nb" } }).app, [["System", "a b"]]);
});

test("the largest picture of the app fits", async () => {
  const swift = readFileSync(new URL("../apple/AcornKit/Sources/AcornKit/Feedback.swift", import.meta.url), "utf8");
  const bytes = Number(swift.match(/maxPicture = ([\d_]+)/)[1].replaceAll("_", ""));
  const picture = Buffer.alloc(bytes);
  picture.set([0xff, 0xd8, 0xff]);
  assert.equal(typeof read({ ...report, picture: picture.toString("base64") }), "object");
});
