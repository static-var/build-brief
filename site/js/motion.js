// Decides when a picture may move, and brings the still version back when it may not.
const calm = matchMedia("(prefers-reduced-motion: reduce)");

export function whenMotionAllowed(start) {
  if (calm.matches) calm.addEventListener("change", start, { once: true });
  else start();
}

// play() starts the moving version and returns a function that stops it.
export function keepPlaying(canvas, fits, play) {
  let stop;
  let lost = false;
  const update = () => {
    const wanted = !lost && !calm.matches && fits();
    if (wanted && !stop) {
      stop = play();
    } else if (!wanted && stop) {
      stop();
      stop = undefined;
    }
  };
  canvas.addEventListener("webglcontextlost", () => {
    lost = true;
    update();
  });
  calm.addEventListener("change", update);
  addEventListener("resize", update);
  update();
}
