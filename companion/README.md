# halcyon companion (Cloudflare Worker)

The read-only twin of the Applications, Stats and Candidates pages in `halcyon ui`, for following your
job search away from your machine. It serves the same page (`../ui/dashboard.js`, `stats.js`,
`dashboard.css`, `base.css` and `icons.js`, copied into `public/` at build time) with the projection that `halcyon push`
uploads. Edit controls never appear, because the
pushed state says `editable: false` and the Worker refuses any other state.

Everything runs on Cloudflare's free plans, Workers Free and KV, with no card on file. There is no
Cloudflare Access, because it needs a card even on the free plan. The Worker has its own accounts instead:

1. `halcyon invite` makes a one-time link.
2. Opening it lets you pick a username and create a passkey on that device. You can also set a password,
   as a fallback for browsers that can't use the passkey. On a browser that can't make passkeys at all,
   you set only a password.
3. The account lasts 30 days. A new invite link renews it for another 30 days with the same username, and
   replaces its passkeys and password. That is also how you lock out a lost device.

> **Status:** the Worker, passkeys included (tasks 6.5–6.7), the halcyon side, `halcyon push` and
> `halcyon invite` (task 6.9), and the sign-in pages' accessibility (task 6.10) are done. It runs on a
> free Cloudflare account with no card on file (task 6.11).

## What it serves

| Path | Who | What |
|---|---|---|
| `PUT /api/push/file/<sha256>` | push token | a file, kept by its hash, so a file pushed twice is stored once; pdf, png, jpeg, webp or plain text only |
| `PUT /api/push/part/<sha256>?of=applications\|candidates` | push token | a part: a JSON array of some applications or some candidates, at most 1 MiB, checked against the schema; an application's files must already be stored |
| `PUT /api/push/state` | push token | the manifest: the rest of the dashboard (the head), refused unless `editable` is false, and the parts in order; every part must already be stored |
| `GET /api/push/held` | push token | the files and parts already stored, so a push sends only what is missing |
| `PUT /api/push/invite` | push token | the SHA-256 of an invite code; the code itself never reaches the Worker |
| `GET /login`, `GET /invite` | anyone | the sign-in and account setup pages |
| `POST /api/passkey/register/options`, `POST /api/passkey/register` | invite code | create a passkey (and optionally a password) and open the account |
| `POST /api/passkey/login/options`, `POST /api/passkey/login` | anyone | sign in with a passkey; no username typed |
| `POST /api/signup`, `POST /api/login` | invite code / anyone | the password-only account, and the password sign-in |
| `POST /api/logout` | anyone | signs this browser out: expires its session cookie (the "Sign out" button) |
| `GET /favicon.ico`, `GET /halcyon.svg`, `GET /base.css` | anyone | the icon and halcyon's stylesheet, which the sign-in pages use; no data |
| `GET /api/dashboard` (also `/api/state`) | session | the last push: the head with the parts' items put back in their lists, without parsing them |
| `GET /api/app/<id>/file/<name>` | session | a file of one application, by the name the projection gives it |
| `GET /` and the page assets | session | the dashboard page |

The page's head says which store revision it shows and when it arrived ("rev 9218 · updated 4 min ago").
On your machine, `halcyon ui`'s margin shows the store's own revision and the companion's, marked
"current" or "behind". The two can differ while the companion is current: a push goes out only when
something these pages show changed, so a later write that changes nothing here sends nothing.

Without a session, pages redirect to `/login` and `/api/*` answers 401 with no data. Any other write gets
405. If `SESSION_KEY` is unset, nobody gets in. Nothing here runs a model or a command.

### Why a push comes in parts

Workers Free gives a request 10 ms of CPU, and parsing a whole store's dashboard (about 2 MB) takes more
than that. So `halcyon push` (`internal/push`) cuts it:

- Applications and candidates go into parts by a hash of their id. A part aims at 128 KiB, and parsing
  plus checking one takes about 1 ms. A change to one application changes one part, and only that part
  is sent again.
- Parts are stored under their content hash. The manifest names them, and replaces the previous
  manifest in one write, so a reader sees the old dashboard or the new one, never a mix.
