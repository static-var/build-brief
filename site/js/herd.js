// Elephants walking across a plain, drawn in letters. Each one carries its letters with it.
import { LETTER, buildProgram, colorOf, fitCanvas, glyphIndex, uploadLetters } from "./gl.js";
import { loadImage, rowText } from "./log.js";
import { keepPlaying } from "./motion.js";

const FONT = '"Spline Sans Mono"';
const SHEET = { cols: 8, rows: 6 }; // walk.webp holds one full stride
const SHAPE = 520 / 400;
const SOLE = 391 / 400; // where the feet touch the ground, from the top of a frame
const STRIDE = 196 / 520; // ground covered in one stride, as a share of the elephant's width
const SPEED = 44; // pixels per second
const HORIZON = 0.78;
const NEARER = 1.17; // each line of the ground is this much larger than the one behind it
const TEXT = [1024, 64];
const HERD = [
  { height: 0.74, gap: 0, phase: 0 },
  { height: 0.56, gap: 0.09, phase: 0.4 },
  { height: 0.33, gap: 0.05, phase: 0.75 },
];

const VERTEX = `#version 300 es
layout(location=0) in vec2 corner;
uniform vec2 view;
uniform vec4 box;
out vec2 uv;
void main() {
  uv = corner;
  vec2 p = (box.xy + corner * box.zw) / view * 2. - 1.;
  gl_Position = vec4(p.x, -p.y, 0., 1.);
}`;

const FRAGMENT = `#version 300 es
precision highp float;
in vec2 uv;
uniform vec2 grid;
uniform float frame; // below zero draws one line of the ground
uniform vec2 line; // which line, and how far down the ground it is
uniform vec3 ink, paper;
uniform sampler2D atlas, words, walk;
out vec4 color;
${LETTER}
vec4 still(float index, vec2 at) {
  vec2 sheet = vec2(${SHEET.cols}., ${SHEET.rows}.);
  return texture(walk, (vec2(mod(index, sheet.x), floor(index / sheet.x)) + clamp(at, .01, .99)) / sheet);
}
vec4 pose(vec2 at) {
  float now = floor(frame);
  return mix(still(now, at), still(mod(now + 1., ${SHEET.cols * SHEET.rows}.), at), frame - now);
}
void main() {
  vec2 at = uv * grid;
  vec2 cell = floor(at);
  vec2 middle = (cell + .5) / grid;
  bool ground = frame < 0.;
  ivec2 place = ivec2(cell) + ivec2(0, ground ? int(line.x) : 0);
  float glyph = floor(texelFetch(words, place % ivec2(${TEXT[0]}, ${TEXT[1]}), 0).r * 255. + .5);
  float g = letterAt(atlas, glyph, fract(at), dFdx(at), dFdy(at));
  if (ground) {
    float dark = mix(.2, 1., line.y);
    vec3 letter = dark < .5 ? ink : paper;
    color = vec4(mix(mix(paper, ink, dark), letter, g * mix(1., .55, line.y)), 1.);
    return;
  }
  // A letter fades in as the body moves over its cell, so the outline never pops.
  vec2 q = .25 / grid;
  float area = pose(middle - q).a + pose(middle + q).a + pose(middle + vec2(q.x, -q.y)).a + pose(middle + vec2(-q.x, q.y)).a;
  float dark = clamp(1.312 - pose(middle).r * 1.52, .708, 1.);
  color = vec4(mix(mix(paper, ink, dark), paper, g * .5), 1.) * smoothstep(.12, .88, area * .25);
}`;

function uploadWords(gl) {
  const data = new Uint8Array(TEXT[0] * TEXT[1]);
  for (let row = 0; row < TEXT[1]; row++) {
    const text = rowText(row * 3, TEXT[0]);
    for (let col = 0; col < TEXT[0]; col++) data[row * TEXT[0] + col] = glyphIndex(text[col]);
  }
  gl.bindTexture(gl.TEXTURE_2D, gl.createTexture());
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.R8, ...TEXT, 0, gl.RED, gl.UNSIGNED_BYTE, data);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
}

function uploadWalk(gl, image) {
  gl.bindTexture(gl.TEXTURE_2D, gl.createTexture());
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, image);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
}

