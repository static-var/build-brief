import { startHerd } from "./herd.js";
import { whenMotionAllowed } from "./motion.js";
import { startStory } from "./story.js";

const story = document.querySelector(".story");
if (story) whenMotionAllowed(() => startStory(story));

// The elephants load when they are about a screen away.
const near = new IntersectionObserver(
  (entries) => {
    for (const { isIntersecting, target } of entries) {
      if (!isIntersecting) continue;
      near.unobserve(target);
      whenMotionAllowed(() => startHerd(target));
    }
  },
  { rootMargin: "900px 0px" }
);
for (const herd of document.querySelectorAll(".herd")) near.observe(herd);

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

const menu = document.querySelector(".menu");
menu?.addEventListener("click", (event) => {
  if (event.target.closest("a")) menu.open = false;
});
menu?.addEventListener("keydown", (event) => {
  if (event.key !== "Escape") return;
  menu.open = false;
  menu.querySelector("summary").focus();
});
