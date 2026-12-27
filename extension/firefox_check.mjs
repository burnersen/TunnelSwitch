// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only
//
// The extension in a real Firefox, driven through Marionette, the remote
// control built into it (a socket that speaks JSON, after VideoCatcher's
// e2e/browser.mjs):
//
//   FIREFOX=/path/to/firefox node extension/firefox_check.mjs [PICTURE.png]
//
// A small SOCKS5 server stands in for TunnelSwitch and answers for a host
// that does not exist: a page from there came through the proxy, name and all.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import fs from "node:fs";
import { createRequire } from "node:module";
import net from "node:net";
import os from "node:os";
import path from "node:path";

const here = import.meta.dirname;
const src = path.join(here, "src");
const id = JSON.parse(fs.readFileSync(path.join(src, "manifest.json"), "utf8")).browser_specific_settings.gecko.id;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// ---- without a browser: the address, and the same texts in both languages

const { readAddress } = createRequire(import.meta.url)("./src/options.js");
for (const [typed, want] of [["127.0.0.1:1080", "127.0.0.1:1080"], [" localhost:1081 ", "127.0.0.1:1081"], ["8080", "127.0.0.1:8080"],
  ["", ""], ["0", ""], ["70000", ""], ["192.168.1.5:1080", ""], ["127.0.0.1", ""], ["evil.example:1080", ""]]) {
  assert.equal(readAddress(typed), want, typed);
}
const texts = (l) => JSON.parse(fs.readFileSync(path.join(src, "_locales", l, "messages.json"), "utf8"));
assert.deepEqual(Object.keys(texts("de")), Object.keys(texts("en")));
for (const l of ["en", "de"]) assert.doesNotMatch(texts(l).name.message, /firefox|mozilla/i, "Mozilla signs no such name");
const used = ["manifest.json", "options.html", "options.js", "background.js"].map((f) => fs.readFileSync(path.join(src, f), "utf8")).join("\n");
for (const name of Object.keys(texts("en"))) assert.ok(used.includes(name), `the text ${name} is not used`);
for (const [, name] of used.matchAll(/data-text="(\w+)"|__MSG_(\w+)__/g)) if (name) assert.ok(texts("en")[name], `no text ${name}`);

// ---- the stand-in for TunnelSwitch

const asked = [];
const socks = net.createServer((s) => {
  s.on("error", () => {});
  s.once("data", () => {
    s.write(Buffer.from([5, 0]));
    s.once("data", (d) => {
      asked.push(d[3] === 3 ? d.subarray(5, 5 + d[4]).toString() : "an address, not a name");
      s.write(Buffer.from([5, 0, 0, 1, 0, 0, 0, 0, 0, 0]));
      const page = "<title>through</title>";
      s.once("data", () => s.end(`HTTP/1.1 200 OK\r\nContent-Type: text/html\r\nContent-Length: ${page.length}\r\nConnection: close\r\n\r\n${page}`));
    });
  });
});
await new Promise((r) => socks.listen(0, "127.0.0.1", r));
const address = `127.0.0.1:${socks.address().port}`;

// ---- Firefox

const home = fs.mkdtempSync(path.join(os.tmpdir(), "ts-firefox-"));
const port = 20000 + Math.floor(Math.random() * 20000);
fs.writeFileSync(path.join(home, "user.js"), Object.entries({ "marionette.port": port, "network.proxy.type": 0, "app.update.auto": false,
  "browser.shell.checkDefaultBrowser": false, "datareporting.policy.dataSubmissionEnabled": false, "browser.aboutwelcome.enabled": false,
  "termsofuse.bypassNotification": true })
  .map(([k, v]) => `user_pref(${JSON.stringify(k)}, ${JSON.stringify(v)});\n`).join(""));
const app = spawn(process.env.FIREFOX || "firefox", ["-marionette", "-remote-allow-system-access", "-headless", "-no-remote", "-profile", home, "about:blank"],
  { env: { ...process.env, HOME: home, MOZ_REMOTE_ALLOW_SYSTEM_ACCESS: "1" }, stdio: "ignore" });