export async function startHerd(root) {
  const canvas = root.querySelector("canvas");
  const pause = root.querySelector(".pause");
  const gl = canvas.getContext("webgl2", { alpha: true, antialias: false, premultipliedAlpha: true });
  if (!gl) return;
  const [walk] = await Promise.all([loadImage("../img/walk.webp"), document.fonts.load(`500 40px ${FONT}`)]);

  const u = buildProgram(gl, VERTEX, FRAGMENT, ["view", "box", "grid", "frame", "line", "ink", "paper", "atlas", "words", "walk"]);
  gl.uniform3fv(u.ink, colorOf(root, "--ink"));
  gl.uniform3fv(u.paper, colorOf(root, "--ground"));
  [u.atlas, u.words, u.walk].forEach((sampler, unit) => {
    gl.uniform1i(sampler, unit);
    gl.activeTexture(gl.TEXTURE0 + unit);
    [() => uploadLetters(gl, FONT), () => uploadWords(gl), () => uploadWalk(gl, walk)][unit]();
  });
  gl.bindVertexArray(gl.createVertexArray());
  gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([0, 0, 1, 0, 0, 1, 1, 1]), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
  gl.enable(gl.BLEND);
  gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);

  const members = HERD.slice(0, Number(root.dataset.herd));
  let view;

  function build() {
    const width = root.clientWidth;
    const height = root.clientHeight;
    fitCanvas(gl, width, height);
    const small = width < 760;
    const cell = small ? [4, 6.4] : [5, 8];
    const floor = height * HORIZON;
    let length = 0;
    const herd = members.map(({ height: share, gap, phase }) => {
      const high = floor * share;
      const wide = high * SHAPE;
      const offset = length + gap * width;
      length = offset + wide;
      return { high, wide, offset, phase, grid: [Math.round(wide / cell[0]), Math.round(high / cell[1])] };
    });
    const depth = height - floor;
    const count = Math.round(Math.log(1 + (depth * (NEARER - 1)) / cell[1]) / Math.log(NEARER));
    const first = (depth * (NEARER - 1)) / (NEARER ** count - 1);
    const lines = Array.from({ length: count }, (_, i) => ({
      top: floor + (first * (NEARER ** i - 1)) / (NEARER - 1),
      high: first * NEARER ** i,
      depth: i / (count - 1),
    }));
    view = { width, height, cell, lines, floor, herd, length, start: width * (small ? 0.1 : 0.3) };
  }

  function quad(box, grid, frame) {
    gl.uniform4fv(u.box, box);
    gl.uniform2fv(u.grid, grid);
    gl.uniform1f(u.frame, frame);
    gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
  }

  function draw(seconds) {
    const { width, height, cell, lines, floor, herd, length, start } = view;
    const travelled = seconds * SPEED;
    const loop = width + length;
    gl.uniform2f(u.view, width, height);
    gl.clearColor(0, 0, 0, 0);
    gl.clear(gl.COLOR_BUFFER_BIT);
    lines.forEach(({ top, high, depth }, i) => {
      gl.uniform2f(u.line, i, depth);
      quad([0, top, width, high], [width / (high * (cell[0] / cell[1])), 1], -1);
    });
    for (const { high, wide, offset, phase, grid } of herd) {
      const x = ((((start + offset - travelled + wide) % loop) + loop) % loop) - wide;
      const stride = travelled / (wide * STRIDE) + phase;
      const frame = (stride % 1) * SHEET.cols * SHEET.rows;
      quad([x, floor + 2 - high * SOLE, wide, high], grid, frame);
    }
  }

  let seconds = 0;
  let paused = false;

  function play() {
    let last = 0;
    let visible = false;
    let frame = 0;
    const tick = (now) => {
      seconds += Math.min(now - last, 50) / 1000;
      last = now;
      draw(seconds);
      frame = requestAnimationFrame(tick);
    };
    const update = () => {
      cancelAnimationFrame(frame);
      if (!visible || paused) return;
      last = performance.now();
      frame = requestAnimationFrame(tick);
    };
    const seen = new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting;
      update();
    });
    const sized = new ResizeObserver(() => {
      build();
      draw(seconds);
    });
    root.classList.add("live");
    build();
    draw(seconds);
    seen.observe(root);
    sized.observe(root);
    pause.hidden = false;
    pause.onclick = () => {
      paused = !paused;
      pause.textContent = paused ? "Play animation" : "Pause animation";
      update();
    };
    return () => {
      cancelAnimationFrame(frame);
      seen.disconnect();
      sized.disconnect();
      root.classList.remove("live");
      pause.hidden = true;
    };
  }

  keepPlaying(canvas, () => true, play);
}
