// Progressive enhancement: the pages work without this script.

// Docs: collapse the navigation behind a button on narrow screens.
const docsNav = document.getElementById('docs-nav');
if (docsNav) {
  const menu = document.createElement('button');
  menu.type = 'button';
  menu.className = 'button menu';
  menu.textContent = 'Docs menu';
  menu.setAttribute('aria-expanded', 'false');
  menu.addEventListener('click', () => {
    menu.setAttribute('aria-expanded', String(menu.getAttribute('aria-expanded') !== 'true'));
  });
  docsNav.prepend(menu);
}

// Opens the accordion that a link points at.
function openTarget() {
  const target = location.hash && document.getElementById(location.hash.slice(1));
  if (target instanceof HTMLDetailsElement) target.open = true;
}
addEventListener('hashchange', openTarget);
openTarget();

// Adds a copy button to every code block.
if (navigator.clipboard) {
  for (const block of document.querySelectorAll('.code')) {
    const code = block.querySelector('code');
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'copy';
    button.textContent = 'Copy';
    button.setAttribute('aria-label', `Copy ${block.dataset.label}`);
    button.setAttribute('aria-live', 'polite');

    let timer;
    button.addEventListener('click', async () => {
      clearTimeout(timer);
      try {
        await navigator.clipboard.writeText(code.textContent);
        button.textContent = 'Copied';
      } catch {
        // Clipboard access denied: select the text so it can be copied by hand.
        getSelection().selectAllChildren(code);
        button.textContent = 'Selected';
      }
      button.removeAttribute('aria-label');
      timer = setTimeout(() => {
        button.textContent = 'Copy';
        button.setAttribute('aria-label', `Copy ${block.dataset.label}`);
      }, 2000);
    });

    block.classList.add('has-copy');
    block.append(button);
  }
}