let gone = false;
app.on("exit", () => { gone = true; });
app.on("error", () => { gone = true; });

async function connect() {
  for (const until = Date.now() + 40000; ;) {
    if (gone || Date.now() > until) throw new Error("Firefox does not answer");
    const s = await new Promise((ok) => { const c = net.connect(port, "127.0.0.1", () => ok(c)); c.once("error", () => ok(null)); });
    if (s) return s;
    await sleep(300);
  }
}

function talk(socket) {
  const waiting = new Map();
  let have = Buffer.alloc(0), last = 0;
  socket.on("error", () => {});
  socket.on("close", () => { for (const w of waiting.values()) w.bad(new Error("Firefox is gone")); });
  socket.on("data", (d) => {
    have = Buffer.concat([have, d]);
    for (;;) {
      const colon = have.indexOf(":"), size = Number(have.subarray(0, Math.max(colon, 0)).toString());
      if (colon < 0 || have.length < colon + 1 + size) return;
      const m = JSON.parse(have.subarray(colon + 1, colon + 1 + size).toString());
      have = have.subarray(colon + 1 + size);
      const w = Array.isArray(m) && waiting.get(m[1]);
      if (w) { waiting.delete(m[1]); m[2] ? w.bad(new Error(`${m[2].error}: ${m[2].message}`)) : w.ok(m[3]); }
    }
  });
  return (name, params = {}) => new Promise((ok, bad) => {
    const text = Buffer.from(JSON.stringify([0, ++last, name, params]));
    waiting.set(last, { ok, bad });
    socket.write(Buffer.concat([Buffer.from(text.length + ":"), text]));
  });
}

