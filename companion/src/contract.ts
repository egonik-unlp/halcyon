// The contract between halcyon and the companion (spec companion-site, "One contract"): halcyon writes
// the dashboard projection's JSON Schema (schema/dashboard.schema.json), the types in dashboard.ts are
// generated from it, and every push is checked against it here, so a halcyon that drifted from this
// Worker is refused instead of half-shown.
//
// `FIELDS` says, for every member of every type in the projection, what the companion does with it. It is
// typed so that a member added to the projection (and so to dashboard.ts) fails the type check until
// someone decides here whether the companion checks it or just hands it to the page.

import type * as D from "./dashboard.ts";
import schema from "../schema/dashboard.schema.json" with { type: "json" };

/** "page": served to the dashboard page as is. "checked": the Worker also inspects it on push. */
type Use = "page" | "checked";
type Decide<T> = { [K in keyof T]-?: Use };

export const FIELDS: {
  Dashboard: Decide<D.Dashboard>;
  DashApplication: Decide<D.DashApplication>;
  DashEvent: Decide<D.DashEvent>;
  EventSource: Decide<D.EventSource>;
  Evidence: Decide<D.Evidence>;
  Agreement: Decide<D.Agreement>;
  DashLetter: Decide<D.DashLetter>;
  DashCV: Decide<D.DashCV>;
  DashSection: Decide<D.DashSection>;
  DashEmail: Decide<D.DashEmail>;
  DashContact: Decide<D.DashContact>;
  FileRef: Decide<D.FileRef>;
  DashCandidate: Decide<D.DashCandidate>;
  CandidateSource: Decide<D.CandidateSource>;
  DashSweep: Decide<D.DashSweep>;
  DashMatch: Decide<D.DashMatch>;
  DashMatchProposal: Decide<D.DashMatchProposal>;
  DashMatchNewApplicant: Decide<D.DashMatchNewApplicant>;
} = {
  // editable must be false; applications carry the file index.
  Dashboard: { generatedAt: "page", revision: "page", editable: "checked", languages: "page", stages: "page", eventTypes: "page", applications: "checked", candidates: "page", sweep: "page" },
  DashApplication: {
    id: "checked", company: "page", role: "page", url: "page", createdAt: "page", appliedOn: "page", channel: "page", stage: "page",
    stageDate: "page", stageDateKnown: "page", lastEventDate: "page", approved: "page", events: "page", letters: "page", cv: "page",
    posting: "page", emails: "page", contacts: "page", files: "checked",
  },
  DashEvent: { id: "page", type: "page", date: "page", dateKnown: "page", source: "page", note: "page", documents: "page", evidence: "page", agreements: "page" },
  EventSource: { kind: "page", messageId: "page", inbox: "page" },
  Evidence: { text: "page", file: "page" },
  Agreement: { label: "page", text: "page", summary: "page", link: "page", required: "page", accepted: "page", flags: "page", decidedBy: "page" },
  DashLetter: { markdown: "page", pdf: "page" },
  DashCV: { pdf: "page", pages: "page", sections: "page" },
  DashSection: { section: "page", keys: "page" },
  DashEmail: { eventId: "page", type: "page", inbox: "page", date: "page", dateKnown: "page", subject: "page", from: "page", snippet: "page" },
  // The people in an application: shown behind the sign-in, as the mail they send already is.
  DashContact: { name: "page", email: "page", role: "page", note: "page", addedAt: "page" },
  // Each file must already be stored under its hash, with a type the Worker serves.
  FileRef: { sha256: "checked", size: "page", type: "checked" },
  DashCandidate: {
    id: "page", state: "page", sources: "page", company: "page", role: "page", location: "page", workMode: "page", postingText: "page",
    fitNote: "page", reason: "page", appId: "page", firstSeen: "page", summary: "page", seniority: "page", salary: "page", stack: "page",
    requirements: "page", matches: "page", concerns: "page", suggestion: "page", readOn: "page",
  },
  CandidateSource: { site: "page", url: "page", seenAt: "page" },
  DashSweep: { pending: "page", lastSwept: "page" },
  DashMatch: { key: "page", inbox: "page", date: "page", from: "page", subject: "page", snippet: "page", proposal: "page" },
  DashMatchProposal: { appId: "page", candidates: "page", type: "page", confidence: "page", newApplication: "page" },
  DashMatchNewApplicant: { company: "page", role: "page" },
};

// ── validation ──────────────────────────────────────────────────────────────
// Only what halcyon's generator emits (internal/projection/dashboard_schema.go): type, properties,
// required, additionalProperties (false or a schema), items, anyOf, and $ref into $defs. Anything else
// in the schema is a generator change this file has to learn, so it throws rather than passing quietly.

interface Node {
  $ref?: string;
  type?: "object" | "array" | "string" | "boolean" | "integer" | "null";
  properties?: Record<string, Node>;
  required?: string[];
  additionalProperties?: false | Node;
  items?: Node;
  anyOf?: Node[];
  title?: string;
  description?: string;
}

