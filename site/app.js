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

document.querySelectorAll("[data-copy]").forEach((copy) => {
  if (!navigator.clipboard?.writeText) return;
  const label = copy.textContent;
  let reset;
  copy.hidden = false;
  copy.addEventListener("click", async () => {
    clearTimeout(reset);
    const source = document.getElementById(copy.dataset.copy);
    const guide = source.querySelector("a");
    const address = guide && !source.textContent.includes(guide.href) ? "\n" + guide.href : "";
    try {
      await navigator.clipboard.writeText(source.textContent + address);
      copy.textContent = "Copied";
    } catch {
      const range = document.createRange();
      if (address) source.append(document.createTextNode(address));
      range.selectNodeContents(source);
      const selection = window.getSelection();
      selection.removeAllRanges();
      selection.addRange(range);
      copy.textContent = "Selected for copying";
    }
    reset = setTimeout(() => {
      copy.textContent = label;
    }, 2400);
  });
});


const menu = document.querySelector('.menu')
const navigation = document.querySelector('#nav')
menu.hidden = false
function expand(open) {
  menu.setAttribute('aria-expanded', String(open))
  navigation.classList.toggle('expanded', open)
}
menu.addEventListener('click', () => expand(menu.getAttribute('aria-expanded') !== 'true'))
document.addEventListener('keydown', event => {
  if (event.key === 'Escape' && menu.getAttribute('aria-expanded') === 'true') {
    expand(false)
    menu.focus()
  }
})
document.addEventListener('click', event => {
  if (!menu.contains(event.target)) expand(false)
})
document.querySelectorAll('[data-note]').forEach(link => {
  link.addEventListener('click', () => {
    document.getElementById(link.dataset.note).checked = true
  })
})
