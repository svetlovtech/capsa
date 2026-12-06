// The inputs select complete examples in CSS. Motion only illustrates how a note changes hands.
(() => {
  const demo = document.querySelector(".memory-demo");
  if (!demo || !("IntersectionObserver" in window)) return;
  const reduced = matchMedia("(prefers-reduced-motion: reduce)");
  let inView = false;
  function update() {
    if (reduced.matches) {
      demo.removeAttribute("data-playing");
      return;
    }
    const active = inView && !document.hidden;
    demo.toggleAttribute("data-paused", !active);
    if (active) demo.setAttribute("data-playing", "");
  }
  new IntersectionObserver(([entry]) => {
    inView = entry.intersectionRatio >= .15;
    update();
  }, {threshold: .15}).observe(demo);
  document.addEventListener("visibilitychange", update);
  reduced.addEventListener("change", update);
})();
