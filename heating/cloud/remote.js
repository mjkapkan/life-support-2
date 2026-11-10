// Remote version of the heating page: the page from the controller itself,
// with its API requests answered from Firestore instead of from the router.
// The controller reads commands from its house document every few seconds
// and uploads its state, minute rows and events there (see ../cloud.go).
// Loaded after the Firebase SDK and config.js (made from project.json by
// build.sh), before the page's own script;
// it uses the page's t(), ago() and lang once that script has run.
(function () {
  'use strict';
  // Sign-in stays on the project's firebaseapp.com domain, the one Google's
  // OAuth client accepts; the popup works across the two domains.
  firebase.initializeApp(window.firebaseConfig);
  const auth = firebase.auth(), db = firebase.firestore();
  const $ = id => document.getElementById(id);
  // What the router accepts from here (remotePaths in cloud.go, and the simulator's controls).
  const ALLOWED = ['/api/mode', '/api/settings', '/api/sensor', '/api/plug', '/api/schedule', '/api/hold', '/api/rescan', '/api/location', '/api/leds', '/api/leds/test', '/api/sim'];

  document.body.classList.add('remote', 'signed-out');
  window.busyKey = 'rm_sending'; // the page's waiting note: changes go through the house's controller
  const style = document.createElement('style');
  style.textContent = `body.signed-out main > :not(#remoteCard), body.signed-out #more, #remoteCard [hidden] { display: none !important; }
    body.signed-out #status { visibility: hidden; }
    #remoteCard input { flex: 1 1 200px; width: auto; } #rmIn { gap: 6px 10px; } #rmAge.stale { color: var(--bad); font-weight: 600; }`;
  document.head.appendChild(style);
  const card = document.createElement('section');
  card.className = 'card';
  card.id = 'remoteCard';
  card.innerHTML = `<div id="rmOut">
      <h2 data-i18n="rm_signin"></h2>
      <div class="row" style="margin-top:12px"><button id="rmGoogle" class="primary" data-icon="login" data-i18n="rm_google"></button></div>
      <div class="row" style="margin-top:10px"><input id="rmEmail" type="email" autocomplete="email" placeholder="name@example.com"><button id="rmLink" data-icon="mail" data-i18n="rm_link"></button></div>
      <p class="small" id="rmMsg"></p>
    </div>
    <div id="rmIn" class="row small" hidden><span id="rmWho" class="muted"></span><select id="rmHouse" hidden style="width:auto"></select><span id="rmLocal" class="muted"></span><span class="spacer"></span><span id="rmAge" class="muted"></span><button id="rmSignOut" data-icon="logout" data-i18n="rm_out"></button></div>`;
  document.querySelector('main').prepend(card);
  const tr = (k, ...a) => (typeof t === 'function' ? t(k, ...a) : k);

  let ref = null, snap = null, me = null, lastWatch = 0, watchLang = '';
  let markReady;
  const ready = new Promise(resolve => { markReady = resolve; });
  const waiters = new Map(); // command id -> resolve(result)

  function showMsg(text) { $('rmMsg').textContent = text; }
  // A link to the page at home, at the controller's address there.
  function renderLocal() {
    let urls = [];
    try { urls = JSON.parse(snap.live).local || []; } catch (err) { /* not uploaded yet */ }
    const el = $('rmLocal'), esc = u => u.replace(/[&<>"']/g, '');
    if (!urls.length) { el.textContent = ''; return; }
    el.innerHTML = tr('rm_home') + ' ' + (urls.every(u => u.includes('//127.'))
      ? esc(urls[0]) + ' (' + tr('rm_home_pc') + ')'
      : urls.map(u => `<a href="${esc(u)}" target="_blank" rel="noopener">${esc(u.replace('http://', ''))}</a>`).join(', '));
  }
  function renderAge() {
    if (!snap || !snap.live_at) return;
    const age = Date.now() / 1000 - snap.live_at.toMillis() / 1000;
    const stale = age > 6 * 60; // the controller uploads every 5 minutes even when nobody watches
    $('rmAge').textContent = stale ? tr('rm_stale', ago(age)) : tr('rm_updated', ago(age));
    $('rmAge').classList.toggle('stale', stale);
  }
  setInterval(renderAge, 5000);

  // Sign-in: Google, or a link sent by e-mail (finished here when it is opened).
  card.addEventListener('click', async e => {
    const b = e.target.closest('button');
    if (!b) return;
    try {
      if (b.id === 'rmGoogle') {
        try {
          await auth.signInWithPopup(new firebase.auth.GoogleAuthProvider());
        } catch (err) {
          if (err.code === 'auth/popup-blocked') await auth.signInWithRedirect(new firebase.auth.GoogleAuthProvider());
          else throw err;
        }
      } else if (b.id === 'rmLink') {
        const email = $('rmEmail').value.trim();
        if (!email) return $('rmEmail').focus();
        await auth.sendSignInLinkToEmail(email, {url: location.origin + location.pathname, handleCodeInApp: true});
        try { localStorage.setItem('rmEmail', email); } catch (err) { /* private mode */ }
        showMsg(tr('rm_link_sent'));
      } else if (b.id === 'rmSignOut') {
        await auth.signOut();
        location.reload();
      }
    } catch (err) {
      showMsg(err.message);
    }
  });
  if (auth.isSignInWithEmailLink(location.href)) {
    let email = null;
    try { email = localStorage.getItem('rmEmail'); } catch (err) { /* private mode */ }
    email = email || window.prompt('E-mail');
    if (email) {
      auth.signInWithEmailLink(email, location.href)
        .then(() => history.replaceState(null, '', location.pathname))
        .catch(err => showMsg(err.message));
    }
  }

  auth.onAuthStateChanged(async user => {
    me = user;
    $('rmOut').hidden = !!user;
    $('rmIn').hidden = !user;
    if (!user) return document.body.classList.add('signed-out');
    $('rmWho').textContent = tr('rm_as', user.email);
    let docs;
    try {
      docs = (await db.collection('houses').where('owners', 'array-contains', (user.email || '').toLowerCase()).limit(10).get()).docs;
      if (!docs.length) throw new Error('no house');
    } catch (err) {
      $('rmOut').hidden = false;
      $('rmGoogle').hidden = $('rmLink').hidden = $('rmEmail').hidden = true;
      return showMsg(tr('rm_not_owner', user.email));
    }
    // Someone with more than one house picks which; the choice is remembered.
    const label = d => {
      let st = {};
      try { st = JSON.parse(d.data().live || '{}'); } catch (err) { /* not uploaded yet */ }
      return (st.location && st.location.name || (st.sim ? 'Simulation' : 'House')) + ' · ' + d.id.slice(0, 6);
    };
    let saved = null;
    try { saved = localStorage.getItem('rmHouse'); } catch (err) { /* private mode */ }
    const pick = docs.find(d => d.id === saved) || docs[0];
    $('rmHouse').innerHTML = docs.map(d => `<option value="${d.id}">${label(d).replace(/[&<>"]/g, '')}</option>`).join('');
    $('rmHouse').value = pick.id;
    $('rmHouse').hidden = docs.length < 2;
    $('rmHouse').onchange = e => {
      try { localStorage.setItem('rmHouse', e.target.value); } catch (err) { /* private mode */ }
      location.reload();
    };
    ref = pick.ref;
    document.body.classList.remove('signed-out');
    ref.onSnapshot(s => {
      snap = s.data() || {};
      const results = snap.results || {};
      for (const [id, resolve] of waiters) if (results[id]) resolve(results[id]);
      markReady();
      renderAge();
      renderLocal();
    }, err => showMsg(err.message));
  });

  // Tells the controller someone is watching: it then uploads its state
  // every 5 s, in this language, for the next 90 s.
  function watch(lang) {
    if (Date.now() - lastWatch < 30000 && lang === watchLang) return;
    lastWatch = Date.now();
    watchLang = lang;
    ref.update({watch_until: new Date(Date.now() + 90000), lang}).catch(err => console.error(err));
  }

  const reply = (status, body, type) => new Response(status === 204 ? null : body, {status, headers: {'Content-Type': type || 'text/plain'}});

  async function command(path, body, lang) {
    if (!ALLOWED.includes(path)) return reply(403, tr('rm_local'));
    const id = 'c' + Date.now().toString(36) + Math.random().toString(36).slice(2, 8);
    const done = new Promise(resolve => waiters.set(id, resolve));
    await ref.update({
      ['commands.' + id]: {path, body, by: me.email, at: firebase.firestore.FieldValue.serverTimestamp()},
      watch_until: new Date(Date.now() + 90000), lang,
    });
    const r = await Promise.race([done, new Promise(resolve => setTimeout(resolve, 30000, null))]);
    waiters.delete(id);
    if (!r) return reply(504, tr('rm_timeout'));
    return r.ok ? reply(204) : reply(400, r.error || 'error');
  }

  // Minute rows, one document per UTC day; past days do not change.
  const dayCache = new Map();
  async function dayRows(day, today) {
    const hit = dayCache.get(day);
    if (hit && (!today || Date.now() - hit.at < 60000)) return hit.rows;
    const d = await ref.collection('days').doc(day).get();
    const rows = (d.exists && d.data().rows) || [];
    dayCache.set(day, {rows, at: Date.now()});
    return rows;
  }
  async function lines(from, to) {
    const out = [];
    for (let d = Math.floor(from / 86400) * 86400; d <= to; d += 86400) {
      const day = new Date(d * 1000).toISOString().slice(0, 10);
      for (const l of await dayRows(day, d + 86400 > Date.now() / 1000)) {
        const ts = +l.slice(0, l.indexOf(','));
        if (ts >= from && ts <= to) out.push([ts, l]);
      }
    }
    return out.sort((a, b) => a[0] - b[0]);
  }
  // The same answer as the router's /api/history: averaged into at most 720 rows.
  async function history(hours) {
    const now = Date.now() / 1000, rows = await lines(now - hours * 3600, now);
    const ids = [], col = {}, per = Math.max(1, Math.ceil(rows.length / 720)), out = [];
    const parsed = rows.map(([ts, l]) => {
      const v = {};
      for (const kv of l.split(',').slice(1)) {
        const [k, x] = kv.split('=');
        if (!(k in col)) { col[k] = ids.length; ids.push(k); }
        v[k] = +x;
      }
      return [ts, v];
    });
    for (let i = 0; i < parsed.length; i += per) {
      const chunk = parsed.slice(i, i + per), sum = ids.map(() => 0), cnt = ids.map(() => 0);
      for (const [, v] of chunk) for (const k in v) { sum[col[k]] += v[k]; cnt[col[k]]++; }
      out.push([chunk[0][0], ...sum.map((s, j) => cnt[j] ? Math.round(s / cnt[j] * 100) / 100 : null)]);
    }
    return {ids, rows: out};
  }

  const realFetch = window.fetch.bind(window);
  window.fetch = async (input, init = {}) => {
    const url = typeof input === 'string' ? input : input.url;
    if (!url.startsWith('/api/') && url !== '/metrics') return realFetch(input, init);
    if (!snap) await Promise.race([ready, new Promise(resolve => setTimeout(resolve, 8000))]);
    if (!snap) return reply(503, tr('rm_wait')); // not signed in yet: the page retries every 5 s
    const u = new URL(url, location.origin), lang = u.searchParams.get('lang') || watchLang || 'en';
    if ((init.method || 'GET') !== 'GET') return command(u.pathname, init.body || '{}', lang);
    if (u.pathname === '/api/state') {
      watch(lang);
      if (!snap || !snap.live) return reply(503, tr('rm_wait'));
      return reply(200, snap.live, 'application/json');
    }
    if (u.pathname === '/api/history') return reply(200, JSON.stringify(await history(+u.searchParams.get('hours') || 24)), 'application/json');
    if (u.pathname === '/api/export') {
      const to = +u.searchParams.get('to') || Date.now() / 1000, from = +u.searchParams.get('from') || to - 86400;
      return reply(200, '# unix_time,id=value,... one line per minute; pump:* are 1/0\n' + (await lines(from, to)).map(r => r[1]).join('\n') + '\n', 'text/csv');
    }
    return reply(404, tr('rm_local'));
  };

  // The CSV link opens what Firestore holds; the metrics link is local only.
  document.addEventListener('click', async e => {
    const a = e.target.closest && e.target.closest('a[href]');
    if (!a || !a.getAttribute('href').startsWith('/')) return;
    e.preventDefault();
    const r = await window.fetch(a.getAttribute('href'));
    window.open(URL.createObjectURL(new Blob([await r.text()], {type: 'text/plain'})), '_blank');
  });

  // Older events, a day at a time, under the page's recent ones.
  document.addEventListener('DOMContentLoaded', () => {
    const list = $('events');
    if (!list) return;
    const box = document.createElement('div');
    box.innerHTML = `<div class="row" style="margin-top:12px"><h2 style="font-size:15px" data-i18n="rm_logs"></h2><span class="spacer"></span>
      <input type="date" id="rmDay" style="width:auto"></div><ul class="events" id="rmEvents"></ul>`;
    list.parentNode.insertBefore(box, list.nextSibling);
    box.querySelector('h2').textContent = tr('rm_logs');
    $('rmDay').addEventListener('change', async e => {
      await ready;
      const d = await ref.collection('logs').doc(e.target.value).get();
      const evs = ((d.exists && d.data().events) || []).map(s => JSON.parse(s)).sort((a, b) => b.t - a.t);
      const when = ts => new Date(ts * 1000).toLocaleTimeString(undefined, {hour: '2-digit', minute: '2-digit'});
      const esc = s => String(s).replace(/[&<>"']/g, c => ({'&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'}[c]));
      $('rmEvents').innerHTML = evs.map(ev => `<li><time>${when(ev.t)}</time><span>${esc(ev[lang] || ev.en)}</span></li>`).join('')
        || `<li class="muted">${esc(tr('rm_no_events'))}</li>`;
    });
  });
})();
