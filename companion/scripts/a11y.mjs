// Keyboard-only walkthrough of the sign-in and invite pages, and a look at the dashboard, in headless
// Chrome: what a screen reader gets from Chrome's accessibility tree (role, name, description, invalid,
// live regions), the tab order, where the focus goes after each error, contrast in light and dark, reflow
// at 320 px and text spacing (task 6.10). Passkeys come from Chrome's virtual authenticator.
//
//   npm run dev            # wrangler dev, with throwaway PUSH_TOKEN and SESSION_KEY in .dev.vars
//   npm run a11y           # or: npm run a11y -- http://localhost:<port>
//
// It pushes schema/push.sample.json and opens the accounts "owner" and "pwuser", so it runs only against
// localhost (passkeys need that name, not 127.0.0.1). Chrome is $CHROME, or google-chrome.
import { spawn } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const here = import.meta.dirname;
const W = new URL(process.argv[2] ?? "http://localhost:8787").origin;
if (new URL(W).hostname !== "localhost") {
  console.error("a11y: runs only against wrangler dev on localhost: it pushes the sample dashboard and opens accounts");
  process.exit(2);
}
const vars = Object.fromEntries(readFileSync(join(here, "..", ".dev.vars"), "utf8").trim().split("\n").map((l) => l.split("=").map((x) => x.trim())));
const sample = JSON.parse(readFileSync(join(here, "..", "schema", "push.sample.json"), "utf8"));
const auth = { authorization: `Bearer ${vars.PUSH_TOKEN}` };
for (const f of sample.files) await fetch(`${W}/api/push/file/${f.sha256}`, { method: "PUT", headers: { ...auth, "content-type": f.type }, body: Buffer.from(f.base64, "base64") });
for (const p of sample.parts) await fetch(`${W}/api/push/part/${p.sha256}?of=${p.of}`, { method: "PUT", headers: { ...auth, "content-type": "application/json" }, body: p.body });
const pushed = await fetch(`${W}/api/push/state`, { method: "PUT", headers: { ...auth, "content-type": "application/json" }, body: JSON.stringify(sample.manifest) });
if (!pushed.ok) {
  console.error(`a11y: the sample push got HTTP ${pushed.status}; is PUSH_TOKEN in .dev.vars the one wrangler dev loaded?`);
  process.exit(1);
}
const code = randomBytes(24).toString("base64url");
await fetch(`${W}/api/push/invite`, { method: "PUT", headers: { ...auth, "content-type": "application/json" }, body: JSON.stringify({ hash: createHash("sha256").update(code).digest("hex") }) });

const profile = mkdtempSync(join(tmpdir(), "halcyon-a11y-"));
const chrome = spawn(process.env.CHROME ?? "google-chrome", ["--headless=new", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "--no-first-run", "--no-default-browser-check", "--force-renderer-accessibility", "about:blank"], { stdio: "ignore" });
chrome.on("error", (e) => { console.error(`a11y: can't start Chrome (${e.message}); set CHROME to its path`); process.exit(1); });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let target;
for (let i = 0; i < 75 && !target; i++) {
  await sleep(200);
  try {
    const port = readFileSync(join(profile, "DevToolsActivePort"), "utf8").split("\n")[0];
    target = (await (await fetch(`http://localhost:${port}/json`)).json()).find((t) => t.type === "page");
  } catch {}
}
if (!target) { console.error("a11y: Chrome didn't open its debugging port"); chrome.kill(); process.exit(1); }
const ws = new WebSocket(target.webSocketDebuggerUrl);
await new Promise((r) => ws.addEventListener("open", r));
let id = 0;
const pending = new Map();
ws.addEventListener("message", (m) => { const d = JSON.parse(m.data); if (d.id && pending.has(d.id)) { pending.get(d.id)(d); pending.delete(d.id); } });
const send = (method, params = {}) => new Promise((r) => { const i = ++id; pending.set(i, r); ws.send(JSON.stringify({ id: i, method, params })); });
const evaluate = async (expr) => (await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true })).result?.result?.value;
async function waitFor(expr, ms = 10000) {
  for (let t = 0; t < ms; t += 100) { if (await evaluate(expr)) return true; await sleep(100); }
  return false;
}
let problems = 0;
const check = (ok, what) => { console.log(ok ? "  ok  " : "  FAIL", what); if (!ok) problems++; };

