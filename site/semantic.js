(() => {
  const section = document.getElementById("meaning");
  if (!section) return;

  const map = section.querySelector(".meaning-map");
  const controls = section.querySelector(".meaning-queries");
  const buttons = [...controls.querySelectorAll("button")];
  const routes = [...map.querySelectorAll("[data-route]")];
  const answers = [...map.querySelectorAll("[data-answer]")];
  const light = map.querySelector(".meaning-light");
  const branch = map.querySelector(".meaning-branch");
  const reduced = matchMedia("(prefers-reduced-motion: reduce)");
  let route = map.querySelector(".is-match");
  let visible = false;
  let started = false;
  let animations = [];

  // The bright trace is separate from the permanent line so the diagram still
  // reads at rest and with motion disabled.
  function addTrace(path, color) {
    const trace = path.cloneNode(false);
    trace.setAttribute("class", "meaning-pulse");
    trace.setAttribute("stroke", color);
    trace.setAttribute("stroke-dasharray", ".13 1.2");
    path.after(trace);
  }
  routes.forEach(item => addTrace(item.querySelector(".meaning-line"), "#fff0c8"));
  addTrace(branch, "#ccffdf");

  function stop() {
    animations.forEach(animation => animation.cancel());
    animations = [];
  }

  function animate(element, frames, duration, delay = 0) {
    animations.push(element.animate(frames, {
      duration, delay, fill: "backwards", easing: "cubic-bezier(.32,.02,.25,1)",
    }));
  }

  function draw(path, duration, delay) {
    animate(path, [
      { strokeDasharray: "1 1", strokeDashoffset: 1 },
      { strokeDasharray: "1 1", strokeDashoffset: 0 },
    ], duration, delay);
    animate(path.nextElementSibling, [
      { strokeDashoffset: .13, opacity: 0 },
      { strokeDashoffset: 0, opacity: 1, offset: .12 },
      { strokeDashoffset: -.82, opacity: 1, offset: .88 },
      { strokeDashoffset: -1, opacity: 0 },
    ], duration, delay);
  }

  function play() {
    started = true;
    // Sweep the archive, briefly show the shortlist, then carry one passage
    // to its source and follow the source's link to the qualifying detail.
    const fieldX = Number(route.dataset.fieldX);
    animate(light, [
      { transform: `translate(${-fieldX}px, 30px) scale(1.6, 1)`, opacity: .4 },
      { transform: "translate(-30px, 4px) scale(1.15, 1)", opacity: 1, offset: .65 },
      { transform: "translate(0, 0)", opacity: 1 },
    ], 780);
    animate(route.querySelector(".meaning-rejected"), [
      { opacity: .05 }, { opacity: .95, offset: .47 }, { opacity: .58 },
    ], 800, 230);
    draw(route.querySelector(".meaning-line"), 870, 370);
    animate(map.querySelector(".meaning-extracted"), [
      { opacity: .3 }, { opacity: 1 },
    ], 320, 930);
    draw(branch, 650, 1120);
    animate(map.querySelector(".meaning-neighbor"), [
      { opacity: .2 }, { opacity: 1 },
    ], 340, 1510);
  }

  function syncMotion() {
    if (reduced.matches) { stop(); return; }
    if (!visible || document.hidden) {
      animations.filter(animation => animation.playState === "running")
        .forEach(animation => animation.pause());
    } else if (!started && map.animate) {
      play();
    } else {
      animations.filter(animation => animation.playState === "paused")
        .forEach(animation => animation.play());
    }
  }

  buttons.forEach(button => button.addEventListener("click", () => {
    stop();
    started = false;
    const selected = button.dataset.search;
    buttons.forEach(item => item.setAttribute("aria-pressed", String(item === button)));
    answers.forEach(item => { item.hidden = item.dataset.answer !== selected; });
    routes.forEach(item => item.classList.toggle("is-match", item.dataset.route === selected));
    route = routes.find(item => item.dataset.route === selected);
    light.setAttribute("cx", route.dataset.fieldX);
    light.setAttribute("cy", route.dataset.fieldY);
    syncMotion();
  }));
  controls.hidden = false;

  if (!("IntersectionObserver" in window)) return;
  reduced.addEventListener("change", syncMotion);
  document.addEventListener("visibilitychange", syncMotion);
  new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting;
    syncMotion();
  }, { threshold: .1 }).observe(map);
})();
