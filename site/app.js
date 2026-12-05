const motion = matchMedia("(prefers-reduced-motion: no-preference)");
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
