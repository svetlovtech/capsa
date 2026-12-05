// The document keeps its native scroll. Only crossing a chapter changes the art.
(() => {
  const story = document.querySelector(".story");
  if (!story || !("ResizeObserver" in window) || !("IntersectionObserver" in window)) return;
  const hero = story.querySelector(".hero");
  const caption = story.querySelector(".story-caption-text");
  const staticCaption = caption.textContent;
  const cue = story.querySelector(".story-scroll");
  const proof = story.querySelector(".field-proof");
  const headlines = Array.from(story.querySelectorAll("[data-headline]"));
  const description = story.querySelector(".story-description");
  const descriptions = [
    description.textContent,
    "You can forget the exact words. Ask about the front of the guide and your assistant can still find the cover notes.",
    "The green cover with the mountain photograph. Open the saved decision and see exactly what you chose."
  ];
  const reduce = matchMedia("(prefers-reduced-motion: reduce)");
  const lines = [
    "“What goes on the front of our guide?”",
    "Vector search finds nearby ideas.",
    "Follow a link to the original note."
  ];
  let visible = false;

  function setPhase(phase) {
    cue.hidden = !story.hasAttribute("data-scroll") || phase === 2;
    if (story.dataset.phase === String(phase)) return;
    story.dataset.phase = phase;
    // Keep the product introduction on short screens and for reduced motion.
    const pitchPhase = story.hasAttribute("data-scroll") ? phase : 0;
    headlines.forEach((heading, index) => { heading.hidden = index !== pitchPhase; });
    description.textContent = descriptions[pitchPhase];
    caption.textContent = story.hasAttribute("data-scroll") ? lines[phase] : staticCaption;
    proof.hidden = phase !== 2;
  }
  function scrollPhase() {
    if (!visible || !story.hasAttribute("data-scroll")) return;
    const travel = story.offsetHeight - hero.offsetHeight;
    const progress = -story.getBoundingClientRect().top / Math.max(1, travel);
    setPhase(progress < .24 ? 0 : progress < .68 ? 1 : 2);
  }
  function layout() {
    const canPin = !reduce.matches && hero.offsetHeight + 12 <= window.innerHeight;
    if (story.hasAttribute("data-scroll") !== canPin) delete story.dataset.phase;
    story.toggleAttribute("data-scroll", canPin);
    if (canPin) {
      if (!visible && !story.hasAttribute("data-phase")) setPhase(0);
      scrollPhase();
      if (visible && !document.hidden) story.dataset.motion = "on";
    } else {
      delete story.dataset.motion;
      setPhase(2);
    }
  }
  function visibility() {
    const active = visible && !document.hidden;
    story.toggleAttribute("data-paused", !active);
    if (active) {
      scrollPhase();
      if (story.hasAttribute("data-scroll")) story.dataset.motion = "on";
    }
  }
  window.addEventListener("scroll", scrollPhase, {passive: true});
  new ResizeObserver(layout).observe(hero);
  window.addEventListener("resize", layout);
  reduce.addEventListener("change", layout);
  document.addEventListener("visibilitychange", visibility);
  new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting;
    visibility();
  }).observe(hero);
  layout();
})();
