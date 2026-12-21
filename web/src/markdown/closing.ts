// Where a :::{name} container closes, found as internal/syntax finds it. Go's container ends at a
// line of enough colons only while no fence or container inside it is open, and what is open
// depends on every list, quote and paragraph in between. So this follows goldmark's own block
// rules line by line, quirks included: parser.go, list.go, list_item.go, blockquote.go,
// fcode_block.go, code_block.go and the parsers in internal/syntax/blocks.go.

/** How deep containers nest. Each open one is asked about every line, so deep nesting costs
 * lines times depth. */
export const maxDepth = 20;

const colonOpen = /^(:{3,})\{/;
const colonClose = /^:{3,}[ \t]*$/;
const markers = /^[ \t]*(?:>[ \t]?[ \t]*)*/;

const isSpace = (c: string | undefined) => c === " " || c === "\t" || c === "\n" || c === "\r";
const tabWidth = (col: number) => 4 - (col % 4);

/** The column of s[i], a tab going to the next stop of 4. */
export function column(s: string, i: number): number {
  let c = 0;
  for (let k = 0; k < i; k++) c = s[k] === "\t" ? c + tabWidth(c) : c + 1;
  return c;
}

function isBlank(s: string): boolean {
  for (const c of s) if (!isSpace(c)) return false;
  return true;
}

/** The width of the spaces and tabs s starts with, from column col, and how many there are. It
 * stops once the width reaches limit. */
function indentWidth(s: string, col: number, limit = Infinity): [number, number] {
  let w = 0;
  let i = 0;
  for (; i < s.length && w < limit; i++) {
    if (s[i] === " ") w++;
    else if (s[i] === "\t") w += tabWidth(col + w);
    else break;
  }
  return [w, i];
}

/** Where width columns of indent end in s, and the columns of a tab left over, or -1. The first
 * pad characters of s are columns of a tab already taken. */
function indentPosition(s: string, col: number, width: number, pad = 0): [number, number] {
  if (width === 0) return [0, pad];
  let w = 0;
  let i = 0;
  for (let p = pad; i < s.length; i++) {
    if (p > 0) {
      p--;
      w++;
    } else if (s[i] === "\t" && w < width) w += tabWidth(col + w);
    else if (s[i] === " " && w < width) w++;
    else break;
  }
  return w >= width ? [i - pad, w - width] : [-1, -1];
}

/** A line as goldmark's reader holds it: the whole line s, read from i, after pad columns of a
 * tab already taken. */
export class Reader {
  s: string;
  i: number;
  pad: number;

  constructor(s: string, i: number, pad: number) {
    this.s = s;
    this.i = i;
    this.pad = pad;
  }

  /** The rest of the line, the columns left of a tab as spaces. */
  peek(): string {
    return " ".repeat(this.pad) + this.s.slice(this.i);
  }

  /** The column the rest starts at. */
  col(): number {
    return column(this.s, this.i) - this.pad;
  }

  blank(): boolean {
    return isBlank(this.s.slice(this.i));
  }

  /** Moves n characters on, columns of a tab first, then keeps pad columns of a tab. */
  advance(n: number, pad = 0): void {
    for (; n > 0 && this.i < this.s.length && this.s[this.i] !== "\n"; n--) {
      if (this.pad > 0) this.pad--;
      else this.i++;
    }
    if (pad > this.pad) this.pad = pad;
  }

  toEnd(): void {
    this.i = this.s.endsWith("\n") ? this.s.length - 1 : this.s.length;
    this.pad = 0;
  }
}

type Kind = "container" | "quote" | "list" | "item" | "fence" | "math" | "code" | "para" | "leaf";

interface Block {
  kind: Kind;
  parent: Block | null;
  kids: number;
  last?: Block;     // a list's last item
  offset?: number;  // an item's text column, from where its list starts
  marker?: string;  // a list's
  colons?: number;  // a container's
  ch?: string;      // a fence's character
  size?: number;    // and length
  closed?: boolean; // display math closed on its first line
}

// What a block's Continue says.
const CLOSE = 0;
const LEAF = 1;
const KIDS = 2;

// What openBlocks did.
const NONE = 0;
const OPENED = 1;
const LAZY = 2;

interface Item {
  start: number;  // where the marker starts
  end: number;    // and ends
  text: number;   // where the text starts, -1 if there is none
  stop: number;   // where it stops
  ordered: boolean;
}

/** A list item marker as goldmark's parseListItem reads it. Spaces before it count, a tab does
 * not. */
function listItem(line: string): Item | null {
  let i = 0;
  while (i < line.length && line[i] === " ") i++;
  if (i > 3) return null;
  const start = i;
  let ordered = false;
  if (line[i] === "-" || line[i] === "*" || line[i] === "+") i++;
  else {
    while (i < line.length && line[i] >= "0" && line[i] <= "9") i++;
    if (i === start || i - start > 9 || (line[i] !== "." && line[i] !== ")")) return null;
    i++;
    ordered = true;
  }
  if (i < line.length && line[i] !== "\n" && indentWidth(line.slice(i), 0)[0] === 0) return null;
  if (i >= line.length) return { start, end: i, text: -1, stop: -1, ordered };
  const stop = line.endsWith("\n") && line[i] !== "\n" ? line.length - 1 : line.length;
  return { start, end: i, text: i, stop, ordered };
}

function thematicBreak(line: string, col: number): boolean {
  const [w, pos] = indentWidth(line, col);
  if (w > 3) return false;
  let mark = "";
  let count = 0;
  for (let i = pos; i < line.length; i++) {
    const c = line[i];
    if (isSpace(c)) continue;
    if (!mark) {
      if (c !== "*" && c !== "-" && c !== "_") return false;
      mark = c;
    } else if (c !== mark) return false;
    count++;
  }
  return count > 2;
}

/** A setext heading's underline character, or "". */
function setextBar(line: string): string {
  let start = 0;
  while (start < line.length && line[start] === " ") start++;
  if (start > 3) return "";
  let end = line.length;
  while (end > start && isSpace(line[end - 1])) end--;
  const c = line[start] === "=" ? "=" : "-";
  let i = start;
  while (i < end && line[i] === c) i++;
  return i > start && i === end ? c : "";
}

/** The block parsers goldmark tries on a line, by its first character after the indent. The
 * ones that never open a block here are left out. */
function parsers(c: string | undefined): string[] {
  const free = ["code", "para"];
  switch (c) {
    case "-":
      return ["setext", "break", "list", "item", ...free];
    case "=":
      return ["setext", ...free];
    case "*":
      return ["break", "list", "item", ...free];
    case "_":
      return ["break", ...free];
    case "+":
      return ["list", "item", ...free];
    case "#":
      return ["heading", ...free];
    case ":":
      return ["container", "stray", ...free];
    case "$":
      return ["math", ...free];
    case "`":
    case "~":
      return ["fence", ...free];
    case ">":
      return ["quote", ...free];
    default:
      return c !== undefined && c >= "0" && c <= "9" ? ["list", "item", ...free] : free;
  }
}

/** The blocks open in a container, read a line at a time as goldmark reads them. */
export class Inside {
  private open: Block[];
  private emptyItem = false; // goldmark's emptyListItemWithBlankLines
  private skipList = false;  // goldmark's skipListParserKey
  private ruleLine = -1;     // the last line a list tested for a thematic break
  private line = 0;
  private later = false;
  private outer: number;

  /** outer is how many containers this one is in. */
  constructor(colons: number, outer: number) {
    this.outer = outer;
    this.open = [{ kind: "container", parent: null, kids: 0, colons }];
  }

  /** Reads line n, true if it closes the container. later says a line after it ends with $$,
   * which display math needs to open. */
  read(r: Reader, n: number, later: boolean): boolean {
    this.line = n;
    this.later = later;
    const open = this.open;
    let lastIndex = open.length - 1;
    for (let i = 0; i <= lastIndex; i++) {
      const b = open[i];
      if (b.kind !== "para") {
        const st = this.goOn(b, r, i);
        if (st === CLOSE && i === 0) return true;
        if (st === KIDS && i === lastIndex) {
          this.openBlocks(b, r);
          break;
        }
        if (st !== CLOSE) continue;
      }
      // Block i ends here, unless the line goes on with a paragraph.
      const lastNode = open[lastIndex];
      if (this.openBlocks(open[i - 1], r) !== LAZY) {
        if (open[lastIndex] !== lastNode) lastIndex--; // a setext heading took the paragraph
        open.splice(i, lastIndex - i + 1);
      }
      break;
    }
    return false;
  }

  /** Whether a list around the container ends at the next line that is not blank. goldmark ends
   * every list it asks about once an empty item has had a blank line, until a list item opens. */
  endsLists(): boolean {
    return this.emptyItem;
  }

  /** Whether a container or fence inside block i is open. */
  private innerOpen(i: number): boolean {
    for (let k = i + 1; k < this.open.length; k++) if (this.open[k].kind === "container" || this.open[k].kind === "fence") return true;
    return false;
  }

  /** A block's Continue. */
  private goOn(b: Block, r: Reader, i: number): number {
    const line = r.peek();
    switch (b.kind) {
      case "container": {
        if (!line.includes(":::")) return KIDS;
        let t = line.replace(/\n+$/, "");
        t = t.slice(markers.exec(t)![0].length);
        if (!colonClose.test(t) || t.replace(/[ \t]+$/, "").length < b.colons! || this.innerOpen(i)) return KIDS;
        r.toEnd();
        return CLOSE;
      }
      case "quote":
        return this.quote(r) ? KIDS : CLOSE;
      case "list":
        return this.listGoesOn(b, r, line);
      case "item": {
        if (r.blank()) {
          r.toEnd();
          return KIDS;
        }
        const offset = b.offset!;
        const empty = b.kids === 0 && this.emptyItem;
        const [indent] = indentWidth(line, r.col(), Math.max(offset, 4));
        if ((empty || indent < offset) && indent < 4) {
          if (listItem(line)) {
            this.skipList = true;
            return CLOSE;
          }
          if (!empty) return CLOSE;
        }
        const [pos, pad] = indentPosition(line, r.col(), offset);
        r.advance(pos, pad);
        return KIDS;
      }
      case "fence": {
        const [w, pos] = indentWidth(line, r.col());
        let end = pos;
        while (end < line.length && line[end] === b.ch) end++;
        r.toEnd();
        return w < 4 && end - pos >= b.size! && isBlank(line.slice(end)) ? CLOSE : LEAF;
      }
      case "math":
        if (b.closed) return CLOSE;
        r.toEnd();
        return line.replace(/[ \t\n]+$/, "").endsWith("$$") ? CLOSE : LEAF;
      case "code":
        if (indentPosition(line, r.col(), 4, r.pad)[0] < 0 && !isBlank(line)) return CLOSE;
        r.toEnd();
        return LEAF;
      default:
        return CLOSE; // headings, thematic breaks and stray colons are a line long
    }
  }

  /** A quote marker: at most 3 columns in, then a space or one column of a tab is taken. */
  private quote(r: Reader): boolean {
    const line = r.peek();
    const [w, pos] = indentWidth(line, r.col(), 4);
    if (w > 3 || line[pos] !== ">") return false;
    r.advance(pos + 1);
    if (line[pos + 1] === " ") r.advance(1);
    else if (line[pos + 1] === "\t") r.advance(1, tabWidth(r.col()) - 1);
    return true;
  }

  private listGoesOn(b: Block, r: Reader, line: string): number {
    const item = b.last!;
    if (r.blank()) {
      if (item.kids === 0) this.emptyItem = true;
      return KIDS;
    }
    const offset = item.offset!;
    const lastEmpty = item.kids === 0;
    const [indent] = indentWidth(line, r.col(), Math.max(offset, 4));
    if (indent < offset || lastEmpty) {
      const m = indent < 4 ? listItem(line) : null;
      if (m && m.start - offset < 4) {
        if (line[m.end - 1] !== b.marker) return CLOSE;
        // A thematic break ends the list, unless it underlines a paragraph. goldmark tests a line
        // once, for the first list that asks.
        let rule = false;
        if (this.line > this.ruleLine) {
          rule = thematicBreak(line.slice(m.end - 1), 0);
          this.ruleLine = this.line;
        }
        const heading = this.open[this.open.length - 1].kind === "para" && setextBar(line.slice(m.end - 1)) === "-";
        return rule && !heading ? CLOSE : KIDS;
      }
      if (!lastEmpty) return CLOSE;
    }
    if (lastEmpty && indent < offset) return CLOSE;
    return this.emptyItem ? CLOSE : KIDS;
  }

  /** goldmark's openBlocks: opens the blocks the line starts in parent, or goes on with the
   * paragraph that is open. */
  private openBlocks(parent: Block, r: Reader): number {
    let result = NONE;
    const para = this.open[this.open.length - 1].kind === "para";
    for (;;) {
      const line = r.peek();
      if (line === "" || line[0] === "\n") break;
      const [w, pos] = indentWidth(line, r.col());
      const at = w >= line.length ? -1 : pos;
      let made: [Block, boolean] | null = null;
      for (const p of parsers(line[pos])) {
        if (para && result === NONE && (p === "code" || p === "para")) continue;
        if (w > 3 && p !== "code") continue;
        if ((made = this.start(p, parent, r, line, at))) break;
      }
      if (!made) break;
      parent.kids++;
      result = OPENED;
      this.open.push(made[0]);
      if (!made[1]) break;
      parent = made[0];
    }
    if (result === NONE && para && !isBlank(r.peek())) {
      r.toEnd();
      result = LAZY;
    }
    return result;
  }

  /** A block parser's Open: the block, and whether it holds others. */
  private start(p: string, parent: Block, r: Reader, line: string, at: number): [Block, boolean] | null {
    const last = this.open[this.open.length - 1];
    const block = (kind: Kind, more: Partial<Block> = {}): Block => ({ kind, parent, kids: 0, ...more });
    const rest = at < 0 ? "" : line.slice(at).replace(/\n+$/, "");
    switch (p) {
      case "setext":
        if (last.kind !== "para" || last.parent !== parent || !setextBar(line)) return null;
        this.open.pop(); // the paragraph becomes the heading
        return [block("leaf"), false];
      case "break":
        if (!thematicBreak(line, r.col())) return null;
        r.toEnd();
        return [block("leaf"), false];
      case "list": {
        if (last.kind === "list" || this.skipList) {
          this.skipList = false;
          return null;
        }
        const m = listItem(line);
        if (!m) return null;
        // Only an item with text, numbered 1 if numbered, ends a paragraph.
        const interrupts = !(m.ordered && Number(line.slice(m.start, m.end - 1)) !== 1) && m.text >= 0 && !isBlank(line.slice(m.text, m.stop));
        if (last.kind === "para" && last.parent === parent && !interrupts) return null;
        this.emptyItem = false;
        return [block("list", { marker: line[m.end - 1] }), true];
      }
      case "item": {
        if (parent.kind !== "list") return null;
        const m = listItem(line);
        if (!m || m.start - (parent.last?.offset ?? 0) > 3) return null;
        this.emptyItem = false;
        const empty = m.text < 0 || isBlank(line.slice(m.text, m.stop));
        let off = empty ? 1 : indentWidth(line.slice(m.text), m.text)[0];
        if (off > 4) off = 1;
        const node = block("item", { offset: m.end + off });
        parent.last = node;
        if (empty) return [node, false];
        const [pos, pad] = indentPosition(line.slice(m.text), m.text, off);
        r.advance(m.end + pos, pad);
        return [node, true];
      }
      case "code":
        if (indentPosition(line, r.col(), 4, r.pad)[0] < 0 || isBlank(line)) return null;
        r.toEnd();
        return [block("code"), false];
      case "heading": {
        if (at < 0) return null;
        let i = at;
        while (line[i] === "#") i++;
        if (i - at > 6 || (i < line.length && !isSpace(line[i]))) return null;
        r.toEnd();
        return [block("leaf"), false];
      }
      case "container": {
        const m = colonOpen.exec(rest);
        if (!m) return null;
        r.toEnd();
        let depth = this.outer;
        for (const b of this.open) if (b.kind === "container") depth++;
        // One too deep is a stray line.
        return depth >= maxDepth ? [block("leaf"), false] : [block("container", { colons: m[1].length }), true];
      }
      case "stray":
        if (at < 0 || !colonClose.test(rest)) return null;
        r.toEnd();
        return [block("leaf"), false];
      case "math": {
        if (!rest.startsWith("$$")) return null;
        const first = rest.slice(2).trim();
        const closed = first.endsWith("$$");
        if (closed ? first.length < 3 : first.includes("$$") || !this.later) return null;
        r.toEnd();
        return [block("math", { closed }), false];
      }
      case "fence": {
        if (at < 0) return null;
        const ch = line[at];
        let i = at;
        while (line[i] === ch) i++;
        if (i - at < 3 || (ch === "`" && i < line.length - 1 && line.slice(i).includes("`"))) return null;
        return [block("fence", { ch, size: i - at }), false];
      }
      case "quote":
        return this.quote(r) ? [block("quote"), true] : null;
      default:
        if (isBlank(line)) return null;
        r.toEnd();
        return [block("para"), false];
    }
  }
}
