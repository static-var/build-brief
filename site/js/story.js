// The opening. Scrolling moves the camera into the elephant, then turns it into the brief.
import { BASELINE, colorOf, glyphIndex } from "./gl.js";
import { loadImage, readTones, rowText } from "./log.js";
import { KIND, Mosaic, STRIDE } from "./mosaic.js";
import { keepPlaying, paper } from "./motion.js";

const FONT = '"Spline Sans Mono"';
const LINE = 1.62; // cell height for a cell width of 1
const EYE = [0.467, 0.25];
const SEAM = 80; // the next section's block edge covers this much of the stage
const SCENES = [0, 0.42, 1]; // how far to scroll for the opening, the close-up and the result
const REST = 5000; // stop drawing this long after the last scroll or pointer move

const clamp = (x) => Math.min(1, Math.max(0, x));
const part = (p, a, b) => clamp((p - a) / (b - a));
const ease = (x) => x * x * (3 - 2 * x);

// Fixed pseudo-random sequence, so a resize rebuilds the same scatter.
function sequence(seed) {
  return () => {
    seed = (seed * 1664525 + 1013904223) >>> 0;
    return seed / 4294967296;
  };
}

function boxIn(stage, element) {
  const a = stage.getBoundingClientRect();
  const b = element.getBoundingClientRect();
  return { x: b.left - a.left, y: b.top - a.top, width: b.width, height: b.height };
}

function pictureCells(image, box, width) {
  const cols = Math.round(box.width / width);
  const cell = [box.width / cols, (box.width / cols) * LINE];
  const rows = Math.round(box.height / cell[1]);
  const tones = readTones(image, cols, rows);
  const cells = [];
  for (let row = 0; row < rows; row++) {
    const text = rowText(row, cols);
    let used = 0;
    for (let col = 0; col < cols; col++) {
      const tone = tones[row * cols + col];
      if (tone < 0) continue;
      cells.push({
        x: box.x + col * cell[0],
        y: box.y + row * cell[1],
        row,
        tone,
        glyph: glyphIndex(text[used++]),
      });
    }
  }
  return { cells, cell, rows };
}

// Where each printed character of the brief sits, measured from the real text.
function letterCells(stage, element) {
  const origin = stage.getBoundingClientRect();
  const ctx = document.createElement("canvas").getContext("2d");
  ctx.font = `40px ${FONT}`;
  const { fontBoundingBoxAscent: up, fontBoundingBoxDescent: down } = ctx.measureText("x");
  const walker = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
  const range = document.createRange();
  const cells = [];
  while (walker.nextNode()) {
    const node = walker.currentNode;
    for (let i = 0; i < node.length; i++) {
      if (/\s/.test(node.data[i])) continue;
      range.setStart(node, i);
      range.setEnd(node, i + 1);
      const r = range.getBoundingClientRect();
      const height = r.width * (104 / 64);
      cells.push({
        x: r.left - origin.left,
        y: r.top - origin.top + (r.height * up) / (up + down) - height * BASELINE,
        size: [r.width, height],
        glyph: glyphIndex(node.data[i]),
      });
    }
  }
  return cells;
}

