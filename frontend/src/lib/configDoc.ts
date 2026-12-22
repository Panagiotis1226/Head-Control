// Reads the configuration headscale 0.30 reports (GET /config with docs):
// YAML in which every key of the configuration file carries its
// documentation as a comment above it. This is not a YAML parser. It reads
// the layout headscale writes — two spaces per level, a comment block above
// each documented key — and keeps anything else as the raw value of the
// documented key it sits under, so nothing is lost or misread.

export interface ConfigEntry {
  /** "node.routes.ha.probe_interval" */
  path: string;
  key: string;
  depth: number;
  /** The comment above the key, as one paragraph per blank comment line. */
  doc: string;
  /** The value as written: a scalar, `{}`, `[]`, or the lines of a list or map; "" for a section. */
  value: string;
  /** Has documented keys below it. */
  section: boolean;
  /** The first line of the entry in the document, from 1. */
  line: number;
}

const KEY_LINE = /^( *)([A-Za-z0-9_.-]+):(?: (.*))?$/;

export function parseConfigDoc(text: string): ConfigEntry[] {
  const entries: ConfigEntry[] = [];
  // The documented keys the current line sits under, by depth.
  const stack: ConfigEntry[] = [];
  let comment: string[] = [];
  let header = true;

  const lines = text.split("\n");
  for (let i = 0; i < lines.length; i++) {
    const raw = lines[i].replace(/\s+$/, "");
    if (raw.trim() === "") {
      // A blank line ends the header comment of the document, which
      // belongs to no key.
      if (header) comment = [];
      continue;
    }
    const trimmed = raw.trimStart();
    if (trimmed.startsWith("#")) {
      comment.push(trimmed.replace(/^# ?/, ""));
      continue;
    }
    header = false;
    const m = KEY_LINE.exec(raw);
    const indent = raw.length - trimmed.length;
    if (m && comment.length > 0 && indent % 2 === 0) {
      const depth = indent / 2;
      stack.length = Math.min(stack.length, depth);
      const parent = stack[depth - 1];
      // A documented key deeper than any documented parent is not headscale's layout: keep it raw.
      if (depth === 0 || parent) {
        if (parent) parent.section = true;
        const entry: ConfigEntry = {
          path: parent ? `${parent.path}.${m[2]}` : m[2],
          key: m[2],
          depth,
          doc: comment.join("\n"),
          value: (m[3] ?? "").trim(),
          section: false,
          line: i + 1,
        };
        entries.push(entry);
        stack[depth] = entry;
        comment = [];
        continue;
      }
    }
    comment = [];
    // Anything else — a list item, a key of a free-form map — is part of
    // the value of the documented key it is indented under.
    let owner: ConfigEntry | undefined;
    for (let d = Math.min(stack.length, Math.floor(indent / 2)) - 1; d >= 0 && !owner; d--) owner = stack[d];
    owner ??= stack[stack.length - 1];
    if (owner) {
      const rel = raw.slice(Math.min(indent, (owner.depth + 1) * 2));
      owner.value = owner.value ? `${owner.value}\n${rel}` : rel;
    }
  }
  return entries;
}

/** The value of a key as a plain string: quotes removed; undefined when the key is absent. */
export function configValue(entries: ConfigEntry[], path: string): string | undefined {
  const e = entries.find((x) => x.path === path);
  if (!e) return undefined;
  const v = e.value;
  if (v.length >= 2 && ((v.startsWith('"') && v.endsWith('"')) || (v.startsWith("'") && v.endsWith("'")))) {
    return v.slice(1, -1);
  }
  return v;
}

/** Whether a key is set to true. */
export function configOn(entries: ConfigEntry[], path: string): boolean {
  return configValue(entries, path) === "true";
}

/** An empty value: "", {} or []. */
export function isEmptyValue(value: string): boolean {
  return ["", '""', "''", "{}", "[]"].includes(value.trim());
}

/** Entries that match every word of the query in their path, value or documentation. */
export function searchConfig(entries: ConfigEntry[], query: string): ConfigEntry[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return entries;
  const hits = entries.filter((e) => {
    const hay = `${e.path}\n${e.value}\n${e.doc}`.toLowerCase();
    return words.every((w) => hay.includes(w));
  });
  // A section that matches brings its keys along; a key that matches brings its sections.
  const keep = new Set<string>();
  for (const h of hits) {
    keep.add(h.path);
    const parts = h.path.split(".");
    for (let i = 1; i < parts.length; i++) keep.add(parts.slice(0, i).join("."));
    if (h.section) for (const e of entries) if (e.path.startsWith(h.path + ".")) keep.add(e.path);
  }
  return entries.filter((e) => keep.has(e.path));
}

export type DocPart = { kind: "text" | "code"; text: string } | { kind: "link"; text: string; href: string };

/**
 * A documentation comment as parts to render: `code` and [text](https://…)
 * links. Only https links become links.
 */
export function docParts(doc: string): DocPart[] {
  const parts: DocPart[] = [];
  // Comment lines are wrapped; a wrap inside a link or code span is a space.
  const text = doc.replace(/\n/g, " ");
  const re = /`([^`]+)`|\[([^\]]+)\]\((https:\/\/[^)\s]+)\)/g;
  let last = 0;
  for (let m = re.exec(text); m; m = re.exec(text)) {
    if (m.index > last) parts.push({ kind: "text", text: text.slice(last, m.index) });
    if (m[1] !== undefined) parts.push({ kind: "code", text: m[1] });
    else parts.push({ kind: "link", text: m[2], href: m[3] });
    last = m.index + m[0].length;
  }
  if (last < text.length) parts.push({ kind: "text", text: text.slice(last) });
  return parts;
}
