// Both routes are ordinary ordered lists. The controls add route selection,
// a visible trace and a single, replayable journey through the list.
(() => {
  const section = document.querySelector(".flow-section");
  if (!section) return;

  const panels = [...section.querySelectorAll(".flow-panel")];
  const picker = section.querySelector(".flow-switch");
  const scenarios = [...picker.querySelectorAll("button")];
  const methods = [...section.querySelectorAll("[data-flow-mode]")];
  const reducedMotion = matchMedia("(prefers-reduced-motion: reduce)");
  let activePanel = panels[0];
  let method = "words";
  let timer;
  let observer;

  // An output is a status region: a change of its text is announced. A replay
  // changes it stop after stop and stays silent; a detail a visitor asks for
  // by hand is announced, so the output is live whenever no replay runs.
  function live(panel, on) {
    panel.querySelector("output").setAttribute("aria-live", on ? "polite" : "off");
  }

  function stop() {
    clearTimeout(timer);
    section.querySelectorAll(".is-moving").forEach(node => node.classList.remove("is-moving"));
    panels.forEach(panel => live(panel, true));
  }

  function stops(panel) {
    return [...panel.querySelectorAll(".flow-stop:not([hidden])")];
  }

  function inspect(stage) {
    const panel = stage.closest(".flow-panel");
    stops(panel).forEach(node => {
      node.classList.toggle("is-current", node === stage);
      node.querySelector("button").setAttribute("aria-pressed", String(node === stage));
    });
    panel.querySelector("output").textContent =
      (method === "meaning" && stage.dataset.vectorDetail) || stage.dataset.detail;
  }

  function replay(panel) {
    stop();
    live(panel, false);
    const route = stops(panel);
    let index = 0;
    function visit() {
      route.forEach(node => node.classList.remove("is-moving"));
      const stage = route[index];
      inspect(stage);
      if (index < route.length - 1 && !reducedMotion.matches) {
        stage.classList.add("is-moving");
        index++;
        timer = setTimeout(visit, 760);
      } else {
        live(panel, true);
      }
    }
    visit();
  }

  function choose(panel, animate) {
    stop();
    activePanel = panel;
    panels.forEach(item => { item.hidden = item !== panel; });
    scenarios.forEach(button => {
      button.setAttribute("aria-pressed", String(button.getAttribute("aria-controls") === panel.id));
    });
    if (animate) replay(panel);
    else {
      live(panel, false);
      inspect(stops(panel)[0]);
      live(panel, true);
    }
  }

  function pickMethod(value) {
    method = value;
    const panel = panels[0];
    panel.dataset.mode = value;
    panel.querySelector("[data-flow-optional]").hidden = value !== "meaning";
    panel.querySelectorAll("[data-facet]").forEach(item => { item.hidden = item.dataset.facet !== value; });
    methods.forEach(button => button.setAttribute("aria-pressed", String(button.dataset.flowMode === value)));
    replay(panel);
  }

  for (const panel of panels) {
    const play = panel.querySelector(".flow-play");
    play.hidden = reducedMotion.matches;
    play.addEventListener("click", () => { observer?.disconnect(); replay(panel); });
    for (const stage of panel.querySelectorAll(".flow-stop")) {
      const button = document.createElement("button");
      button.type = "button";
      button.className = "flow-inspect";
      button.setAttribute("aria-label", "Inspect " + stage.querySelector("strong").textContent.toLowerCase());
      button.setAttribute("aria-pressed", "false");
      button.addEventListener("click", () => {
        observer?.disconnect();
        stop();
        inspect(stage);
      });
      stage.append(button);
    }
  }

  picker.hidden = false;
  section.querySelector(".flow-mode").hidden = false;
  section.dataset.ready = "";
  scenarios.forEach(button => button.addEventListener("click", () => {
    observer?.disconnect();
    choose(document.getElementById(button.getAttribute("aria-controls")), true);
  }));
  methods.forEach(button => button.addEventListener("click", () => {
    observer?.disconnect();
    pickMethod(button.dataset.flowMode);
  }));

  function routeFromHash() {
    const target = panels.find(panel => "#" + panel.id === location.hash);
    if (target) choose(target, false);
  }
  choose(activePanel, false);
  routeFromHash();
  window.addEventListener("hashchange", routeFromHash);
  reducedMotion.addEventListener("change", () => {
    stop();
    panels.forEach(panel => { panel.querySelector(".flow-play").hidden = reducedMotion.matches; });
  });

  if (!reducedMotion.matches && "IntersectionObserver" in window) {
    observer = new IntersectionObserver(entries => {
      if (entries.some(entry => entry.isIntersecting)) {
        observer.disconnect();
        replay(activePanel);
      }
    }, { threshold: .35 });
    observer.observe(section);
  }
})();
