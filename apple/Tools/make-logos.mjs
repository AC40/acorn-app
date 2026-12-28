import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";

const [registryDir, lobeDir, simpleDir, sitesDir, resvgDir, outDir] = process.argv.slice(2);
const { Resvg } = createRequire(path.join(resvgDir, "x.js"))("@resvg/resvg-js");
const SIZE = 128;

const lobe = `claude-color anthropic openai codex-color codex gemini-color google-color cursor githubcopilot opencode openrouter
mistral-color grok xai deepseek-color ollama groq qwen-color kimi-color moonshot zhipu-color minimax-color cline goose kilocode
amp-color junie-color kiro-color devin-color qoder-color antigravity-color windsurf perplexity-color
huggingface-color together-color fireworks-color cerebras-color lmstudio azure-color aws-color bedrock-color vertexai-color
meta-color mcp github notion brave-color cloudflare-color figma-color vercel`.split(/\s+/);

const simple = `linear resend sentry supabase posthog gmail googledrive googlecalendar jira confluence asana trello discord telegram
whatsapp airtable zapier hubspot shopify docker kubernetes postgresql mysql sqlite redis mongodb gitlab bitbucket dropbox box
obsidian todoist spotify youtube reddit x neon upstash atlassian intercom zendesk paypal stripe raycast homeassistant apple
proton icloud duckduckgo wikipedia googlemaps openstreetmap puppeteer selenium`.split(/\s+/);

function square(svg, fill) {
  const open = svg.match(/<svg\b[^>]*>/i);
  if (!open) throw new Error("no <svg>");
  let tag = open[0];
  const attr = (name) => (tag.match(new RegExp(`\\s${name}="([^"]*)"`, "i")) || [])[1];
  const w = parseFloat(attr("width")), h = parseFloat(attr("height"));
  if (!attr("viewBox") && w && h) tag = tag.replace(/<svg/i, `<svg viewBox="0 0 ${w} ${h}"`);
  tag = tag.replace(/\s(width|height)="[^"]*"/gi, "").replace(/<svg/i, `<svg width="${SIZE}" height="${SIZE}"${fill ? ` fill="${fill}"` : ""}`);
  const body = svg.slice(svg.indexOf(open[0]) + open[0].length, svg.lastIndexOf("</svg>") + 6);
  return `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="${SIZE}" height="${SIZE}" viewBox="0 0 ${SIZE} ${SIZE}">${tag}${body}</svg>`;
}

function render(file, name, fill) {
  let png;
  try {
    png = draw(file, fill);
  } catch (error) {
    console.error("skipped", path.basename(file), String(error.message).slice(0, 80));
    return;
  }
  fs.writeFileSync(path.join(outDir, name + ".png"), png);
}

function draw(file, fill) {
  return new Resvg(square(fs.readFileSync(file, "utf8"), fill), { fitTo: { mode: "width", value: SIZE } }).render().asPng();
}

fs.rmSync(outDir, { recursive: true, force: true });
fs.mkdirSync(outDir, { recursive: true });
let count = 0;
for (const f of fs.readdirSync(registryDir).filter((f) => f.endsWith(".svg"))) { render(path.join(registryDir, f), "acp-" + f.replace(/\.svg$/, "") + ".t"); count++; }
for (const n of lobe) {
  const colour = n.endsWith("-color");
  render(path.join(lobeDir, "icons", n + ".svg"), colour ? n.replace(/-color$/, "") : n + ".t");
  count++;
}
const brands = JSON.parse(fs.readFileSync(path.join(simpleDir, "data", "simple-icons.json"), "utf8"));
const hex = new Map((Array.isArray(brands) ? brands : brands.icons).map((b) => [(b.slug || b.title.toLowerCase().replace(/[^a-z0-9]/g, "")), b.hex]));
for (const n of simple) {
  const colour = hex.get(n);
  if (!colour) { console.error("no colour for", n); continue; }
  render(path.join(simpleDir, "icons", n + ".svg"), "si-" + n, "#" + colour);
  count++;
}
for (const f of fs.readdirSync(sitesDir)) {
  const name = "site-" + f.replace(/\.(png|svg)$/, "");
  if (f.endsWith(".svg")) render(path.join(sitesDir, f), name);
  else if (f.endsWith(".png")) fs.copyFileSync(path.join(sitesDir, f), path.join(outDir, name + ".png"));
  else continue;
  count++;
}
console.log(count, "logos");