try {
  const ask = talk(await connect());
  const { capabilities } = await ask("WebDriver:NewSession", { pageLoadStrategy: "eager" });
  await ask("WebDriver:SetTimeouts", { script: 20000, pageLoad: 15000 });
  const chrome = async (script, ...args) => { // in the browser itself
    await ask("Marionette:SetContext", { value: "chrome" });
    try {
      return (await ask("WebDriver:ExecuteScript", { args: [id, ...args], script: `const { extension } = WebExtensionPolicy.getByID(arguments[0]) || {}; ${script}` })).value;
    } finally {
      await ask("Marionette:SetContext", { value: "content" });
    }
  };
  const until = async (what, test) => {
    for (const end = Date.now() + 10000; ;) {
      const got = await test();
      if (got) return got;
      if (Date.now() > end) throw new Error("never came: " + what);
      await sleep(100);
    }
  };
  const click = () => chrome(`const { ExtensionParent } = ChromeUtils.importESModule("resource://gre/modules/ExtensionParent.sys.mjs");
    ExtensionParent.apiManager.global.browserActionFor(extension).triggerAction(window);`);
  const proxy = () => chrome(`const p = Services.prefs; return [p.getIntPref("network.proxy.type"), p.getStringPref("network.proxy.socks"), p.getIntPref("network.proxy.socks_port"), p.getBoolPref("network.proxy.socks5_remote_dns")].join(" ");`);
  const title = () => chrome(`return document.getElementById(CSS.escape(arguments[0]) && [...document.querySelectorAll("toolbaritem")].find((n) => n.dataset.extensionid === arguments[0])?.id)?.querySelector(".toolbarbutton-1")?.getAttribute("tooltiptext") || "";`);
  const optionPages = async (end = "") => {
    const found = [];
    for (const h of await ask("WebDriver:GetWindowHandles")) {
      await ask("WebDriver:SwitchToWindow", { handle: h, focus: true });
      if ((await ask("WebDriver:GetCurrentURL")).value.endsWith("/options.html" + end)) found.push(h);
    }
    if (found.length) await ask("WebDriver:SwitchToWindow", { handle: found[0], focus: true });
    return found;
  };
  const inPage = async (script, ...args) => (await ask("WebDriver:ExecuteScript", { args, script })).value;
  const go = (url) => ask("WebDriver:Navigate", { url }).then(() => true, () => false);
  await go("data:text/html,mine"); // an empty tab would become the page of the extension
  const first = (await ask("WebDriver:GetWindowHandle")).value;

  // Installed without the permission for private windows: nothing changes,
  // the page says what is missing.
  await ask("Addon:Install", { path: src, temporary: true });
  await until("the page after the install", async () => (await optionPages()).length === 1);
  assert.equal(await until("the note", () => inPage(`return !document.getElementById("private").hidden && document.querySelector("#private li").textContent;`)), texts("en").private1.message);
  await click();
  await sleep(500);
  assert.match(await proxy(), /^0 /, "changed without the permission");
  if (process.argv[2]) fs.writeFileSync(process.argv[2], Buffer.from((await ask("WebDriver:TakeScreenshot", { full: true })).value, "base64"));

  await ask("Addon:Uninstall", { id });
  await ask("WebDriver:SwitchToWindow", { handle: first });
  await ask("Addon:Install", { path: src, temporary: true, allowPrivateBrowsing: true });
  // Allowing it loads the extension anew and closes its pages: one of our own.
  await until("the permission", () => chrome(`return Boolean(extension && extension.privateBrowsingAllowed);`));
  await chrome(`gBrowser.addTab(extension.baseURI.resolve("options.html?check"), { triggeringPrincipal: extension.principal });`);
  await until("the page", async () => (await optionPages("?check")).length === 1);
  await until("its texts", () => inPage(`return document.readyState === "complete" && document.querySelector("#form button")?.textContent;`));
  assert.equal(await inPage(`return document.getElementById("private").hidden;`), true);
  assert.equal(await chrome(`return Boolean(document.querySelector('#nav-bar [data-extensionid="' + arguments[0] + '"]'));`), true, "the icon is not in the bar");

  // The address, a wrong one first.
  const type = async (value) => {
    await inPage(`document.getElementById("said").textContent = ""; document.getElementById("address").value = arguments[0]; document.getElementById("form").requestSubmit();`, value);
    return until("an answer", () => inPage(`return document.getElementById("said").textContent;`));
  };
  assert.equal(await type("example.com:80"), texts("en").wrong.message);
  assert.equal(await type("1080"), texts("en").saved.message);
  await click();
  await until("the proxy", async () => await proxy() === "1 127.0.0.1 1080 true");
  assert.equal(await type(address), texts("en").saved.message);
  await until("the new address", async () => await proxy() === `1 ${address.replace(":", " ")} true`);
  assert.equal(await until("the title", async () => { const t = await title(); return t === texts("en").on.message && t; }), texts("en").on.message);

  await ask("WebDriver:SwitchToWindow", { handle: first });
  assert.ok(await go("http://through.test/"), "the page did not come");
  assert.equal((await ask("WebDriver:GetTitle")).value, "through");
  assert.ok(asked.includes("through.test"), `asked for: ${asked}`);

  // And back.
  await click();
  await until("no proxy", async () => /^0 /.test(await proxy()));
  await until("the title", async () => await title() === texts("en").off.message);
  const before = asked.length;
  assert.equal(await go("http://again.test/"), false);
  assert.equal(asked.slice(before).includes("again.test"), false);

  // Removed while on: Firefox is as before.
  await click();
  await until("the proxy", async () => /^1 /.test(await proxy()));
  await ask("Addon:Uninstall", { id });
  await until("no proxy", async () => /^0 /.test(await proxy()));
  console.log("The extension works in Firefox " + capabilities.browserVersion);
} finally {
  app.kill();
  socks.close();
  await sleep(500);
  fs.rmSync(home, { recursive: true, force: true, maxRetries: 5, retryDelay: 300 });
}
process.exit(0);