const KEYS = { Tab: 9, Enter: 13 };
async function key(k, shift = false) {
  const base = { key: k, code: k, windowsVirtualKeyCode: KEYS[k], modifiers: shift ? 8 : 0 };
  await send("Input.dispatchKeyEvent", { type: "keyDown", ...base, ...(k === "Enter" ? { text: "\r" } : {}) });
  await send("Input.dispatchKeyEvent", { type: "keyUp", ...base });
  await sleep(60);
}
const type = async (t) => { await send("Input.insertText", { text: t }); await sleep(30); };
const clear = () => evaluate("document.activeElement.select && document.activeElement.select(), true");

/** What a screen reader gets for the focused element. */
async function focused() {
  const obj = (await send("Runtime.evaluate", { expression: '(() => { let a = document.activeElement; while (a && a.shadowRoot && a.shadowRoot.activeElement) a = a.shadowRoot.activeElement; return a })()' })).result.result;
  const ax = (await send("Accessibility.getPartialAXTree", { objectId: obj.objectId, fetchRelatives: false })).result.nodes[0];
  const prop = (n) => ax.properties?.find((p) => p.name === n)?.value?.value;
  return { id: await evaluate('(() => { let a = document.activeElement; while (a && a.shadowRoot && a.shadowRoot.activeElement) a = a.shadowRoot.activeElement; return a })()' + ".id"), role: ax.role?.value, name: ax.name?.value ?? "", description: ax.description?.value ?? "", invalid: prop("invalid"), disabled: prop("disabled") };
}
const say = (f) => `${f.role} "${f.name}"${f.description ? ` — ${f.description}` : ""}${f.invalid && f.invalid !== "false" ? " [invalid]" : ""}`;
async function region(sel) {
  const obj = (await send("Runtime.evaluate", { expression: `document.querySelector(${JSON.stringify(sel)})` })).result.result;
  const ax = (await send("Accessibility.getPartialAXTree", { objectId: obj.objectId, fetchRelatives: false })).result.nodes[0];
  const prop = (n) => ax.properties?.find((p) => p.name === n)?.value?.value;
  return { role: ax.role?.value, live: prop("live"), text: await evaluate(`document.querySelector(${JSON.stringify(sel)}).textContent`) };
}
const settled = (ms = 15000) => waitFor("!/Waiting|Checking/.test(document.getElementById('s').textContent) && (document.getElementById('e').textContent.length > 0 || location.pathname === '/')", ms);
async function tabOrder(n) {
  const out = [];
  for (let i = 0; i < n; i++) { out.push(say(await focused())); await key("Tab"); }
  return out;
}