- The previous manifest's parts stay for one more push, for readers still loading it. Older ones are
  deleted.
- A file is served through the part that holds its application. Only files the current dashboard
  names can be opened.
## Layout

- `src/app.ts`: the routes, the push checks and the reads.
- `schema/dashboard.schema.json`: the dashboard projection's JSON Schema, written by halcyon
  (`make schema`, from `internal/projection`). `schema/dashboard.sample.json` is what the projection
  writes for halcyon's seeded test store. `schema/push.sample.json` is what `halcyon push` sends for
  that store (files, parts, manifest) and the dashboard the Worker must then serve; a test replays it.
- `src/dashboard.ts`: the types, generated from the schema by `npm run types` (`scripts/types.mjs`).
  Don't edit it by hand.
- `src/contract.ts`: checks every part and every manifest's head against the schema, plus `FIELDS`,
  which records what the companion does with each member.
- `src/accounts.ts`: accounts, sessions, invites and the password fallback.
- `src/passkeys.ts`: passkey registration and sign-in (`@simplewebauthn/server`).
- `src/pages.ts`: the sign-in and invite pages, with their inline script.
- `src/http.ts`, `src/env.ts`: response helpers and the bindings.
- `src/index.ts`: the entry point. It exports only the handler, because the runtime refuses any other export of the main module.
- `src/theme.ts`: the sign-in card's layout. Colours, type, buttons and fields come from `ui/base.css`.
- `scripts/assets.mjs`: fills `public/`. `wrangler dev` and `wrangler deploy` run it first.
- `scripts/a11y.mjs`: `npm run a11y`, the keyboard and screen-reader check of the sign-in pages (below).
- `public/index.html`, `public/companion.css`: the page shell, with its own Applications/Candidates bar
  (in the local app, the margin holds those links). Every other file in `public/` is a copy (see `.gitignore`).
- `test/`: `npm test`, which uses Node's own runner against a KV stand-in (`harness.ts`).
  `authenticator.ts` is a software passkey that answers like a phone or a security key.

## One-time setup

Run these from this folder (`companion/`).

1. **Install and sign in:** `npm install`, then `npx wrangler login`. A free account with no card on
   file is enough.
2. **Deploy:** `npm run deploy`. The first deploy creates the KV namespace (`halcyon-companion-state`)
   and prints the Worker's address, `https://halcyon-companion.<your subdomain>.workers.dev`. Until the
   secrets below are set, nobody can sign in and every push is refused.
3. **Push token:** from the halcyon repository, run `halcyon push setup https://<your worker host>`.
   - It saves the URL and a new token in `.halcyon/secrets.json` (mode 0600) and shows the token once.
     Neither goes in the store.
   - Run `npx wrangler secret put PUSH_TOKEN` here and paste that token.
   - If you already have a token, use `halcyon push setup URL --token-stdin` and paste it instead.
4. **Session key:** `openssl rand -hex 32 | npx wrangler secret put SESSION_KEY`. It signs the sign-in
   cookies, and you never type it anywhere.
5. **First push:** from the halcyon repository, run `halcyon push`. After that it runs by itself:
   - from Claude Code's Stop hook (`.claude/settings.json`, `scripts/push-hook.sh`) after each turn that
     changed the store;
   - from `halcyon ui`, about 10 s after the store stops changing (`--no-push` turns it off);
   - at the end of each `halcyon batch run`.

   `halcyon push status` says where it stands, `halcyon push --dry-run` what the next push would send,
   and `halcyon push --full` asks the Worker what it holds instead of trusting halcyon's record.
6. **Account:** run `halcyon invite` and open the link it prints. The link works once, for 7 days. Pick a
   username and create a passkey. Other devices sign in at `/login`:
   - a synced passkey (iCloud Keychain, Google Password Manager…) is already there;
   - otherwise, scan the QR code the browser offers with the phone that holds it;
   - or use the password, if you set one.

## Develop

- `npm run check` checks that `src/dashboard.ts` matches the schema, then runs the type check and the tests.
- **When the projection changes in halcyon:**
  1. `go test` fails until you run `make schema` (from the repository root), which rewrites the schema,
     the sample and `src/dashboard.ts`.
  2. The type check then fails until every new member is listed in `FIELDS` in `src/contract.ts`, as
     `"page"` (handed to the page) or `"checked"` (the Worker inspects it).
  3. Redeploy. Until you do, the deployed Worker refuses pushes in the new shape and keeps serving the
     last good one.
