// Screenshots of the web UI for docs/images/, taken from a test broker that
// demo.py feeds (start.sh starts both). Uses the Chrome installed on this machine.
//
// Install playwright-core once, outside the repository (exact version):
//   npm install --no-save --prefix /tmp/shots playwright-core@1.49.1
// Then, with start.sh running for about a minute (so waiting times look real):
//   NODE_PATH=/tmp/shots/node_modules node scripts/demo/shots.mjs
//
// Environment: BASE (default http://127.0.0.1:18791), TOKEN (the test UI token),
// OUT (default docs/images next to this script's repository).
import { createRequire } from "node:module";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url); // honours NODE_PATH
const { chromium } = require("playwright-core");

const here = path.dirname(fileURLToPath(import.meta.url));
const BASE = process.env.BASE || "http://127.0.0.1:18791";
const TOKEN = process.env.TOKEN || "uitest-0123456789abcdef";
const OUT = process.env.OUT || path.resolve(here, "../../docs/images");

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function signIn(context) {
  const page = await context.newPage();
  await page.goto(`${BASE}/#token=${TOKEN}`);
  await page.locator('nav[aria-label="Pages"] >> visible=true').first().waitFor({ timeout: 15000 }); // the side nav or, on a phone, the tab bar
  return page;
}

// Open a page of the app and wait until its data is there and motion has settled.
async function open(page, hash, ready) {
  await page.goto(`${BASE}/${hash}`);
  await page.locator('nav[aria-label="Pages"]').first().waitFor({ state: "attached" }); // a phone hides the tab bar on some pages
  if (ready) await page.locator(`text=${ready} >> visible=true`).first().waitFor({ timeout: 15000 });
  // No "networkidle": the inbox long-polls, so the network is never idle.
  await page.evaluate(() => document.fonts.ready);
  await sleep(1500);
}

async function check(page, name) {
  const problems = await page.evaluate(() => {
    const out = [];
    const text = document.body.innerText;
    if (/Not connected/.test(text)) out.push("“Not connected” shown");
    if (/did not answer|No host worker/.test(text)) out.push("an error or a missing worker is shown");
    if (document.documentElement.scrollWidth > document.documentElement.clientWidth + 1) out.push("sideways scroll");
    const logo = document.querySelector('header img[src*="brand/"]');
    if (logo && !logo.complete) out.push("logo not loaded");
    return out;
  });
  if (problems.length) console.warn(`${name}: ${problems.join(", ")}`);
}

async function shot(page, name) {
  await check(page, name);
  await page.screenshot({ path: path.join(OUT, name) });
  console.log(`wrote ${path.join(OUT, name)}`);
}

async function inboxItem(page, match) {
  const items = await page.evaluate(async () => (await (await fetch("/api/inbox", { credentials: "same-origin" })).json()).items);
  const it = items.find((i) => i.summary.includes(match));
  if (!it) throw new Error(`no inbox item with “${match}”: is demo.py running?`);
  return it;
}

const browser = await chromium.launch({ channel: "chrome", headless: true });
try {
  // ---- desktop, light ----
  const desk = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1, colorScheme: "light" });
  let page = await signIn(desk);
  await open(page, "#/agents", "Checkout payment retries");
  await shot(page, "agents.png");
  const release = await inboxItem(page, "Tag v3.2.0");
  await open(page, `#/inbox/r/${release.id}`, "Send to Claude");
  await shot(page, "inbox.png");
  await open(page, "#/sessions", "Wishlist sharing links");
  await shot(page, "sessions.png");
  await open(page, "#/usage", "Plan limits");
  await shot(page, "usage.png");
  await open(page, "#/containers", "megalinter");
  await shot(page, "containers.png");
  await open(page, "#/mcp", "docs-search");
  await shot(page, "mcp.png");
  await open(page, "#/teams", "release 3.2");
  await shot(page, "teams.png");
  await open(page, "#/channels", "Add a channel");
  await shot(page, "channels.png");
  await open(page, "#/artifacts", "Shop roadmap 2027");
  await shot(page, "artifacts.png");
  await page.locator("text=Shop roadmap 2027").first().click();
  await page.frameLocator("iframe").locator("text=rolling out").waitFor({ timeout: 15000 });
  await sleep(800);
  await shot(page, "artifact.png");
  await desk.close();

  // ---- phone, light ----
  const phoneOpts = { viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true };
  const phone = await browser.newContext({ ...phoneOpts, colorScheme: "light" });
  page = await signIn(phone);
  await open(page, "#/agents", "Checkout payment retries");
  await shot(page, "phone-agents.png");
  await open(page, `#/inbox/r/${release.id}`, "Send to Claude");
  await shot(page, "phone-inbox.png");
  await open(page, "#/mcp", "Stack servers");
  await shot(page, "phone-mcp.png");
  await phone.close();

  // ---- phone, dark: a conversation and its open points as buttons ----
  const dark = await browser.newContext({ ...phoneOpts, colorScheme: "dark" });
  page = await signIn(dark);
  const act = await page.evaluate(async () => (await (await fetch("/api/activity", { credentials: "same-origin" })).json()).agents);
  const pagination = act.flatMap((a) => a.sessions.map((s) => ({ ...s, agent: a.agent }))).find((s) => s.title === "Cursor pagination for orders");
  if (!pagination) throw new Error("no session “Cursor pagination for orders”: is demo.py running?");
  const chat = `#/chat/${pagination.agent}/${pagination.sessionId}`;
  await open(page, chat, "Cursor pagination is in");
  // The latest prompt at the top: what was asked, the steps and the answer with its table.
  await page.getByText("Add cursor pagination to GET /orders", { exact: false }).last().evaluate((el) => {
    el.scrollIntoView({ block: "start" });
    for (let p = el.parentElement; p; p = p.parentElement) if (p.scrollTop > 0) { p.scrollTop -= 16; break; }
  });
  await sleep(800);
  await shot(page, "phone-chat.png");
  await page.getByRole("button", { name: "Send to Claude" }).last().evaluate((el) => el.scrollIntoView({ block: "end" }));
  await sleep(800);
  await shot(page, "phone-chat-answer.png");
  // A photo and a log added to the next message (the demo relay answers the upload).
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Add photos or files" }).click();
  await (await chooser).setFiles([
    { name: "checkout-error.png", mimeType: "image/png", buffer: await readFile(path.join(OUT, "agents.png")) },
    { name: "payment.log", mimeType: "text/plain", buffer: Buffer.from("POST /orders 502 retry=3\n".repeat(40)) },
  ]);
  await page.locator('[data-file="ready"]').nth(1).waitFor({ timeout: 15000 });
  await page.locator("#chat-box").fill("The checkout still fails on staging, screenshot and log attached.");
  await sleep(800);
  await shot(page, "phone-chat-files.png");
  await dark.close();
} finally {
  await browser.close();
}
