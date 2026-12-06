// The sign-in and invite pages. Their script and layout are inline: the page assets sit behind the
// session, so these can't load them. The exceptions, served without a session because they hold no data,
// are the icon and ui/base.css (halcyon's tokens, buttons and fields).
//
// The WebAuthn calls are plain `navigator.credentials`; the few lines below turn the server's JSON options
// into the buffers the browser wants and the credential back into JSON, so no library ships to the page.
// Every failure ends as a sentence in an alert region (6.10).

import { ACCOUNT_DAYS, MIN_PASSWORD } from "./accounts.ts";
import { SECURITY_HEADERS } from "./http.ts";
import { PAGE_CSS } from "./theme.ts";

const STYLE = `${PAGE_CSS}
.stack { display: grid; gap: .75rem; margin: 0 0 1rem; }
.stack .btn { width: 100%; min-height: 44px; }
.or { display: flex; align-items: center; gap: .75rem; color: var(--ink-2); font-size: .875rem; margin: 1.25rem 0 1rem; }
.or::before, .or::after { content: ""; flex: 1; border-top: 1px solid var(--rule); }
fieldset { border: 1px solid var(--rule); border-radius: var(--r-sm); padding: .75rem .75rem 0; margin: 0 0 1rem; }
legend { font-weight: 600; font-size: .875rem; padding: 0 .25rem; }
.btn[aria-disabled="true"] { opacity: .6; cursor: progress; }
[hidden] { display: none !important; }`;

// Two live regions, both in the page from the start so screen readers watch them: #s (polite) says what
// is happening, #e (alert) says what went wrong. A message is cleared and set on the next frame, so the
// same sentence twice is announced twice. A field that caused the error gets aria-invalid, points its
// aria-describedby at #e and takes the focus. The forms are novalidate: the browser's own bubbles are
// read inconsistently, so every check ends as a sentence in #e. A busy button is aria-disabled rather
// than disabled, so the focus stays on it while the passkey prompt is open and after it closes.
const SCRIPT = `const s=document.getElementById("s"),e=document.getElementById("e");
const later=(el,t)=>{el.textContent="";if(t)requestAnimationFrame(()=>{el.textContent=t})};
const say=(t)=>{later(e,"");later(s,t)};
const hint=(x)=>x.dataset.hint??=(x.getAttribute("aria-describedby")||"");
function valid(x){if(!x.hasAttribute("aria-invalid"))return;x.removeAttribute("aria-invalid");const h=hint(x);if(h)x.setAttribute("aria-describedby",h);else x.removeAttribute("aria-describedby")}
document.addEventListener("input",(v)=>valid(v.target));
function fail(t,field){
  later(s,"");
  for(const x of document.querySelectorAll("[aria-invalid]"))valid(x);
  if(field){field.setAttribute("aria-invalid","true");field.setAttribute("aria-describedby",("e "+hint(field)).trim());field.focus();if(field.select)field.select()}
  later(e,t);
}
class Bad extends Error{constructor(m,field){super(m);this.field=field}}
const cap=(m)=>m.charAt(0).toUpperCase()+m.slice(1)+(/[.!?]$/.test(m)?"":".");
const canPasskey=!!(window.PublicKeyCredential&&navigator.credentials&&navigator.credentials.create);
async function post(url,body){
  let r;try{r=await fetch(url,{method:"POST",headers:{"content-type":"application/json"},body:JSON.stringify(body)})}catch(x){throw new Error("Network error. Check the connection and try again.")}
  let j={};try{j=await r.json()}catch(x){}
  if(!r.ok){const x=new Error(j.error?cap(j.error):"That didn't work ("+r.status+").");x.status=r.status;throw x}
  return j;
}
const dec=(v)=>{const b=atob(v.replace(/-/g,"+").replace(/_/g,"/").padEnd(Math.ceil(v.length/4)*4,"="));return Uint8Array.from(b,(c)=>c.charCodeAt(0))};
const enc=(buf)=>{let t="";for(const x of new Uint8Array(buf))t+=String.fromCharCode(x);return btoa(t).replace(/\\+/g,"-").replace(/\\//g,"_").replace(/=+$/,"")};
const ids=(list)=>(list||[]).map((c)=>({...c,id:dec(c.id)}));
function credentialJSON(c){
  const r=c.response,out={id:c.id,rawId:enc(c.rawId),type:c.type,authenticatorAttachment:c.authenticatorAttachment||undefined,clientExtensionResults:c.getClientExtensionResults(),response:{clientDataJSON:enc(r.clientDataJSON)}};
  if(r.attestationObject){out.response.attestationObject=enc(r.attestationObject);out.response.transports=r.getTransports?r.getTransports():[]}
  else{out.response.authenticatorData=enc(r.authenticatorData);out.response.signature=enc(r.signature);if(r.userHandle)out.response.userHandle=enc(r.userHandle)}
  return out;
}
function passkeyMessage(x){
  switch(x&&x.name){
    case "NotAllowedError":return "The passkey prompt was closed or timed out. Try again, or use a password.";
    case "InvalidStateError":return "This device already has a passkey for this site. Use it to sign in, or pick another device.";
    case "SecurityError":return "Passkeys need this site's own https address.";
    case "NotSupportedError":return "This browser can't make a passkey for this site. Use a password instead.";
    case "ConstraintError":return "This device can't check it's you with a fingerprint, face or PIN, which a passkey here needs. Use a password instead.";
    case "AbortError":return "The passkey prompt was cancelled.";
    case "UnknownError":return "The passkey device reported an error. Try again.";
  }
  return x&&x.message?x.message:"The passkey didn't work.";
}
async function createPasskey(o){
  return credentialJSON(await navigator.credentials.create({publicKey:{...o,challenge:dec(o.challenge),user:{...o.user,id:dec(o.user.id)},excludeCredentials:ids(o.excludeCredentials)}}));
}
async function getPasskey(o){
  return credentialJSON(await navigator.credentials.get({publicKey:{...o,challenge:dec(o.challenge),allowCredentials:ids(o.allowCredentials)}}));
}
let busy=false;
async function run(button,work){
  if(busy)return;
  busy=true;button.setAttribute("aria-disabled","true");
  try{await work();say("Signed in. Opening the dashboard…");location.replace("/")}
  catch(x){fail(passkeyMessage(x),x.field)}
  finally{busy=false;button.removeAttribute("aria-disabled")}
}`;

