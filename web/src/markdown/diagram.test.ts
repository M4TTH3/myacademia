import assert from "node:assert/strict";
import test from "node:test";
import { fit, readDiagram } from "./diagram.ts";

// What is refused, and why, is in the cases Go and this share (syntax.test.ts).
test("a drawing is read as parts, with what each says of steps", () => {
  const { svg, err } = readDiagram(`<svg viewBox="0 0 640 260">
  <g class="small  faint" data-step="2-">
    <circle cx="1.5" r="1|-2|.5" data-hot="1-2"/>
    <text x="9">a &lt; <tspan dy="4">b</tspan></text>
  </g>
</svg>
`);
  assert.equal(err, "");
  const none = { classes: [], attrs: [], moving: [], children: [] };
  assert.deepEqual(svg, {
    ...none, name: "svg", attrs: [["viewBox", "0 0 640 260"]], children: [{
      ...none, name: "g", classes: ["small", "faint"], shown: { from: 2, to: 0 }, children: [
        { ...none, name: "circle", attrs: [["cx", "1.5"]], moving: [["r", [1, -2, 0.5]]], hot: { from: 1, to: 2 } },
        { ...none, name: "text", attrs: [["x", "9"]], children: ["a < ", { ...none, name: "tspan", attrs: [["dy", "4"]], children: ["b"] }] },
      ],
    }],
  });
});

test("names every object has are not elements or attributes", () => {
  for (const bad of ["<constructor/>", '<rect constructor="1"/>', '<rect toString="1"/>', "<text>&constructor;</text>", '<g class="constructor"/>']) {
    assert.notEqual(readDiagram(`<svg viewBox="0 0 9 9">${bad}</svg>`).err, "", bad);
  }
});

test("what a drawing says of steps must fit them", () => {
  const d = readDiagram('<svg viewBox="0 0 9 9"><rect x="1|2|3"/><g data-step="3"/></svg>');
  assert.equal(fit(d, 3), "");
  assert.match(fit(d, 2), /has 3 values for 2 steps/);
  assert.match(fit(d, 0), /only in a diagram its steps share/);
});

// Go has the same test. The shared cases are too small for it.
test("a drawing has a size limit, in characters", () => {
  const drawn = (n: number) => {
    const around = '<svg viewBox="0 0 9 9"><text></text></svg>';
    return readDiagram(around.replace("</text>", "😀".repeat(n - around.length) + "</text>")).err;
  };
  assert.equal(drawn(65536), "");
  assert.equal(drawn(65537), "a diagram takes at most 65536 characters");
});
