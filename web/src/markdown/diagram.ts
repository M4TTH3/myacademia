// Reads a ```{diagram} block: a drawing in a small part of SVG. It follows internal/syntax/diagram.go,
// word for word in its messages, with the elements, attributes and classes in one shared table.
// Nothing outside the table is let through, and what is drawn is the tree read here, never the source.

import table from "../../../internal/syntax/diagram.json" with { type: "json" };

interface Element {
  holds?: "parts" | "text";
  attrs?: Record<string, string>; // the kind of value each takes
}

const every: Record<string, string> = table.every; // attributes of everything in the svg
const elements = new Map(Object.entries(table.elements as Record<string, Element>));
const values = new Map(Object.entries(table.values).map(([k, v]) => [k, { pattern: new RegExp(v.pattern), like: v.like }]));
const classes = table.classes;

/** The steps a part is shown or marked at: to is 0 when the range has no end. */
export interface Range {
  from: number;
  to: number;
}

export interface Part {
  name: string;
  classes: string[];
  attrs: [string, string][];
  /** Numbers with one value for each step. */
  moving: [string, number[]][];
  shown?: Range;
  hot?: Range;
  children: (Part | string)[];
}

/** Something a diagram says of steps: a range, or one value for each. */
interface Use {
  line: number;
  attr: string;
  value: string;
  values: number; // how many, 0 for a range
  range?: Range;
}

export interface Diagram {
  svg: Part | null;
  uses: Use[];
  err: string;
}

const maxSize = 64 << 10; // characters
const maxDepth = 20;
const msg = {
  root: `a diagram is one <svg viewBox="0 0 640 260"> element with nothing around it`,
  tag: `tags are written <name attr="value">, with no comments`,
  text: "write & as &amp;, < as &lt; and other characters as they are",
  steps: "data-step, data-hot and values split by | go only in a diagram its steps share: directly inside :::{steps}",
};

const tag = /<(\/?)([A-Za-z][A-Za-z0-9-]*)((?:[ \n\t]+[A-Za-z][A-Za-z0-9:-]*="[^"<]*")*)[ \n\t]*(\/?)>/y;
const attribute = /([A-Za-z][A-Za-z0-9:-]*)="([^"<]*)"/g;
const newlines = (s: string) => s.split("\n").length - 1;
const names = ["svg", "g", ...[...elements.keys()].filter((n) => n !== "svg" && n !== "g").sort()];
const attrNames = (name: string, el: Element) => [...Object.keys(el.attrs ?? {}).sort(), ...(name === "svg" ? [] : Object.keys(every).sort())];

/** Reads a drawing. err is "" when it is fine. */
export function readDiagram(src: string): Diagram {
  const d: Diagram = { svg: null, uses: [], err: "" };
  // An emoji is two of what length counts.
  if (src.length > maxSize && [...src].length > maxSize) return { ...d, err: `a diagram takes at most ${maxSize} characters` };
  const open: Part[] = [];
  let line = 1;
  let done = false;
  const bad = (why: string) => ({ ...d, err: `line ${line} of the diagram: ${why}` });
  for (let i = 0; i < src.length;) {
    const around = open[open.length - 1];
    if (src[i] !== "<") {
      const next = src.indexOf("<", i);
      const text = src.slice(i, next < 0 ? src.length : next);
      i += text.length;
      if (around && elements.get(around.name)!.holds === "text") {
        const shown = unescape(text);
        if (shown === null) return bad(msg.text);
        around.children.push(shown);
      } else if (/[^ \n\t]/.test(text)) {
        line += newlines(/^[ \n\t]*/.exec(text)![0]);
        return bad(around ? "words go in a <text>" : msg.root);
      }
      line += newlines(text);
      continue;
    }
    tag.lastIndex = i;
    const m = tag.exec(src);
    if (!m) return bad(msg.tag);
    const [all, closing, name, attrs, empty] = m;
    const el = elements.get(name);
    if (!el) return bad(`<${name}> is not allowed. A diagram takes ${names.join(", ")}`);
    if (closing) {
      if (around?.name !== name || attrs || empty) return bad(`</${name}> closes nothing`);
      open.pop();
      done = open.length === 0;
    } else {
      if ((name === "svg") !== !around || done) return bad(msg.root);
      if (around) {
        const holds = elements.get(around.name)!.holds;
        if (!holds || (holds === "text") !== (name === "tspan")) return bad(`<${name}> does not go in <${around.name}>`);
      }
      const part: Part = { name, classes: [], attrs: [], moving: [], children: [] };
      const why = readAttrs(part, el, attrs, line, d.uses);
      if (why) return bad(why);
      if (around) around.children.push(part);
      else d.svg = part;
      if (!empty) {
        if (open.push(part) > maxDepth) return bad(`elements nest at most ${maxDepth} deep`);
      } else done = open.length === 0;
    }
    line += newlines(all);
    i += all.length;
  }
  if (open.length) return bad(`<${open[open.length - 1].name}> is not closed`);
  return done ? d : bad(msg.root);
}