try {
  await send("Page.enable");
  await send("Accessibility.enable");
  await send("WebAuthn.enable");
  const a = await send("WebAuthn.addVirtualAuthenticator", { options: { protocol: "ctap2", transport: "internal", hasResidentKey: true, hasUserVerification: true, isUserVerified: false, automaticPresenceSimulation: true } });
  const authenticatorId = a.result.authenticatorId;

  console.log("\n— invite page, keyboard only");
  await send("Page.navigate", { url: `${W}/invite#${code}` });
  await waitFor("document.readyState === 'complete' && document.activeElement.id === 'u'");
  const live = [await region("#s"), await region("#e")];
  check(live[0].role === "status" && live[0].live === "polite" && live[1].role === "alert" && live[1].live === "assertive", `live regions: ${JSON.stringify(live)}`);
  const start = await focused();
  check(start.id === "u" && start.name === "Username" && /3–32/.test(start.description), `starts on ${say(start)}`);
  const order = await tabOrder(6);
  console.log("    tab order:", order.join(" → "));
  check(order.length === 6 && /Username/.test(order[0]) && /"Password"/.test(order[1]) && /Password again/.test(order[2]) && /Create a passkey/.test(order[3]) && /Use only a password/.test(order[4]), "tab order follows the page");
  for (let i = 0; i < 6; i++) await key("Tab", true);
  await waitFor("document.activeElement.id === 'u'", 2000);

  await type("a!");
  await key("Enter");
  await waitFor("document.getElementById('e').textContent.length > 0", 3000);
  let f = await focused();
  check(f.id === "u" && f.invalid === "true" && /3–32 characters/.test(f.description), `bad username: ${say(f)}`);
  check(/username needs 3–32/.test((await region("#e")).text), `alert says: ${(await region("#e")).text}`);

  await clear(); await type("owner");
  f = await focused();
  check(f.invalid !== "true" && !/needs/.test(f.description), `typing clears it: ${say(f)}`);
  await key("Tab"); await type("short"); await key("Enter");
  await waitFor("document.getElementById('e').textContent.includes('at least')", 3000);
  f = await focused();
  check(f.id === "p" && f.invalid === "true" && /at least/.test(f.description), `short password: ${say(f)}`);
  await clear(); await type("long enough password"); await key("Tab"); await type("something else"); await key("Enter");
  await waitFor("document.getElementById('e').textContent.includes(\"don't match\")", 3000);
  f = await focused();
  check(f.id === "p2" && f.invalid === "true", `mismatch: ${say(f)}`);
  // Empty both: the password is optional with a passkey.
  await clear(); await type("x"); await evaluate("document.getElementById('p').value=''; document.getElementById('p2').value=''; true");
  await evaluate("document.getElementById('p2').dispatchEvent(new Event('input', {bubbles: true})); true");

  console.log("\n— the passkey prompt refused (user verification fails)");
  await evaluate("document.getElementById('pkb').focus(); true");
  await key("Enter");
  await settled();
  f = await focused();
  const e1 = (await region("#e")).text;
  check(f.id === "pkb" && f.disabled !== true, `focus stays on ${say(f)}`);
  check(/closed or timed out/.test(e1), `alert says: ${e1}`);
  check((await region("#s")).text === "", "the status line is cleared");
  check(await evaluate("document.querySelectorAll('[aria-invalid]').length === 0"), "no field marked invalid for a passkey error");

  console.log("\n— the passkey made");
  await send("WebAuthn.setUserVerified", { authenticatorId, isUserVerified: true });
  await key("Enter");
  check(await waitFor("location.pathname === '/' && !!document.getElementById('dashboard-root')", 15000), "Enter on 'Create a passkey' reaches the dashboard");

  console.log("\n— sign-in page, keyboard only");
  await send("Network.clearBrowserCookies");
  await send("Page.navigate", { url: `${W}/` });
  await waitFor("location.pathname === '/login' && document.readyState === 'complete' && document.activeElement.id === 'pkb'");
  const lorder = await tabOrder(5);
  console.log("    tab order:", lorder.join(" → "));
  check(/Sign in with a passkey/.test(lorder[0]) && /Username/.test(lorder[1]) && /"Password"/.test(lorder[2]) && /Sign in with password/.test(lorder[3]), "tab order follows the page");
  await evaluate("document.getElementById('fb').focus(); true");
  await key("Enter");
  await waitFor("document.getElementById('e').textContent.length > 0", 3000);
  f = await focused();
  check(f.id === "u" && f.invalid === "true" && /Enter your username/.test(f.description), `empty form: ${say(f)}`);
  await type("owner"); await key("Tab"); await type("not the password"); await key("Enter");
  await settled();
  f = await focused();
  check(f.id === "p" && f.invalid === "true" && /wrong username or password/i.test(f.description), `wrong password: ${say(f)}`);
  check(await evaluate("document.getElementById('u').getAttribute('aria-invalid') === null"), "only the password is marked");
  await key("Enter");
  await settled();
  check(/wrong username or password/i.test((await region("#e")).text), "the same error twice is set again (announced again)");

  await send("WebAuthn.setUserVerified", { authenticatorId, isUserVerified: false });
  for (let i = 0; i < 2; i++) await key("Tab", true);
  f = await focused();
  check(f.id === "pkb", `Shift+Tab back to ${say(f)}`);
  await key("Enter");
  await settled();
  f = await focused();
  check(f.id === "pkb" && /closed or timed out/.test((await region("#e")).text), `passkey refused, focus stays: ${say(f)}`);
  check(await evaluate("document.querySelectorAll('[aria-invalid]').length === 0"), "the passkey error clears the password mark");
  await send("WebAuthn.setUserVerified", { authenticatorId, isUserVerified: true });
  await key("Enter");
  check(await waitFor("location.pathname === '/' && !!document.getElementById('dashboard-root')", 15000), "Enter on 'Sign in with a passkey' reaches the dashboard");

  console.log("\n— the dashboard, keyboard");
  const SR = "document.getElementById('dashboard-root').shadowRoot";
  await waitFor(`${SR} && ${SR}.querySelector('#main') && !${SR}.querySelector('#main .placeholder')`, 8000);
  const lm = await evaluate(`[...document.querySelectorAll('header, nav, main, [role=banner], [role=navigation], [role=main]'), ...document.getElementById('dashboard-root').shadowRoot.querySelectorAll('header, nav, main, aside, [role=navigation], [role=main], [role=region], section[aria-label]')].map(x => x.tagName.toLowerCase() + (x.getAttribute('aria-label') ? '[' + x.getAttribute('aria-label') + ']' : '')).join(' ')`);
  console.log("    landmarks:", lm);
  const h = await evaluate(`[...document.getElementById('dashboard-root').shadowRoot.querySelectorAll('h1,h2,h3')].slice(0,8).map(x => x.tagName + ' ' + x.textContent.trim().slice(0,40)).join(' | ')`);
  console.log("    headings:", h);
  await evaluate("document.activeElement.blur(); document.body.focus(); true");
  const dorder = [];
  for (let i = 0; i < 24; i++) { await key("Tab"); const f = await focused(); dorder.push(say(f)); if (f.role === "generic") console.log("    unnamed stop:", await evaluate('(() => { let a = document.activeElement; while (a && a.shadowRoot && a.shadowRoot.activeElement) a = a.shadowRoot.activeElement; return a })()' + ".outerHTML.slice(0, 200)")); }
  
  console.log("    first tab stops:", dorder.join(" → "));
  check(dorder.every((d) => !/""/.test(d) || /^none/.test(d)), "every tab stop has a name");
  const curr = await evaluate("document.querySelector('.bar [aria-current=page]')?.textContent");
  check(curr === "Applications", `the bar marks the page: ${curr}`);

  console.log("\n— a used invite link");
  await send("Network.clearBrowserCookies");
  await send("Page.navigate", { url: `${W}/invite#${code}` });
  await waitFor("document.readyState === 'complete' && document.activeElement.id === 'u'");
  await type("owner"); await key("Enter");
  await settled();
  f = await focused();
  check(/used, expired or wrong/.test((await region("#e")).text) && f.invalid !== "true", `alert says: ${(await region("#e")).text}; focus on ${say(f)}`);

  console.log("\n— a browser without passkeys: password only, keyboard only");
  const code2 = randomBytes(24).toString("base64url");
  await fetch(`${W}/api/push/invite`, { method: "PUT", headers: { ...auth, "content-type": "application/json" }, body: JSON.stringify({ hash: createHash("sha256").update(code2).digest("hex") }) });
  const noPk = (await send("Page.addScriptToEvaluateOnNewDocument", { source: "delete window.PublicKeyCredential; Object.defineProperty(window, 'PublicKeyCredential', { value: undefined });" })).result.identifier;
  await send("Page.navigate", { url: `${W}/invite#${code2}` });
  await waitFor("document.readyState === 'complete' && document.activeElement.id === 'u' && document.getElementById('pkb').hidden");
  check(await evaluate("document.getElementById('pkb').hidden && document.getElementById('pl').textContent === 'Password'"), "no passkey button; the legend says Password");
  check(/can't make passkeys/.test((await region("#s")).text), `status says: ${(await region("#s")).text}`);
  const porder = await tabOrder(5);
  console.log("    tab order:", porder.join(" → "));
  check(/Use only a password/.test(porder[3]), "the password button follows the fields");
  for (let i = 0; i < 5; i++) await key("Tab", true);
  await waitFor("document.activeElement.id === 'u'", 2000);
  await type("pwuser"); await key("Enter");
  await waitFor("document.getElementById('e').textContent.length > 0", 3000);
  f = await focused();
  check(f.id === "p" && /Enter a password/.test(f.description), `password required: ${say(f)}`);
  await type("a long enough password"); await key("Tab"); await type("a long enough password"); await key("Enter");
  check(await waitFor("location.pathname === '/' && !!document.getElementById('dashboard-root')", 15000), "Enter makes the password account and reaches the dashboard");
  await send("Network.clearBrowserCookies");
  await send("Page.navigate", { url: `${W}/login` });
  await waitFor("document.readyState === 'complete' && document.activeElement.id === 'u'");
  check(await evaluate("document.getElementById('pk').hidden && document.getElementById('fb').classList.contains('btn-primary')"), "sign-in starts on Username; the password button is the primary one");
  await type("pwuser"); await key("Tab"); await type("a long enough password"); await key("Enter");
  check(await waitFor("location.pathname === '/'", 15000), "password sign-in by keyboard reaches the dashboard");
  await send("Page.removeScriptToEvaluateOnNewDocument", { identifier: noPk });

  console.log("\n— contrast and reflow");
  for (const scheme of ["light", "dark"]) {
    await send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: scheme }] });
    await send("Network.clearBrowserCookies");
    await send("Page.navigate", { url: `${W}/login` });
    await waitFor("document.readyState === 'complete' && !!document.getElementById('e')");
    await evaluate("document.getElementById('e').textContent = 'The passkey prompt was closed or timed out.'; document.getElementById('s').textContent = 'Checking…'; true");
    await key("Tab"); await key("Tab", true);
    const ratios = await evaluate(`(() => {
      const cv = document.createElement('canvas').getContext('2d', { willReadFrequently: true }); const rgb = (c) => { cv.clearRect(0, 0, 1, 1); cv.fillStyle = c; cv.fillRect(0, 0, 1, 1); return [...cv.getImageData(0, 0, 1, 1).data.slice(0, 3)] };
      const lum = ([r, g, b]) => { const f = (v) => { v /= 255; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4 }; return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b) };
      const bg = (el) => { for (let x = el; x; x = x.parentElement) { const c = getComputedStyle(x).backgroundColor; if (!/rgba\\(.*, 0\\)|transparent/.test(c)) return c } return 'rgb(255,255,255)' };
      const ratio = (el) => { const a = lum(rgb(getComputedStyle(el).color)), b = lum(rgb(bg(el))); return +((Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05)).toFixed(2) };
      const out = {};
      for (const [n, s] of [['h1','h1'],['label','label'],['hint','.hint'],['or','.or'],['error','#e'],['status','#s'],['primary button','.btn-primary'],['button','#fb'],['input','#u']]) { const el = document.querySelector(s); if (el) out[n] = ratio(el) }
      const pkb = document.activeElement;
      if (!pkb.matches(':focus-visible')) return { error: 'no focus-visible on ' + pkb.id };
      out['focus ring vs card'] = (() => { const a = lum(rgb(getComputedStyle(pkb).outlineColor)), b = lum(rgb(bg(pkb.parentElement))); return +((Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05)).toFixed(2) })();
      out['input border vs card'] = (() => { const u = document.getElementById('u'); const a = lum(rgb(getComputedStyle(u).borderTopColor)), b = lum(rgb(bg(u.parentElement))); return +((Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05)).toFixed(2) })();
      return out;
    })()`);
    console.log(`    ${scheme}:`, JSON.stringify(ratios));
    const text = Object.entries(ratios).filter(([k]) => !/vs|raw/.test(k));
    check(text.every(([, r]) => r >= 4.5), `${scheme}: text at least 4.5:1`);
    check(ratios["focus ring vs card"] >= 3 && ratios["input border vs card"] >= 3, `${scheme}: focus ring and field borders at least 3:1`);
  }
  await send("Emulation.setEmulatedMedia", { features: [] });
  for (const path of ["/login", "/invite#x"]) {
    await send("Emulation.setDeviceMetricsOverride", { width: 320, height: 640, deviceScaleFactor: 1, mobile: false });
    await send("Page.navigate", { url: `${W}${path}` });
    await waitFor("document.readyState === 'complete'");
    const sw = await evaluate("document.documentElement.scrollWidth");
    check(sw <= 320, `${path} at 320 px wide (400% zoom): no sideways scroll (${sw})`);
  }
  await send("Emulation.clearDeviceMetricsOverride");
  // Text spacing (WCAG 1.4.12): nothing clipped with the bookmarklet's spacing.
  await send("Page.navigate", { url: `${W}/invite#x` });
  await waitFor("document.readyState === 'complete'");
  const clipped = await evaluate(`(() => { const st = document.createElement('style'); st.textContent = '* { line-height: 1.5 !important; letter-spacing: .12em !important; word-spacing: .16em !important } p { margin-bottom: 2em !important }'; document.head.append(st);
    return [...document.querySelectorAll('main *')].filter(x => x.scrollWidth > x.clientWidth + 1 && getComputedStyle(x).overflow !== 'visible').map(x => x.id || x.tagName) })()`);
  check(clipped.length === 0, `text spacing: nothing clipped ${JSON.stringify(clipped)}`);

  console.log(problems ? `\n${problems} problem(s)` : "\nall checks passed");
  process.exitCode = problems ? 1 : 0;
} finally {
  ws.close();
  chrome.kill();
  await sleep(300);
  rmSync(profile, { recursive: true, force: true });
}
