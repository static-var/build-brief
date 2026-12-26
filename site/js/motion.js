// Decides when a picture may move, and brings the still version back when it may not.
export const calm = matchMedia("(prefers-reduced-motion: reduce)");
export const paper = matchMedia("print");

// play() starts the moving version and returns a function that stops it.
// after() runs whenever the layout may have changed.
export function keepPlaying(root, { play, fits = () => true, after = () => {} }) {
  let stop;
  let broken = false;
  const update = () => {
    const wanted = !broken && !calm.matches && !paper.matches && fits();
    if (wanted && !stop) {
      root.classList.add("live");
      try {
        stop = play();
      } catch (error) {
        broken = true;
        root.classList.remove("live");
        console.warn(error);
      }
    } else if (!wanted && stop) {
      stop();
      stop = undefined;
      root.classList.remove("live");
    }
    after();
  };
  root.querySelector("canvas").addEventListener("webglcontextlost", () => {
    broken = true;
    update();
  });
  calm.addEventListener("change", update);
  paper.addEventListener("change", update);
  addEventListener("resize", update);
  update();
}
