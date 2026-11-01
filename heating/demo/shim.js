// Test version of the heating page: starts the controller and its simulator
// in the browser (heating.wasm) and answers the page's API requests from it
// instead of from the router. Loaded before the page's own script.
(function () {
  let markReady;
  const ready = new Promise(resolve => { markReady = resolve; });
  window.heatingReady = () => markReady(); // called by the Go program once it serves

  const go = new Go();
  const bytes = () => fetch('heating.wasm').then(r => r.arrayBuffer()).then(b => WebAssembly.instantiate(b, go.importObject));
  const load = WebAssembly.instantiateStreaming
    ? WebAssembly.instantiateStreaming(fetch('heating.wasm'), go.importObject).catch(bytes)
    : bytes();
  load.then(r => go.run(r.instance)).catch(err => {
    const s = document.getElementById('status');
    if (s) s.textContent = 'simulator failed to start: ' + err;
  });

  const local = url => url.startsWith('/api/') || url === '/metrics';
  const realFetch = window.fetch.bind(window);
  window.fetch = async (input, init = {}) => {
    const url = typeof input === 'string' ? input : input.url;
    if (!local(url)) return realFetch(input, init);
    await ready;
    const r = await window.heatingFetch(init.method || 'GET', url, init.body || '');
    return new Response(r.status === 204 ? null : r.body, {status: r.status, headers: {'Content-Type': r.type || 'text/plain'}});
  };

  // The export and metrics links show what the simulator returns.
  document.addEventListener('click', async e => {
    const a = e.target.closest && e.target.closest('a[href]');
    if (!a || !local(a.getAttribute('href'))) return;
    e.preventDefault();
    const r = await window.fetch(a.getAttribute('href'));
    window.open(URL.createObjectURL(new Blob([await r.text()], {type: 'text/plain'})), '_blank');
  });

  document.addEventListener('DOMContentLoaded', () => {
    const style = document.createElement('style');
    style.textContent = '.demo{background:var(--card);border:1px solid var(--accent);border-radius:12px;padding:12px 16px;font-size:14px}';
    document.head.appendChild(style);
    const note = document.createElement('div');
    note.className = 'demo';
    note.innerHTML = '<b>Test version.</b> The stove, sensors and plugs are simulated in your browser and time runs faster. ' +
      'Nothing here controls real equipment; reloading the page starts over.';
    document.querySelector('main').prepend(note);
    const s = document.getElementById('status');
    if (s) s.textContent = 'starting simulator…';
  });
})();
