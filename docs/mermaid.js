// Draws the book's ```mermaid blocks. If the CDN can't be reached they stay as code.
const blocks = document.querySelectorAll('code.language-mermaid');
if (blocks.length) {
  import('https://cdn.jsdelivr.net/npm/mermaid@11.17.2/dist/mermaid.esm.min.mjs').then(({ default: mermaid }) => {
    blocks.forEach(code => {
      const div = document.createElement('div');
      div.className = 'mermaid';
      div.textContent = code.textContent;
      code.closest('pre').replaceWith(div);
    });
    const dark = /\b(navy|coal|ayu)\b/.test(document.documentElement.className);
    mermaid.initialize({ startOnLoad: false, theme: dark ? 'dark' : 'default' });
    return mermaid.run();
  }).catch(console.error);
}