const KNOWN = new Set(["$schema", "$id", "$defs", "$ref", "type", "properties", "required", "additionalProperties", "items", "anyOf", "title", "description"]);
const root = schema as unknown as Node & { $defs: Record<string, Node> };

function kind(v: unknown): string {
  if (v === null) return "null";
  if (Array.isArray(v)) return "array";
  if (typeof v === "number") return Number.isInteger(v) ? "integer" : "number";
  return typeof v;
}

// The schema is compiled once, when the Worker loads, into one function per node: a push of a full store
// (a couple of MB) is checked in a few ms of CPU. A failure comes back as where and what; the path is
// only built on the way out of a failure.
interface Failure {
  at: string;
  msg: string;
}
type Check = (v: unknown) => Failure | null;

const compiledDefs = new Map<string, Check>();

function compile(n: Node, where: string): Check {
  for (const k of Object.keys(n)) if (!KNOWN.has(k)) throw new Error(`schema: ${k} at ${where} is not supported here`);
  if (n.$ref) {
    const name = n.$ref.replace(/^#\/\$defs\//, "");
    const def = root.$defs[name];
    if (!def) throw new Error(`schema: unknown $ref ${n.$ref}`);
    if (!compiledDefs.has(name)) {
      let real: Check | null = null;
      compiledDefs.set(name, (v) => real!(v)); // a placeholder, in case a type refers to itself
      real = compile(def, name);
      compiledDefs.set(name, real);
    }
    const byName = compiledDefs.get(name)!;
    return (v) => byName(v);
  }
  if (n.anyOf) {
    const alts = n.anyOf.map((a, i) => compile(a, `${where}.anyOf[${i}]`));
    const names = n.anyOf.map((a) => a.type ?? a.$ref?.replace(/^#\/\$defs\//, "")).join(" | ");
    return (v) => (alts.some((c) => c(v) === null) ? null : { at: "", msg: `matches none of ${names}` });
  }
  const type = n.type;
  const typeCheck: Check = (v) => {
    const got = kind(v);
    return type && got !== type ? { at: "", msg: `expected ${type}, got ${got}` } : null;
  };
  if (type === "array") {
    const item = compile(n.items!, `${where}.items`);
    return (v) => {
      if (!Array.isArray(v)) return typeCheck(v);
      for (let i = 0; i < v.length; i++) {
        const f = item(v[i]);
        if (f) return { at: `[${i}]${f.at}`, msg: f.msg };
      }
      return null;
    };
  }
  if (type === "object") {
    const props = new Map(Object.entries(n.properties ?? {}).map(([k, p]) => [k, compile(p, `${where}.${k}`)]));
    const required = n.required ?? [];
    const extra = n.additionalProperties ? compile(n.additionalProperties, `${where}.*`) : null;
    return (v) => {
      if (kind(v) !== "object") return typeCheck(v);
      const obj = v as Record<string, unknown>;
      for (const r of required) if (!Object.hasOwn(obj, r)) return { at: "", msg: `missing ${r}` };
      for (const k in obj) {
        const p = props.get(k) ?? extra;
        if (!p) return { at: "", msg: `unknown member ${k}` };
        const f = p(obj[k]);
        if (f) return { at: (props.has(k) ? `.${k}` : `[${JSON.stringify(k)}]`) + f.at, msg: f.msg };
      }
      return null;
    };
  }
  return typeCheck;
}

const checkDashboard = compile(root, "$");

const say = (f: Failure | null) => (f ? `$${f.at}: ${f.msg}` : null);

/** The first way `value` breaks the schema, as "path: problem", or null when it matches. */
export function firstProblem(value: unknown): string | null {
  return say(checkDashboard(value));
}

// A push comes in pieces (app.ts): parts that each hold some applications or some candidates, and a
// head that is the dashboard without those two lists. Each piece is checked against its part of the same
// schema, so together they are checked as one dashboard would be.

/** The lists that arrive in parts, and the type of their items. */
export const PART_KINDS = { applications: "DashApplication", candidates: "DashCandidate" } as const;
export type PartKind = keyof typeof PART_KINDS;

const checkPart: Record<PartKind, Check> = {
  applications: compile({ type: "array", items: { $ref: "#/$defs/DashApplication" } }, "applications"),
  candidates: compile({ type: "array", items: { $ref: "#/$defs/DashCandidate" } }, "candidates"),
};

const listed = new Set<string>(Object.keys(PART_KINDS));
const checkHead = compile(
  {
    type: "object",
    properties: Object.fromEntries(Object.entries(root.properties!).filter(([k]) => !listed.has(k))),
    required: root.required!.filter((k) => !listed.has(k)),
    additionalProperties: false,
  },
  "head",
);

/** As firstProblem, for one part: an array of the kind's items. */
export function partProblem(kind: PartKind, value: unknown): string | null {
  return say(checkPart[kind](value));
}

/** As firstProblem, for the head: the dashboard without the lists that come in parts. */
export function headProblem(value: unknown): string | null {
  return say(checkHead(value));
}

export const SCHEMA_ID: string = (schema as { $id: string }).$id;
