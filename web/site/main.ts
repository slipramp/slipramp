const toggle = document.querySelector<HTMLButtonElement>(".menu-toggle");
const nav = document.querySelector<HTMLElement>("#navigation");

if (toggle && nav) {
  const closeMenu = () => toggle.setAttribute("aria-expanded", "false");

  toggle.addEventListener("click", () => {
    toggle.setAttribute("aria-expanded", String(toggle.getAttribute("aria-expanded") !== "true"));
  });

  document.addEventListener("click", (event) => {
    if (event.target instanceof Node && !toggle.contains(event.target)) closeMenu();
  });

  document.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && toggle.getAttribute("aria-expanded") === "true") {
      closeMenu();
      toggle.focus();
    }
  });

  document.addEventListener("focusin", (event) => {
    if (event.target instanceof Node && !nav.contains(event.target) && event.target !== toggle) {
      closeMenu();
    }
  });
}

for (const motion of document.querySelectorAll<HTMLButtonElement>(".motion")) {
  motion.hidden = false;
  motion.addEventListener("click", () => {
    motion.setAttribute("aria-pressed", String(motion.getAttribute("aria-pressed") !== "true"));
  });
}

const diagram = document.querySelector(".run-diagram");
if (diagram) {
  const visibility = new IntersectionObserver(
    (entries) => {
      for (const entry of entries) {
        entry.target.classList.toggle("in-view", entry.isIntersecting);
      }
    },
    { threshold: 0.2 },
  );
  visibility.observe(diagram);
}

const examples = Array.from(document.querySelectorAll<HTMLAnchorElement>(".features nav a"));

function markCurrentExample() {
  const current = examples.find((link) => link.hash === location.hash) ?? examples[0];
  for (const link of examples) {
    if (link === current) link.setAttribute("aria-current", "location");
    else link.removeAttribute("aria-current");
  }
}

if (examples.length) {
  markCurrentExample();
  window.addEventListener("hashchange", markCurrentExample);
}

const approval = document.querySelector<HTMLButtonElement>(".approval button");
const result = document.querySelector<HTMLOutputElement>(".approval output");

if (approval && result) {
  const label = approval.textContent;
  const showSampleApply = (applied: boolean) => {
    result.value = applied ? "Apply succeeded" : result.defaultValue;
    result.classList.toggle("succeeded", applied);
    approval.textContent = applied ? "Reset example" : label;
  };

  approval.hidden = false;
  approval.addEventListener("click", () =>
    showSampleApply(!result.classList.contains("succeeded")),
  );
  document
    .querySelector("#agents footer a")
    ?.addEventListener("click", () => showSampleApply(false));
}

const release = document.querySelector<HTMLElement>(".release");
const promote = release?.querySelector("button");
const staging = release?.querySelector(".staging");
const production = release?.querySelector(".production");
const outcome = release?.querySelector("output");

if (release && promote && staging && production && outcome) {
  const currentVersion = production.textContent;
  const label = promote.textContent;
  promote.hidden = false;
  promote.addEventListener("click", () => {
    const promoted = release.classList.toggle("promoted");
    production.textContent = promoted ? staging.textContent : currentVersion;
    outcome.value = promoted ? "Promotion succeeded" : outcome.defaultValue;
    promote.textContent = promoted ? "Reset example" : label;
  });
}
