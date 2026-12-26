// Progressive enhancement: adds a copy button to every code block.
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