const head = (title: string) => `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>halcyon · ${title}</title><link rel="icon" href="/favicon.ico"><link rel="stylesheet" href="/base.css"><style>${STYLE}</style></head><body><main>
<p class="brand"><img src="/halcyon.svg" alt="">halcyon</p>`;

const REGIONS = `<p id="s" role="status" aria-live="polite"></p>
<p id="e" role="alert"></p>`;

export const LOGIN_PAGE = `${head("sign in")}
<h1>Sign in</h1>
<div class="stack" id="pk"><button class="btn btn-primary" type="button" id="pkb">Sign in with a passkey</button></div>
<p class="or" id="or">or with your password</p>
<form id="f" novalidate><label for="u">Username</label>
<input class="input" id="u" name="username" autocomplete="username" autocapitalize="none" spellcheck="false" required>
<label for="p">Password</label>
<input class="input" id="p" name="password" type="password" autocomplete="current-password" required>
<button class="btn" type="submit" id="fb">Sign in with password</button></form>
${REGIONS}
<p class="hint">No account yet, or it expired? Accounts last ${ACCOUNT_DAYS} days. Run <code>halcyon invite</code> on your machine and open the link it prints.</p>
</main><script>${SCRIPT}
const f=document.getElementById("f"),pkb=document.getElementById("pkb"),fb=document.getElementById("fb");
if(!canPasskey){document.getElementById("pk").hidden=true;document.getElementById("or").hidden=true;fb.className="btn btn-primary";f.username.focus()}
else pkb.focus();
pkb.addEventListener("click",()=>run(pkb,async()=>{
  say("Waiting for your passkey…");
  const response=await getPasskey(await post("/api/passkey/login/options",{}));
  say("Checking…");
  await post("/api/passkey/login",{response});
}));
f.addEventListener("submit",(v)=>{v.preventDefault();run(fb,async()=>{
  if(!f.username.value.trim())throw new Bad("Enter your username.",f.username);
  if(!f.password.value)throw new Bad("Enter your password.",f.password);
  say("Checking…");
  try{await post("/api/login",{username:f.username.value.trim(),password:f.password.value})}
  catch(x){if(x.status===401||x.status===429)throw new Bad(x.message,f.password);throw x}
})});
</script></body></html>`;