export async function startStory(root) {
  const stage = root.querySelector(".stage");
  const canvas = root.querySelector("canvas");
  const [bull, calf] = await Promise.all([
    loadImage("../img/bull.webp"),
    loadImage("../img/calf.webp"),
    document.fonts.load(`500 40px ${FONT}`),
  ]);
  const mosaic = Mosaic.create(canvas, FONT, {
    ink: colorOf(root, "--apricot"),
    shadow: colorOf(root, "--glow"),
  });
  if (!mosaic) return;

  const shots = ["opening", "close", "result"].map((name) => root.querySelector(`.${name}`));
  const [opening, close, result] = shots;
  const bullBox = opening.querySelector(".bull");
  const calfBox = result.querySelector(".calf");
  const brief = result.querySelector(".brief");
  const file = result.querySelector(".file-icon");
  let scene;

  function build() {
    const width = stage.clientWidth;
    const height = stage.clientHeight;
    mosaic.resize(width, height);
    const random = sequence(7);
    const box = boxIn(stage, bullBox);
    const from = pictureCells(bull, box, Math.max(4.6, box.width / 100));
    const small = boxIn(stage, calfBox);
    const calfCells = pictureCells(calf, small, Math.max(3.6, small.width / 96));
    const letters = letterCells(stage, brief);
    const page = boxIn(stage, file);

    // Hand out the targets evenly over the elephant, so head goes to head and feet to feet.
    const slots = from.cells.length;
    const place = (list, kind) => list.map((item, i) => ({ ...item, kind, order: (i + random() * 0.8) / list.length }));
    const moving = [...place(letters, KIND.text), ...place(calfCells.cells, KIND.calf)]
      .slice(0, slots)
      .sort((a, b) => a.order - b.order);
    const targets = new Array(slots);
    moving.forEach((item, i) => (targets[Math.floor((i * slots) / moving.length)] = item));

    const data = new Float32Array(from.cells.length * STRIDE);
    from.cells.forEach((source, i) => {
      const target = targets[i] ?? {
        kind: KIND.file,
        x: page.x + random() * page.width,
        y: page.y + random() * page.height,
        size: [2, 3],
        tone: 0.7,
        glyph: source.glyph,
      };
      const size = target.size ?? calfCells.cell;
      const across = (source.x - box.x) / box.width;
      data.set(
        [
          source.x, source.y, target.x, target.y,
          source.tone, target.tone ?? 0.5, source.glyph, target.glyph,
          across * 0.55 + random() * 0.45, random() * Math.PI * 2, 0.04 + random() * 0.2, source.row,
          size[0], size[1], target.kind,
        ],
        i * STRIDE
      );
    });
    mosaic.setCells(data);
    scene = {
      cell: from.cell,
      rows: from.rows,
      focus: [box.x + box.width * EYE[0], box.y + box.height * EYE[1]],
      centre: [width / 2, height / 2],
      zoom: Math.max(2.6, width / (width < 760 ? 24 : 42) / from.cell[0]),
    };
  }

  const measure = () => {
    const travel = root.offsetHeight - stage.offsetHeight;
    const top = parseFloat(getComputedStyle(stage).top) || 0;
    return clamp((top - root.getBoundingClientRect().top) / travel);
  };
  // Hidden words stay readable for screen readers. Only the button leaves the tab order.
  const show = (element, amount) => {
    element.style.opacity = amount;
    element.classList.toggle("away", amount < 0.01);
  };

  let progress;

  // Where the reader is: a scene of the opening, a point inside an element, or both.
  function readPlace() {
    if (scrollY < 1) return { progress: 0 };
    const bar = parseFloat(getComputedStyle(document.documentElement).getPropertyValue("--bar"));
    const bottom = root.getBoundingClientRect().bottom;
    const inside = bottom > innerHeight / 2;
    if (inside && root.classList.contains("live")) return { progress: measure() };
    const y = Math.min((inside ? bar : Math.max(bar, bottom)) + 40, innerHeight - 1);
    const element = document.elementFromPoint(innerWidth / 2, y);
    const box = element.getBoundingClientRect();
    const place = { element, y, share: (y - box.top) / box.height };
    if (inside) {
      const scene = shots.findLastIndex((shot) => shot.getBoundingClientRect().top < innerHeight / 2);
      place.progress = SCENES[Math.max(0, scene)];
    }
    return place;
  }

  function goTo(place) {
    let distance;
    const scenic = place.progress !== undefined;
    if (place.element && !(scenic && root.classList.contains("live"))) {
      const box = place.element.getBoundingClientRect();
      distance = box.top + box.height * place.share - place.y;
    } else if (root.classList.contains("live")) {
      const travel = root.offsetHeight - stage.offsetHeight;
      const top = parseFloat(getComputedStyle(stage).top) || 0;
      distance = root.getBoundingClientRect().top - top + place.progress * travel;
    } else {
      const scene = place.progress < 0.25 ? 0 : place.progress < 0.7 ? 1 : 2;
      distance = scene === 0 ? -scrollY : shots[scene].getBoundingClientRect().top - 80;
    }
    scrollBy({ top: distance, behavior: "instant" });
    progress = undefined;
  }

  // Switching between moving and still changes the height of the page. Keep the reader in place.
  let place = readPlace();
  let height = root.offsetHeight;
  function keepPlace() {
    if (paper.matches) {
      height = 0;
      return;
    }
    if (root.offsetHeight === height) return;
    height = root.offsetHeight;
    goTo(place);
  }
  addEventListener(
    "scroll",
    () => {
      if (!paper.matches && root.offsetHeight === height) place = readPlace();
    },
    { passive: true }
  );

  function play() {
    build();
    const listeners = new AbortController();
    const { signal } = listeners;
    const pointer = [-999, -999, 0];
    let push = 0;
    progress = undefined;
    let last = performance.now();
    let started = last;
    let rest = last + REST;
    let visible = true;
    let frame = 0;

    function render(now) {
      const step = Math.min(64, now - last);
      last = now;
      const target = measure();
      progress ??= target;
      progress += (target - progress) * (1 - Math.exp(-step / 70));
      if (Math.abs(target - progress) < 0.0002) progress = target;
      else rest = now + REST;
      pointer[2] += (push * (1 - part(progress, 0.05, 0.16)) - pointer[2]) * (1 - Math.exp(-step / 160));

      const dive = ease(part(progress, 0.05, 0.34));
      const back = ease(part(progress, 0.5, 0.78));
      const camera = dive - back;
      const near = clamp(camera * 2.2);
      const handoff = part(progress, 0.89, 0.92);
      mosaic.draw({
        cell: scene.cell,
        focus: scene.focus,
        aim: scene.focus.map((v, i) => v + (scene.centre[i] - v) * near),
        zoom: Math.exp(Math.log(scene.zoom) * camera),
        morph: part(progress, 0.5, 0.87),
        time: now / 1000,
        scan: ((now - started) / 1000) * 26 - 4,
        handoff,
        pointer,
      });
      show(opening, 1 - part(progress, 0.03, 0.12));
      show(close, part(progress, 0.27, 0.33) * (1 - part(progress, 0.49, 0.54)));
      show(result, part(progress, 0.74, 0.86));
      brief.style.opacity = part(progress, 0.87, 0.89);
      frame = visible && now < rest ? requestAnimationFrame(render) : 0;
    }

    function wake() {
      const now = performance.now();
      if (!frame && now > rest + REST) started = now; // let the light pass over the letters again
      rest = now + REST;
      if (frame || !visible) return;
      last = now;
      frame = requestAnimationFrame(render);
    }

    addEventListener("scroll", wake, { signal, passive: true });
    stage.addEventListener(
      "pointerleave",
      () => {
        push = 0;
        wake();
      },
      { signal }
    );
    stage.addEventListener(
      "pointermove",
      (event) => {
        if (event.pointerType !== "mouse") return;
        const r = stage.getBoundingClientRect();
        pointer[0] = event.clientX - r.left;
        pointer[1] = event.clientY - r.top;
        push = 1;
        wake();
      },
      { signal }
    );
    const seen = new IntersectionObserver(
      ([entry]) => {
        visible = entry.isIntersecting;
        if (visible) wake();
      },
      { rootMargin: `-${getComputedStyle(stage).top} 0px 0px` } // not behind the header
    );
    seen.observe(stage);
    let size = `${stage.clientWidth}x${stage.clientHeight}`;
    const sized = new ResizeObserver(() => {
      const next = `${stage.clientWidth}x${stage.clientHeight}`;
      if (next === size || paper.matches) return;
      size = next;
      build();
      wake();
    });
    sized.observe(stage);
    frame = requestAnimationFrame(render);

    return () => {
      cancelAnimationFrame(frame);
      visible = false;
      listeners.abort();
      seen.disconnect();
      sized.disconnect();
      for (const shot of shots) {
        shot.classList.remove("away");
        shot.style.opacity = "";
      }
      brief.style.opacity = "";
    };
  }

  // The moving version pins one screen, so everything it shows must fit on that screen.
  function fits() {
    const live = root.classList.contains("live");
    root.classList.add("live");
    const lowest = Math.max(brief.getBoundingClientRect().bottom, file.getBoundingClientRect().bottom);
    const room = innerHeight >= 480 && stage.getBoundingClientRect().bottom - lowest >= SEAM;
    if (!live) root.classList.remove("live");
    return room;
  }

  keepPlaying(root, { play, fits, after: keepPlace });
}
