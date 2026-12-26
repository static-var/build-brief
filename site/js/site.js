import { startHerd } from "./herd.js";
import { calm } from "./motion.js";
import { startStory } from "./story.js";

// Moving pictures are only fetched when motion is allowed and the picture is about a screen away.
// If one cannot start, its still version stays.
const waiting = new Map();
const near = new IntersectionObserver(
  (entries) => {
    for (const { isIntersecting, target } of entries) {
      if (!isIntersecting || calm.matches) continue;
      const start = waiting.get(target);
      if (!start) continue; // one batch can report the same picture twice
      waiting.delete(target);
      near.unobserve(target);
      start(target).catch(console.warn);
    }
  },
  { rootMargin: "900px 0px" }
);
for (const story of document.querySelectorAll(".story")) waiting.set(story, startStory);
for (const herd of document.querySelectorAll(".herd")) waiting.set(herd, startHerd);
const watch = () => {
  for (const picture of waiting.keys()) {
    near.unobserve(picture);
    near.observe(picture);
  }
};
calm.addEventListener("change", watch);
watch();

for (const list of document.querySelectorAll("[role=tablist]")) {
  const tabs = [...list.querySelectorAll("[role=tab]")];
  const choose = (chosen) => {
    for (const tab of tabs) {
      const on = tab === chosen;
      tab.setAttribute("aria-selected", on);
      tab.tabIndex = on ? 0 : -1;
      document.getElementById(tab.getAttribute("aria-controls")).hidden = !on;
    }
  };
  list.addEventListener("click", (event) => {
    const tab = event.target.closest("[role=tab]");
    if (tab) choose(tab);
  });
  list.addEventListener("keydown", (event) => {
    const at = tabs.indexOf(document.activeElement);
    const next = { ArrowRight: at + 1, ArrowLeft: at - 1, Home: 0, End: tabs.length - 1 }[event.key];
    if (next === undefined) return;
    event.preventDefault();
    const tab = tabs[(next + tabs.length) % tabs.length];
    choose(tab);
    tab.focus();
  });
  choose(tabs[0]);
  list.hidden = false;
}

for (const button of document.querySelectorAll("[data-copy], [data-copy-from]")) {
  const label = button.textContent;
  button.hidden = false;
  let timer;
  button.addEventListener("click", async () => {
    const source = button.dataset.copy ?? document.querySelector(`#${button.dataset.copyFrom} pre`).textContent;
    let message = "Copied";
    try {
      await navigator.clipboard.writeText(source);
    } catch {
      message = "Select the text to copy it";
    }
    button.textContent = message;
    clearTimeout(timer);
    timer = setTimeout(() => (button.textContent = label), 1800);
  });
}

// The tabs and copy buttons changed the height of the page. Someone who followed a link to a section still lands there.
document.getElementById(location.hash.slice(1))?.scrollIntoView({ behavior: "instant" });

const menu = document.querySelector(".menu");
menu?.addEventListener("click", (event) => {
  if (event.target.closest("a")) menu.open = false;
});
menu?.addEventListener("keydown", (event) => {
  if (event.key !== "Escape") return;
  menu.open = false;
  menu.querySelector("summary").focus();
});
