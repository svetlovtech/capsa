(() => {
  const section = document.getElementById("meaning");
  if (!section) return;
  const map = section.querySelector(".meaning-map");
  const controls = section.querySelector(".meaning-queries");
  const buttons = Array.from(controls.querySelectorAll("button"));
  const routes = Array.from(map.querySelectorAll(".meaning-route"));
  const answers = Array.from(map.querySelectorAll("[data-answer]"));
  const light = map.querySelector(".meaning-light");
  const reduced = matchMedia("(prefers-reduced-motion: reduce)");
  let selected = section.querySelector(".is-match").dataset.route;
  let visible = false;
  let started = false;
  let animations = [];

  for (const route of routes) {
    const line = route.querySelector(".meaning-line");
    const pulse = line.cloneNode(false);
    pulse.setAttribute("class", "meaning-pulse");
    pulse.setAttribute("stroke-dasharray", ".10 1.1");
    line.after(pulse);
  }

  function stop() {
    animations.forEach(animation => animation.cancel());
    animations = [];
  }

  function play() {
    if (!visible || document.hidden || reduced.matches || !map.animate) return;
    stop();
    started = true;
    // A soft front travels across the terrain from the query to the winning neighborhood.
    const targetX = Number(light.getAttribute("cx"));
    const targetY = Number(light.getAttribute("cy"));
    const launch = "translate(" + (77 - targetX) + "px," + (252 - targetY) + "px)";
    animations.push(light.animate([
      { transform: launch + " scale(.32)", opacity: .42 },
      { transform: "translate(0,0) scale(.52)", opacity: 1, offset: .67 },
      { transform: "translate(0,0) scale(1)", opacity: 1 },
    ], { duration: 2060, easing: "cubic-bezier(.25,.05,.36,1)" }));
    for (const route of routes) {
      const match = route.dataset.route === selected;
      const duration = match ? 1780 : 1150;
      // The question fans into related neighborhoods. Only its closest route reaches a source.
      animations.push(route.querySelector(".meaning-pulse").animate([
        { strokeDashoffset: .1, opacity: 0 },
        { strokeDashoffset: -.07, opacity: match ? 1 : .77, offset: .18 },
        { strokeDashoffset: match ? -.86 : -.44, opacity: match ? 1 : .22, offset: .82 },
        { strokeDashoffset: match ? -1 : -.57, opacity: 0 },
      ], { duration, easing: "cubic-bezier(.27,.04,.34,1)" }));
      if (!match) continue;
      animations.push(route.querySelector(".meaning-line").animate([
        { strokeDasharray: "1 1", strokeDashoffset: 1 },
        { strokeDasharray: "1 1", strokeDashoffset: 0 },
      ], { duration, easing: "cubic-bezier(.27,.04,.34,1)" }));
      animations.push(route.querySelector(".meaning-ripple").animate([
        { opacity: .12, transform: "rotate(-9deg) scale(.38)" },
        { opacity: 1, transform: "rotate(-9deg) scale(.77)", offset: .35 },
        { opacity: .86, transform: "rotate(-9deg) scale(1)" },
      ], { duration: 820, delay: 1100, easing: "ease-out" }));
    }
    const answer = answers.find(item => item.dataset.answer === selected);
    animations.push(answer.animate([{opacity: .72}, {opacity: 1}], {duration: 360, delay: 1250}));
  }

  function visibility() {
    if (reduced.matches) { stop(); return; }
    if (!visible || document.hidden) {
      animations.filter(animation => animation.playState === "running").forEach(animation => animation.pause());
    } else if (!started) {
      play();
    } else {
      animations.filter(animation => animation.playState === "paused").forEach(animation => animation.play());
    }
  }

  for (const button of buttons) {
    button.addEventListener("click", () => {
      selected = button.dataset.search;
      buttons.forEach(item => item.setAttribute("aria-pressed", String(item === button)));
      answers.forEach(answer => { answer.hidden = answer.dataset.answer !== selected; });
      routes.forEach(route => route.classList.toggle("is-match", route.dataset.route === selected));
      const marker = map.querySelector(".is-match .meaning-dot").parentElement;
      const position = marker.transform.baseVal.getItem(0).matrix;
      light.setAttribute("cx", position.e);
      light.setAttribute("cy", position.f);
      stop();
      started = false;
      visibility();
    });
  }
  controls.hidden = false;
  if (!("IntersectionObserver" in window)) return;
  document.addEventListener("visibilitychange", visibility);
  reduced.addEventListener("change", visibility);
  new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting;
    visibility();
  }, {threshold: .15}).observe(map);
})();
