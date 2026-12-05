// The selection is a local demonstration using the three guide notes in example/.
// The full product's ranking is measured separately in the benchmark below.
const motion = matchMedia("(prefers-reduced-motion: no-preference)");
const stage = document.querySelector(".archive-stage");
const reader = document.getElementById("sample-files");
const controls = document.querySelector(".sample-controls");

if (stage && reader && controls) {
  const buttons = Array.from(controls.querySelectorAll("[data-query]"));
  const files = Array.from(reader.querySelectorAll(".file"));
  const close = controls.querySelector(".reset-sample");
  const announcement = document.querySelector("[data-sample-status]");
  let frame;
  let done;
  let lastButton;

  function stop() {
    cancelAnimationFrame(frame);
    clearTimeout(done);
  }

  function lookup(button) {
    stop();
    const term = button.dataset.query;
    const file = document.getElementById(button.getAttribute("aria-controls"));
    if (!file) return;
    lastButton = button;
    for (const other of buttons) other.setAttribute("aria-pressed", String(other === button));
    for (const panel of files) panel.hidden = panel !== file;
    close.hidden = false;
    reader.hidden = false;
    announcement.textContent = "";
    function finish() {
      stage.dataset.scene = "read";
      announcement.textContent = `${term} ${file.querySelector(".file-excerpt p").textContent}`;
    }
    if (!motion.matches) {
      finish();
      return;
    }
    stage.dataset.scene = "resetting";
    // Two frames separate successive runs of the same query's CSS sequence.
    frame = requestAnimationFrame(() => {
      frame = requestAnimationFrame(() => {
        stage.dataset.scene = "fetching";
        done = setTimeout(finish, 1550);
      });
    });
  }

  function reset() {
    stop();
    reader.hidden = true;
    close.hidden = true;
    for (const button of buttons) button.setAttribute("aria-pressed", "false");
    stage.dataset.scene = "idle";
    announcement.textContent = "Archive closed.";
    if (lastButton) lastButton.focus({ preventScroll: true });
  }

  buttons.forEach((button) => button.addEventListener("click", () => lookup(button)));
  close.addEventListener("click", reset);
  controls.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && !reader.hidden) reset();
  });
  motion.addEventListener("change", () => {
    if (!motion.matches && !reader.hidden && lastButton) lookup(lastButton);
  });
  reader.hidden = true;
  controls.hidden = false;
  document.documentElement.classList.add("enhanced");
}

// A pointer moves both halves of the same photographed object in register.
if (stage && typeof stage.animate === "function") {
  const fine = matchMedia("(hover: hover) and (pointer: fine)");
  const pictures = Array.from(stage.querySelectorAll(".case-picture"));
  let tilts = [];
  function tilt(x, y) {
    const from = getComputedStyle(pictures[0]).transform;
    tilts.forEach((animation) => animation.cancel());
    tilts = pictures.map((picture) =>
      picture.animate(
        [{ transform: from }, { transform: `perspective(1000px) rotateX(${x}deg) rotateY(${y}deg)` }],
        { duration: 250, easing: "ease-out", fill: "forwards" },
      ),
    );
  }
  stage.addEventListener("pointermove", (event) => {
    if (!motion.matches || !fine.matches || stage.dataset.scene !== "idle") return;
    const rect = stage.getBoundingClientRect();
    tilt(
      (0.5 - (event.clientY - rect.top) / rect.height) * 8,
      ((event.clientX - rect.left) / rect.width - 0.5) * 12,
    );
  });
  stage.addEventListener("pointerleave", () => {
    if (tilts.length && motion.matches) tilt(0, 0);
  });
  motion.addEventListener("change", () => tilts.forEach((animation) => animation.cancel()));
}

const copy = document.querySelector("[data-copy]");
if (copy && navigator.clipboard?.writeText) {
  const label = copy.textContent;
  let reset;
  copy.hidden = false;
  copy.addEventListener("click", async () => {
    clearTimeout(reset);
    const code = document.getElementById(copy.dataset.copy);
    try {
      await navigator.clipboard.writeText(code.textContent);
      copy.textContent = "Copied";
    } catch {
      const range = document.createRange();
      range.selectNodeContents(code);
      const selection = window.getSelection();
      selection.removeAllRanges();
      selection.addRange(range);
      copy.textContent = "Selected for copying";
    }
    reset = setTimeout(() => {
      copy.textContent = label;
    }, 2400);
  });
}

const chart = document.querySelector(".chart");
if (chart && "IntersectionObserver" in window && motion.matches) {
  const observer = new IntersectionObserver(
    (entries) => {
      if (entries.some((entry) => entry.isIntersecting)) {
        chart.classList.add("arrived");
        observer.disconnect();
      }
    },
    { threshold: 0.3 },
  );
  observer.observe(chart);
}
