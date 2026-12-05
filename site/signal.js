// A finite optical echo: the incoming wave crosses the glass, then resolves
// on its far side. Only the small pulse layers animate; the glass is static.
(() => {
  const scene = document.querySelector(".signal");
  if (!scene || typeof scene.animate !== "function") return;
  const replay = scene.querySelector(".signal-replay");
  const reduce = matchMedia("(prefers-reduced-motion: reduce)");
  let visible = false;
  let started = false;
  let animations = [];

  function stop() {
    for (const animation of animations) animation.cancel();
    animations = [];
  }

  function play() {
    if (!visible || document.hidden || reduce.matches) return;
    stop();
    started = true;
    const add = (element, frames, duration, delay = 0) => {
      animations.push(element.animate(frames, {duration, delay, easing: "linear"}));
    };
    const pulse = (selector, delay, duration) => {
      add(scene.querySelector(selector), [
        {strokeDashoffset: 29, opacity: 0},
        {strokeDashoffset: 16, opacity: 1, offset: .12},
        {strokeDashoffset: -80, opacity: 1, offset: .84},
        {strokeDashoffset: -104, opacity: 0}
      ], duration, delay);
    };
    pulse(".signal-entry", 0, 1660);
    pulse(".signal-thread", 1120, 1210);
    for (const [index, slice] of Array.from(scene.querySelectorAll(".signal-slice")).entries()) {
      add(slice, [{opacity: 0}, {opacity: 1, offset: .25}, {opacity: .26, offset: .57}, {opacity: 0}],
        980, 1150 + index * 135);
    }
    add(scene.querySelector(".signal-flare"), [
      {opacity: 0}, {opacity: .92, offset: .45}, {opacity: 0}
    ], 1350, 1350);
    pulse(".signal-echo", 2010, 2090);
  }

  function update() {
    replay.hidden = reduce.matches;
    if (reduce.matches) { stop(); return; }
    if (!visible || document.hidden) {
      for (const animation of animations) {
        if (animation.playState === "running") animation.pause();
      }
    } else if (!started) {
      play();
    } else {
      for (const animation of animations) {
        if (animation.playState === "paused") animation.play();
      }
    }
  }

  replay.addEventListener("click", play);
  document.querySelector(".recall-questions")?.addEventListener("click", (event) => {
    if (event.target.closest("button")) play();
  });
  document.addEventListener("visibilitychange", update);
  reduce.addEventListener("change", update);
  new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting;
    update();
  }).observe(scene);
})();
