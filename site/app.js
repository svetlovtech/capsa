const motion = matchMedia("(prefers-reduced-motion: no-preference)");
const launchGalaxy = document.querySelector(".launch-galaxy");
const galaxyDialog = document.querySelector("#galaxy-dialog");
if (launchGalaxy && typeof galaxyDialog?.showModal === "function") {
  const closeGalaxy = galaxyDialog.querySelector(".close-galaxy");
  let game;
  function leaveGalaxy() {
    // Destroy the game document, including its animation callbacks and canvas.
    game?.remove();
    game = null;
    if (galaxyDialog.open) galaxyDialog.close();
  }
  launchGalaxy.setAttribute("aria-haspopup", "dialog");
  launchGalaxy.addEventListener("click", (event) => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    if (game) return;
    const frame = document.createElement("iframe");
    game = frame;
    frame.title = "Interactive map of the hiking guide notes";
    frame.addEventListener("load", () => {
      // Keyboard events inside a frame do not bubble to its parent dialog.
      if (game !== frame) return;
      const content = frame.contentDocument;
      if (!content) return;
      content.querySelector(".standalone-return")?.setAttribute("hidden", "");
      content.addEventListener("keydown", (key) => {
        if (key.key === "Escape" && !key.defaultPrevented) {
          key.preventDefault();
          leaveGalaxy();
        }
      });
    }, { once: true });
    frame.src = launchGalaxy.href;
    galaxyDialog.append(frame);
    galaxyDialog.showModal();
    closeGalaxy.focus();
  });
  closeGalaxy.addEventListener("click", leaveGalaxy);
  galaxyDialog.addEventListener("cancel", (event) => {
    event.preventDefault();
    leaveGalaxy();
  });
  galaxyDialog.addEventListener("close", () => {
    if (!galaxyDialog.open && !document.hidden) launchGalaxy.focus({ preventScroll: true });
  });
  window.addEventListener("pagehide", leaveGalaxy);
}
const questions = document.querySelector(".recall-questions");
const replies = Array.from(document.querySelectorAll(".recall-answer article"));
if (questions && replies.length) {
  const choices = Array.from(questions.querySelectorAll("button"));
  function recall(choice, animate) {
    const id = choice.getAttribute("aria-controls");
    for (const button of choices) button.setAttribute("aria-pressed", String(button === choice));
    for (const answer of replies) {
      answer.hidden = answer.id !== id;
      answer.getAnimations().forEach((animation) => animation.cancel());
      if (!answer.hidden && animate && motion.matches) {
        answer.animate(
          [
            { opacity: 0.35, transform: "translateX(-8px)" },
            { opacity: 1, transform: "none" },
          ],
          { duration: 300, easing: "cubic-bezier(.2,.7,.3,1)" },
        );
      }
    }
  }
  choices.forEach((choice) => choice.addEventListener("click", () => recall(choice, true)));
  recall(choices[0], false);
  questions.hidden = false;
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