export const INVITE_PAGE = `${head("set up access")}
<h1>Set up access</h1>
<p class="hint">Pick a username and create a passkey on this device. The account lasts ${ACCOUNT_DAYS} days; to renew it, open a new invite link with the same username. Renewing replaces the passkeys and the password.</p>
<form id="f" novalidate><input id="c" name="code" type="hidden">
<label for="u">Username</label>
<input class="input" id="u" name="username" autocomplete="username" autocapitalize="none" spellcheck="false" aria-describedby="uh" required>
<p class="hint" id="uh">3–32 characters: letters, digits, _ or -.</p>
<fieldset><legend id="pl">Password (optional)</legend>
<p class="hint" id="ph">For a browser that can't use your passkey. At least ${MIN_PASSWORD} characters.</p>
<label for="p">Password</label>
<input class="input" id="p" name="password" type="password" autocomplete="new-password" aria-describedby="ph">
<label for="p2">Password again</label>
<input class="input" id="p2" name="again" type="password" autocomplete="new-password">
</fieldset>
<div class="stack"><button class="btn btn-primary" type="submit" id="pkb">Create a passkey</button>
<button class="btn" type="button" id="pwb">Use only a password</button></div></form>
${REGIONS}
</main><script>${SCRIPT}
const f=document.getElementById("f"),pkb=document.getElementById("pkb"),pwb=document.getElementById("pwb");
const h=location.hash.slice(1);
// The code leaves the address bar once read, so a new invite link opened in this tab changes only the
// hash: read it afresh.
addEventListener("hashchange",()=>location.reload());
if(h){history.replaceState(null,"",location.pathname);f.code.value=decodeURIComponent(h);f.username.focus()}
else{f.hidden=true;fail("This page needs the full invite link, including the part after #.")}
if(!canPasskey){pkb.hidden=true;pwb.className="btn btn-primary";document.getElementById("pl").textContent="Password";
  document.getElementById("ph").textContent="At least ${MIN_PASSWORD} characters.";
  f.password.required=true;f.again.required=true;say("This browser can't make passkeys, so the account will use a password.")}
function username(){
  const u=f.username.value.trim();
  if(!u)throw new Bad("Choose a username.",f.username);
  if(!/^[a-zA-Z0-9_-]{3,32}$/.test(u))throw new Bad("The username needs 3–32 characters: letters, digits, _ or -.",f.username);
  return u;
}
function password(required){
  const p=f.password.value;
  if(!p&&!f.again.value&&!required)return "";
  if(!p)throw new Bad("Enter a password.",f.password);
  if(p.length<${MIN_PASSWORD})throw new Bad("The password needs at least ${MIN_PASSWORD} characters.",f.password);
  if(p!==f.again.value)throw new Bad("The passwords don't match. Type the same password twice.",f.again);
  return p;
}
async function send(url,body){
  try{return await post(url,body)}
  catch(x){
    if(x.status===400&&/^Username/.test(x.message))throw new Bad(x.message,f.username);
    if(x.status===400&&/^Password/.test(x.message))throw new Bad(x.message,f.password);
    throw x;
  }
}
f.addEventListener("submit",(v)=>{v.preventDefault();if(!canPasskey){pwb.click();return}run(pkb,async()=>{
  const base={code:f.code.value,username:username()},pw=password(false);
  say("Waiting for your passkey…");
  const response=await createPasskey(await send("/api/passkey/register/options",base));
  say("Checking…");
  await send("/api/passkey/register",{...base,password:pw||undefined,response});
})});
pwb.addEventListener("click",()=>run(pwb,async()=>{
  const base={code:f.code.value,username:username()},pw=password(true);
  say("Checking…");
  await send("/api/signup",{...base,password:pw});
}));
</script></body></html>`;

export function page(html: string): Response {
  return new Response(html, {
    headers: {
      "content-type": "text/html; charset=utf-8",
      ...SECURITY_HEADERS,
      "content-security-policy": "default-src 'none'; script-src 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'",
    },
  });
}