function readAttrs(part: Part, el: Element, src: string, line: number, uses: Use[]): string {
  const { name } = part;
  const seen = new Set<string>();
  for (const [, key, value] of src.matchAll(attribute)) {
    const own = el.attrs && Object.hasOwn(el.attrs, key) ? el.attrs[key] : undefined;
    const kind = own ?? (name !== "svg" && Object.hasOwn(every, key) ? every[key] : undefined);
    if (!kind) {
      return `<${name}> takes no ${key}. It takes ${attrNames(name, el).join(", ")}. Colours, arrows and kinds of text are classes: ${classes.join(", ")}`;
    }
    if (seen.has(key)) return `<${name}> has two ${key}`;
    seen.add(key);
    if (kind === "class") {
      part.classes = value.split(" ").filter(Boolean);
      const unknown = part.classes.find((c) => !classes.includes(c));
      if (unknown) return `there is no class ${unknown}. The classes are ${classes.join(", ")}`;
      continue;
    }
    const { pattern, like } = values.get(kind)!;
    const each = kind === "number" ? value.split("|") : [value];
    if (!each.every((v) => pattern.test(v))) return `${key}="${value}" is not allowed. Write it like ${like}`;
    if (kind === "steps") {
      const [from, to] = value.split("-");
      const range = { from: Number(from), to: to === undefined ? Number(from) : Number(to) };
      if (key === "data-step") part.shown = range;
      else part.hot = range;
      uses.push({ line, attr: key, value, values: 0, range });
    } else if (each.length > 1) {
      part.moving.push([key, each.map(Number)]);
      uses.push({ line, attr: key, value, values: each.length });
    } else {
      part.attrs.push([key, value]);
    }
  }
  return name === "svg" && !seen.has("viewBox") ? msg.root : "";
}

/** Why what d says of steps does not fit n of them, "" if it does. n is 0 for a diagram no steps share. */
export function fit(d: Diagram, n: number): string {
  for (const u of d.uses) {
    let why = "";
    if (n === 0) why = msg.steps;
    else if (u.range) {
      const { from, to } = u.range;
      if (Math.max(from, to) > n || (to > 0 && to < from)) why = `${u.attr}="${u.value}" does not fit the ${n} steps`;
    } else if (u.values !== n) why = `${u.attr}="${u.value}" has ${u.values} values for ${n} steps. Give one for each`;
    if (why) return `line ${u.line} of the diagram: ${why}`;
  }
  return "";
}

const entities: Record<string, string> = { "&amp;": "&", "&lt;": "<", "&gt;": ">", "&quot;": '"', "&apos;": "'" };

/** The characters a drawing's words write as entities, null if one is not known. */
function unescape(s: string): string | null {
  let known = true;
  const out = s.replace(/&[^;&]*;?/g, (e) => {
    if (Object.hasOwn(entities, e)) return entities[e];
    known = false;
    return "";
  });
  return known ? out : null;
}
