// Fills public/ for `wrangler deploy` and `wrangler dev` with halcyon's own UI files, so the companion
// shows the same Board/List/Stats/Candidates pages as the local app, read-only:
//   ui/base.css (tokens, buttons, fields), ui/icons.js, ui/dashboard.js, ui/stats.js, ui/dashboard.css,
//   and the icon.
// The copies are build output (see .gitignore); edit the originals. public/index.html and
// public/companion.css are the companion's own.
import { copyFile, mkdir } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(dirname(fileURLToPath(import.meta.url)));
const repo = dirname(here);
const out = join(here, "public");
await mkdir(out, { recursive: true });

const copies = [
  ["ui/base.css", "base.css"],
  ["ui/icons.js", "icons.js"],
  ["ui/dashboard.js", "dashboard.js"],
  ["ui/stats.js", "stats.js"],
  ["ui/dashboard.css", "dashboard.css"],
  ["assets/icon/favicon.ico", "favicon.ico"],
  ["assets/icon/halcyon.svg", "halcyon.svg"],
];
for (const [from, to] of copies) await copyFile(join(repo, from), join(out, to));
console.log(`assets: ${copies.length} files copied to public/`);
