// Takes "Send Feedback" of the Acorn apps and makes a GitHub issue of it in a
// private repository. A Cloudflare Worker: the GitHub token is a secret of the
// Worker, so it is never in an app. It keeps nothing itself: no logs, no
// addresses. See README.md.

const KINDS = { problem: "Problem", idea: "Idea", praise: "Praise" };
const LIMITS = { body: 4_000_000, text: 5000, contact: 200, detail: 80, picture: 2_500_000, diagnostics: 100_000 };
// What an app may say about itself. Anything else in "app" is left out.
const DETAILS = { version: "Acorn", system: "System", device: "Device", server: "Server version" };
// All that is stored of a report; docs/PRIVACY.md lists the same fields.
export const FIELDS = ["kind", "text", "picture", "contact", "app", "diagnostics"];

export default {
  async fetch(request, env) {
    if (request.method === "GET") return new Response("The feedback relay of Acorn.\n");
    if (request.method !== "POST") return fail(405, "Only POST works here.");
    if (Number(request.headers.get("content-length") ?? 0) > LIMITS.body) return fail(413, "The picture is too large.");

    // The address of the sender is the key of the counter and goes nowhere else.
    const from = request.headers.get("cf-connecting-ip") ?? "unknown";
    const free = await Promise.all([env.PER_SENDER.limit({ key: from }), env.ALL.limit({ key: "all" })]);
    if (free.some((f) => !f.success)) return fail(429, "That was a lot of feedback at once. Try again in a minute.");

    const raw = await request.text();
    if (raw.length > LIMITS.body) return fail(413, "The picture is too large.");
    let input;
    try { input = JSON.parse(raw); } catch { return fail(400, "This is no JSON."); }

    const report = read(input);
    if (typeof report === "string") return fail(400, report);
    try {
      const picture = report.picture ? await store("pictures", "jpg", report.picture, env) : null;
      const diagnostics = report.diagnostics ? await store("diagnostics", "txt", base64(report.diagnostics), env) : null;
      await github(env, "POST", "issues", { title: title(report), body: body(report, picture, diagnostics), labels: [report.kind] });
    } catch (error) {
      // Only GitHub's status, never what the user wrote.
      console.error(`GitHub: ${error.message}`);
      return fail(502, "The feedback could not be stored. Try again later.");
    }
    return Response.json({ ok: true }, { status: 201 });
  },
};

const fail = (status, message) => Response.json({ error: { message } }, { status });
const line = (value, limit) => (typeof value === "string" ? value.replace(/[\p{Cc}\s]+/gu, " ").trim().slice(0, limit) : "");

/** The checked report, or a text that says what is wrong with it. */
export function read(input) {
  if (!input || typeof input !== "object") return "This is no feedback.";
  if (!Object.hasOwn(KINDS, input.kind)) return "This kind of feedback is unknown.";
  const text = typeof input.text === "string" ? input.text.trim() : "";
  if (!text) return "The text is missing.";
  if (text.length > LIMITS.text) return `The text is longer than ${LIMITS.text} characters.`;
  const app = Object.entries(DETAILS).map(([key, name]) => [name, line(input.app?.[key], LIMITS.detail)]).filter(([, v]) => v);
  let picture = null;
  if (input.picture != null) {
    // The apps send JPEG only.
    if (typeof input.picture !== "string" || !/^\/9j\/[A-Za-z0-9+/]+=*$/.test(input.picture)) return "The picture is no JPEG.";
    if (input.picture.length > LIMITS.picture) return "The picture is too large.";
    picture = input.picture;
  }
  // Plain text of the app and the server; a file of its own, so that nothing in it acts as Markdown.
  const diagnostics = typeof input.diagnostics === "string" ? input.diagnostics.replace(/[^\P{Cc}\n]/gu, "").trim() : "";
  if (diagnostics.length > LIMITS.diagnostics) return "The diagnostics are too long.";
  return { kind: input.kind, text, contact: line(input.contact, LIMITS.contact), app, picture, diagnostics };
}

/** Text of a stranger: nobody is notified by it, nothing in it is hidden or loaded. */
export const plain = (text) => text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/@/g, "@\u200b").replace(/([\\`*_[\]!#|~>])/g, "\\$1");

export function title({ kind, text }) {
  const first = line(text.split("\n")[0], 200).replace(/@/g, "@\u200b");
  return `${KINDS[kind]}: ${first.length > 80 ? first.slice(0, 79).trimEnd() + "…" : first}`;
}

export function body({ text, contact, app }, picture, diagnostics) {
  const quote = plain(text).split("\n").map((l) => `> ${l}`).join("\n");
  const facts = [...app, ...(contact ? [["Answer to", contact]] : [])].map(([k, v]) => `- ${k}: ${plain(v)}`).join("\n");
  return [quote, picture && `![Screenshot](${picture}?raw=true)`, facts, diagnostics && `[Diagnostics](${diagnostics})`].filter(Boolean).join("\n\n");
}

/** Puts a file into the repository (GitHub has no other way for a program). */
async function store(folder, type, content, env) {
  const path = `${folder}/${new Date().toISOString().slice(0, 10)}-${crypto.randomUUID()}.${type}`;
  await github(env, "PUT", `contents/${path}`, { message: "File of a feedback", content });
  return `https://github.com/${env.REPO}/blob/main/${path}`;
}

/** UTF-8 as base64. In parts: a call takes only so many arguments. */
function base64(text) {
  const bytes = new TextEncoder().encode(text);
  let s = "";
  for (let i = 0; i < bytes.length; i += 8192) s += String.fromCharCode(...bytes.subarray(i, i + 8192));
  return btoa(s);
}

async function github(env, method, path, data) {
  const answer = await fetch(`https://api.github.com/repos/${env.REPO}/${path}`, {
    method,
    headers: {
      authorization: `Bearer ${env.GITHUB_TOKEN}`,
      accept: "application/vnd.github+json",
      "x-github-api-version": "2022-11-28",
      "user-agent": "acorn-feedback",
    },
    body: JSON.stringify(data),
    signal: AbortSignal.timeout(15_000),
  });
  if (!answer.ok) throw new Error(`${method} ${path.split("/")[0]} ${answer.status}`);
}