- To try it locally, put throwaway `PUSH_TOKEN=` and `SESSION_KEY=` lines (64 hex characters each) in
  `.dev.vars`, which is gitignored. Then run `npm run dev`. `wrangler dev` keeps KV on your machine.
  Point a halcyon at it with `halcyon push setup http://localhost:8787 --token-stdin`. Passkeys need
  `localhost`, not `127.0.0.1`.

## Accessibility

The sign-in and invite pages work from the keyboard alone, and say everything in text:

- **What is happening** ("Waiting for your passkey…") goes in a polite status line.
- **What went wrong** goes in an alert, which screen readers read out at once. That covers a closed
  passkey prompt, a wrong password and a used invite link.
- **A field that caused the error** is marked invalid, carries the message and takes the focus.
- **A busy button** keeps the focus while the passkey prompt is open.
- The forms don't use the browser's validation bubbles, which screen readers read unevenly.

To check them, run `npm run dev`, then `npm run a11y` in another terminal (`-- http://localhost:<port>` if
it isn't 8787). It drives headless Chrome by keyboard, with a virtual authenticator for the passkeys,
and reads what a screen reader would get from the accessibility tree. It covers:

- passkey sign-up and sign-in, with the prompt refused and accepted;
- password sign-in, and a browser without passkeys;
- the field errors and a used invite;
- the tab order, and the dashboard's landmarks and names;
- contrast in light and dark, 320 px width and text spacing.

It pushes the sample dashboard and opens two accounts, so it only runs against `localhost`. It needs
Chrome; set `CHROME` if the binary isn't called `google-chrome`. It doesn't replace a real screen reader:
try VoiceOver, TalkBack or Orca once after a deploy.

## Accounts

- An account lasts 30 days from when the invite was used, and its sessions end with it.
- To renew, run `halcyon invite` again and open the new link with the same username. The new passkey
  (and password, if you set one) replaces the old ones, and browsers signed in before have to sign in
  again.
- **Sign out** (top right of the dashboard) ends the session in that browser only. To end every
  session at once, for a lost device say, renew the account with `halcyon invite`.
- Five wrong passwords lock the account for an hour. A passkey can't be guessed, so it has no lock.
- Only the invite code's SHA-256 reaches the Worker. Passkeys are stored as public keys. Passwords are
  stored as PBKDF2-SHA256 hashes, at a round count that fits in the free plan's 10 ms of CPU per request.
- Passkey challenges are signed with `SESSION_KEY` and last 5 minutes. Asking for one writes nothing to
  KV, so nobody can use up the free plan's daily writes by asking. A synced passkey's sign-in writes
  nothing either. A security key's sign-in writes its new signature counter.

## Check it

- Open the URL in a private window. You should land on the sign-in page and see no data.
- `curl -s https://<host>/api/dashboard` returns 401, never JSON with applications in it.
- `curl -X POST https://<host>/api/dashboard` returns 405.
- KV can take up to about 60 s to show a push everywhere.

## Free-plan limits

- Workers Free allows 100,000 requests a day.
- KV Free allows 100,000 reads and 1,000 writes a day, and 1 GB stored.

A push writes the parts that changed, the files the Worker doesn't hold yet and the manifest. A change
to one application is two writes. It deletes the parts no longer needed (deletes have their own
allowance), and lists what it holds once per part and per manifest (lists too). A push with nothing new
sends no request at all. The first push of a full store writes one entry per file and per part (about
200 for a store of 190 applications).

## If a secret leaks

- **Lost device, password or invite link:** run `halcyon invite` and renew the account. That replaces
  every passkey and the password. An unused invite link expires by itself after 7 days.
- **Session key:** `openssl rand -hex 32 | npx wrangler secret put SESSION_KEY`. Every browser is signed
  out, and accounts and passkeys stay.
- **Push token:** run `halcyon push setup URL --new-token`, then `npx wrangler secret put PUSH_TOKEN`
  with the token it shows.
