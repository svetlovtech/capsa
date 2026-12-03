/* capsa landing page: two progressive enhancements, no build step.
   1. Tabs for the ways to install: without this script every panel shows,
      stacked; with it, one at a time, with the keyboard moving between them.
   2. Copy buttons beside the commands and client entries. */
(function () {
  'use strict';

  /* ---------- tabs ---------- */

  const tablist = document.querySelector('[role="tablist"]');
  if (tablist) {
    const tabs = Array.from(tablist.querySelectorAll('[role="tab"]'));
    const show = (tab) => {
      for (const other of tabs) {
        const on = other === tab;
        other.setAttribute('aria-selected', on ? 'true' : 'false');
        other.tabIndex = on ? 0 : -1;
        const panel = document.getElementById(other.getAttribute('aria-controls'));
        if (panel) panel.hidden = !on;
      }
    };
    // The first tab is the one shown; the panels follow the tabs.
    show(tabs[0]);
    tablist.addEventListener('click', (e) => {
      const tab = e.target.closest('[role="tab"]');
      if (tab) show(tab);
    });
    tablist.addEventListener('keydown', (e) => {
      const i = tabs.indexOf(document.activeElement);
      if (i < 0) return;
      let next = -1;
      if (e.key === 'ArrowRight') next = (i + 1) % tabs.length;
      else if (e.key === 'ArrowLeft') next = (i - 1 + tabs.length) % tabs.length;
      else if (e.key === 'Home') next = 0;
      else if (e.key === 'End') next = tabs.length - 1;
      if (next < 0) return;
      e.preventDefault();
      tabs[next].focus();
      show(tabs[next]);
    });
  }

  /* ---------- copy buttons ---------- */

  function legacyCopy(text) {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.className = 'skip';
    document.body.append(area);
    area.select();
    let ok = false;
    try {
      ok = document.execCommand('copy');
    } catch {
      ok = false;
    }
    area.remove();
    return ok;
  }

  const textOf = (button) => {
    const id = button.getAttribute('data-copy');
    if (id) {
      const node = document.getElementById(id);
      return node ? node.textContent : '';
    }
    const code = button.parentElement && button.parentElement.querySelector('pre');
    return code ? code.textContent : '';
  };

  for (const button of document.querySelectorAll('.copy-btn')) {
    button.addEventListener('click', async () => {
      const text = textOf(button);
      let copied = false;
      if (navigator.clipboard && window.isSecureContext) {
        try {
          await navigator.clipboard.writeText(text);
          copied = true;
        } catch {
          copied = false;
        }
      }
      if (!copied && text) copied = legacyCopy(text);
      button.textContent = copied ? 'Copied' : 'Select and copy';
      button.style.minWidth = button.offsetWidth + 'px';
      clearTimeout(button._reset);
      button._reset = setTimeout(() => {
        button.style.minWidth = '';
        button.textContent = 'Copy';
      }, 1800);
    });
  }
})();
