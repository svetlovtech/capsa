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
