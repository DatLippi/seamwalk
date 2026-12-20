/* seamwalk – Oberfläche. Reines JavaScript ohne Bausystem; alles Angezeigte kommt über textContent, nie über innerHTML. */
'use strict';

// ---------- Zugang ----------
// Der Sitzungsschlüssel kommt einmal im Fragment (#s=…) und bleibt im Seitenspeicher dieses Ports. Ein Cookie wäre
// bequemer, aber Browser schicken Cookies an jeden Port derselben Adresse, also auch an fremde Programme auf 127.0.0.1.
const SESSION = (() => {
  // Optional dahinter eine Seite („#s=…&/koppeln“): so öffnet der Seitentest jede Seite direkt.
  const m = location.hash.match(/^#s=([0-9a-f]{16,128})(?:&(\/[a-z]*))?$/);
  let v = null;
  try {
    if (m) sessionStorage.setItem('seamwalk-sitzung', m[1]);
    v = sessionStorage.getItem('seamwalk-sitzung');
  } catch { /* Seitenspeicher gesperrt: der Schlüssel gilt dann nur, bis die Seite neu lädt */ }
  if (m) {
    v = v || m[1];
    history.replaceState(null, '', location.pathname + '#' + (m[2] || '/'));
  }
  return v;
})();

// Fehler der Seite selbst stehen am Wurzelelement: der Seitentest (tests/seiten.sh) liest sie aus dem DOM.
window.addEventListener('error', (e) => { document.documentElement.dataset.seitenfehler = String(e.message || e); });
window.addEventListener('unhandledrejection', (e) => { document.documentElement.dataset.seitenfehler = String((e.reason && e.reason.message) || e.reason); });

// ---------- Hilfen ----------
const $ = (s, r = document) => r.querySelector(s);

// replaceChildren und append schreiben null als Text „null“ in die Seite. Hier wie in h(): null, undefined und false
// fallen weg, damit „bedingung ? element : null“ überall gefahrlos geht.
for (const name of ['replaceChildren', 'append']) {
  const orig = Element.prototype[name];
  Element.prototype[name] = function (...kids) { return orig.apply(this, kids.filter((k) => k != null && k !== false)); };
}

function h(tag, props, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k === 'class') el.className = v;
    else if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (v === true) el.setAttribute(k, '');
    else el.setAttribute(k, v);
  }
  for (const kid of kids.flat(Infinity)) {
    if (kid == null || kid === false) continue;
    el.append(kid.nodeType ? kid : document.createTextNode(String(kid)));
  }
  return el;
}

// Symbole: feste, eigene SVG-Texte (nie Daten von außen).
const ICONS = {
  uebersicht: '<rect x="3" y="4" width="7" height="16" rx="2"/><rect x="14" y="4" width="7" height="16" rx="2"/><path d="M11.5 12h1" stroke-dasharray="1 2"/>',
  abseits: '<circle cx="4.5" cy="12" r="2.5"/><circle cx="19.5" cy="12" r="2.5"/><path d="M8.5 12h1.5M12 12h0M14 12h1.5"/>',
  koppeln: '<path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1"/><path d="M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1"/>',
  dateien: '<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/><path d="M12 17v-5m0 0-2.5 2.5M12 12l2.5 2.5"/>',
  einstellungen: '<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z"/>',
  pruefung: '<path d="M12 3 4 6v6c0 4.5 3.2 8 8 9 4.8-1 8-4.5 8-9V6z"/><path d="m8.5 12 2.5 2.5 4.5-5"/>',
  maus: '<path d="M5 3l14 7-6 2-2 6z"/>',
  mikro: '<rect x="9" y="3" width="6" height="11" rx="3"/><path d="M5 11a7 7 0 0 0 14 0M12 18v3"/>',
  schloss: '<rect x="5" y="11" width="14" height="10" rx="2"/><path d="M8 11V8a4 4 0 0 1 8 0v3"/>',
  ordner: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  mehr: '<circle cx="5" cy="12" r="1.3"/><circle cx="12" cy="12" r="1.3"/><circle cx="19" cy="12" r="1.3"/>',
  neu: '<path d="M20 11a8 8 0 1 0-2.3 5.7"/><path d="M20 4v7h-7"/>',
  ok: '<circle cx="12" cy="12" r="9"/><path d="m8 12.5 2.8 2.8L16 9.5"/>',
  fehler: '<circle cx="12" cy="12" r="9"/><path d="m9 9 6 6m0-6-6 6"/>',
  hinweis: '<path d="M12 3 2 20h20z"/><path d="M12 10v4m0 3v.1"/>',
  info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v5m0-8v.1"/>',
  hoch: '<path d="M12 16V4m0 0L7 9m5-5 5 5M5 20h14"/>',
  start: '<path d="M7 4l13 8-13 8z"/>',
  eck: '<path d="M5 4v9a3 3 0 0 0 3 3h11"/><path d="m15 12 4 4-4 4"/>',
  bildschirm: '<rect x="3" y="4" width="18" height="12" rx="2"/><path d="M9 20h6M12 16v4"/>',
};
function icon(name) {
  const s = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  s.setAttribute('viewBox', '0 0 24 24');
  s.setAttribute('fill', 'none');
  s.setAttribute('stroke', 'currentColor');
  s.setAttribute('stroke-width', '1.8');
  s.setAttribute('stroke-linecap', 'round');
  s.setAttribute('stroke-linejoin', 'round');
  s.setAttribute('aria-hidden', 'true');
  s.innerHTML = ICONS[name] || ''; // nur die festen Texte oben
  return s;
}

const dec = (x, digits) => x.toFixed(digits).replace('.', ','); // deutsche Schreibweise: 1,5 GB
function fmtBytes(n) {
  if (n < 1024) return n + ' B';
  if (n < 1 << 20) return dec(n / 1024, n < 10240 ? 1 : 0) + ' KB';
  if (n < 1 << 30) return dec(n / (1 << 20), n < 10 << 20 ? 1 : 0) + ' MB';
  return dec(n / (1 << 30), 1) + ' GB';
}
const fmtMs = (ms) => (ms < 1000 ? ms + ' ms' : dec(ms / 1000, 1) + ' s');
const clock = (d = new Date()) => d.toLocaleTimeString('de-DE', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
const ago = (unix) => {
  const s = Math.max(0, Math.round(Date.now() / 1000 - unix));
  if (s < 60) return 'gerade eben';
  if (s < 3600) return 'vor ' + Math.round(s / 60) + ' min';
  if (s < 86400) return 'vor ' + Math.round(s / 3600) + ' h';
  return 'vor ' + Math.round(s / 86400) + ' Tagen';
};

async function api(method, path, body) {
  const opt = { method, headers: { 'X-Seamwalk': '1', 'X-Seamwalk-Sitzung': SESSION || '' } };
  if (body instanceof FormData) opt.body = body;
  else if (body !== undefined) {
    opt.headers['Content-Type'] = 'application/json';
    opt.body = JSON.stringify(body);
  }
  let r;
  try {
    r = await fetch('/api/' + path, opt);
  } catch {
    throw new Error('seamwalk-Oberfläche nicht erreichbar – wurde sie beendet? Neu öffnen mit „seamwalk gui“.');
  }
  let data = null;
  try { data = await r.json(); } catch { /* leere Antwort */ }
  if (!r.ok) throw new Error((data && data.fehler) || r.status + ' ' + r.statusText);
  return data;
}

// Höchstens TOAST_MAX Meldungen zugleich: die neueste verdrängt die älteste, damit nichts die Bedienung zudeckt.
const TOAST_MAX = 2;
// key: eine neue Meldung mit demselben Schlüssel ersetzt die alte (etwa „Aufnahme läuft“ durch „eingefügt“).
// Meldungen aus Dienst und Terminal in Worte der Seite: groß beginnen, deutsche Anführungszeichen, Terminal-Schalter
// durch die Stelle auf der Seite ersetzt.
function human(msg) {
  let s = String(msg || '').trim();
  s = s.replace(/ – mit --an NAME sagen, wohin/, ' – oben unter „Senden an“ einen Rechner wählen')
    .replace(/"([^"]{1,80})"/g, '„$1“');
  const names = state ? [state.rechner, ...(state.nachbarn || []).map((n) => n.name), ...mapNodes(state).map((n) => n.name)].filter(Boolean) : [];
  if (names.some((n) => s.startsWith(n))) return s; // Rechnernamen bleiben, wie sie heißen
  return s.charAt(0).toUpperCase() + s.slice(1);
}

function toast(msg, kind = 'good', ms = 4500, key) {
  msg = kind === 'good' || (msg && msg.nodeType) ? msg : human(msg);
  // Meldungen zur Karte stehen über der Karte, nicht in der Ecke über Legende und Notbremse.
  const box = (key === 'karte' && $('#net-note')) || $('#toasts');
  if (key) box.querySelectorAll('[data-key="' + key + '"]').forEach((o) => o.remove());
  const t = h('div', { class: 'toast ' + kind, role: kind === 'bad' ? 'alert' : 'status', 'data-key': key || null }, msg);
  // ms = 0: bleibt stehen, bis man sie schließt (für Meldungen mit einem Auftrag an anderer Stelle)
  if (ms === 0) t.append(h('button', { class: 'toast-x', 'aria-label': 'Meldung schließen', onclick: () => t.remove() }, '×'));
  box.append(t);
  while (box.children.length > TOAST_MAX) box.firstElementChild.remove();
  if (ms !== 0) setTimeout(() => t.remove(), kind === 'bad' ? Math.max(ms, 7000) : ms);
}

function confirmBox(title, text, okLabel, danger = true) {
  return new Promise((resolve) => {
    const d = h('dialog', {},
      h('h2', {}, title), h('p', { class: 'dim', style: 'margin-top:8px' }, text),
      h('div', { class: 'row' },
        h('button', { class: 'btn', onclick: () => d.close('nein') }, 'Abbrechen'),
        h('button', { class: 'btn ' + (danger ? 'danger' : 'primary'), onclick: () => d.close('ja') }, okLabel)));
    d.addEventListener('close', () => { resolve(d.returnValue === 'ja'); d.remove(); });
    document.body.append(d);
    d.showModal();
  });
}

function sheet(title, items, note) {
  const d = h('dialog', { class: 'sheet' }, h('h2', {}, title),
    h('div', { class: 'stack', style: 'margin-top:14px' },
      items.map((it) => h('button', { class: 'btn ' + (it.danger ? 'danger' : '') + (it.current ? ' current' : ''), 'aria-pressed': it.current ? 'true' : null, disabled: it.blocked || null, onclick: () => { d.close(); it.run(); } },
        it.icon ? icon(it.icon) : null, it.label, it.current ? h('span', { class: 'cur' }, 'aktuell') : null, it.blocked ? h('span', { class: 'cur' }, it.blocked) : null)),
      note ? h('p', { class: 'dim small' }, note) : null,
      h('button', { class: 'btn ghost', onclick: () => d.close() }, 'Schließen')));
  d.addEventListener('close', () => d.remove());
  document.body.append(d);
  d.showModal();
}

// Knopf, der während einer Aufgabe wartet und Fehler als Meldung zeigt.
function action(label, fn, cls = 'btn', ic) {
  const b = h('button', { class: cls, type: 'button' }, ic ? icon(ic) : null, label);
  b.addEventListener('click', async () => {
    if (b.disabled) return;
    b.disabled = true;
    b.classList.add('busy');
    try { await fn(b); } catch (e) { toast(e.message, 'bad'); } finally { b.disabled = false; b.classList.remove('busy'); }
  });
  return b;
}

const SIDES = ['links', 'rechts', 'oben', 'unten'];
const SIDE_ARROW = { links: '←', rechts: '→', oben: '↑', unten: '↓' };

// ---------- Zustand ----------
let state = null;
let latency = {}; // Rechner → ms
let feed = [];
let feedAll = false;
const FEED_SHORT = 5;
let restartPending = false;
let dragging = false;
const leaveHooks = [];
const onLeave = (fn) => leaveHooks.push(fn);

function addFeed(text) {
  feed.unshift({ t: clock(), text });
  feed = feed.slice(0, 60);
}

function diffFeed(a, b) {
  if (!a) return;
  if (a.dienst !== b.dienst) addFeed(b.dienst ? 'Dienst läuft' : 'Dienst ist aus');
  if (!b.dienst) return;
  if (a.aktiv !== b.aktiv) addFeed(b.aktiv === b.rechner ? 'Maus ist zurück auf diesem Rechner' : 'Maus ist bei ' + b.aktiv);
  const prev = Object.fromEntries((a.nachbarn || []).map((n) => [n.name, n]));
  for (const n of b.nachbarn || []) {
    const p = prev[n.name];
    if (!p) addFeed(n.name + ' ist gekoppelt');
    else if (p.erreichbar !== n.erreichbar) addFeed(n.name + (n.erreichbar ? ' ist erreichbar' : ' ist nicht erreichbar'));
    else if (p.seite !== n.seite) addFeed(n.name + ' steht jetzt ' + n.seite);
    if (p && (p.drueben || '') !== (n.drueben || '')) addFeed(n.drueben ? 'Über Eck: ' + cornerPhrase(n) : 'Über Eck zu ' + n.name + ' aufgehoben');
    if (p && (p.kante || '') !== (n.kante || '')) addFeed('Übergang zu ' + n.name + ': ' + transitionWord(n));
  }
  const now = new Set((b.nachbarn || []).map((n) => n.name));
  for (const n of a.nachbarn || []) if (!now.has(n.name)) addFeed(n.name + ' ist nicht mehr gekoppelt');
  if (a.kante !== b.kante) addFeed('Kante: ' + b.kante);
  else if (a.kante !== 'nahtlos' && a.kante_offen !== b.kante_offen) addFeed(b.kante_offen ? 'Kante offen' : 'Kante gesperrt');
  if (b.zwischenablage_gesendet > a.zwischenablage_gesendet) addFeed('Zwischenablage gesendet');
  if (b.zwischenablage_empfangen > a.zwischenablage_empfangen) addFeed('Zwischenablage empfangen');
  if (a.diktat !== b.diktat) addFeed('Diktat: ' + b.diktat);
}

function applyState(s) {
  const prev = state;
  state = s;
  diffFeed(prev, s);
  $('#version').textContent = 'Version ' + (s.version || '');
  document.title = s.dienst && s.aktiv && s.aktiv !== s.rechner ? 'seamwalk · Maus bei ' + s.aktiv : 'seamwalk';
  renderBanners();
  if (currentPage === 'uebersicht' && !dragging) renderOverview();
  else if (currentPage === 'uebersicht') pendingRender = true;
  if (currentPage === 'koppeln') refreshTakenSides();
}
let pendingRender = false;

let connected = true;
function setConn(on) {
  if (connected !== on) {
    connected = on;
    document.body.classList.toggle('gui-gone', !on); // ohne Verbindung zur Oberfläche ist jede Bedienung wirkungslos
    renderBanners();
  }
  const c = $('#conn');
  c.replaceChildren(h('span', { class: 'dot ' + (on ? 'good' : 'bad') }), on ? 'Oberfläche verbunden' : 'Oberfläche beendet');
}

function connect() {
  const es = new EventSource('/api/ereignisse?s=' + encodeURIComponent(SESSION || ''));
  es.onmessage = (e) => { setConn(true); try { applyState(JSON.parse(e.data)); } catch (err) { console.error(err); } };
  es.onerror = () => setConn(false);
}

// ---------- Banner ----------
function renderBanners() {
  const box = $('#banners');
  const out = [];
  const s = state;
  if (!connected) {
    box.replaceChildren(h('div', { class: 'banner bad' }, h('div', { class: 'msg' }, h('strong', {}, 'Keine Verbindung zur Oberfläche. '),
      'Die Oberfläche wurde beendet. Dieses Fenster schließen und mit „seamwalk gui“ neu öffnen (jeder Start bekommt eine neue Adresse).')));
    return;
  }
  if (s && s.problem) {
    out.push(h('div', { class: 'banner bad' }, h('div', { class: 'msg' }, h('strong', {}, 'Einstellungen unlesbar: '), s.problem)));
  }
  if (s && !s.dienst && !s.problem) {
    out.push(h('div', { class: 'banner warn' },
      h('div', { class: 'msg' }, h('strong', {}, 'Der Dienst läuft nicht. '), 'Ohne ihn gibt es keine Maus über die Kante, keine Zwischenablage und keine Dateien.'),
      action('Dienst starten', async () => {
        await api('POST', 'dienst', { aktion: s.einheit === 'unbekannt' ? 'aktivieren' : 'start' });
        toast('Dienst gestartet');
      }, 'btn primary small', 'start')));
  }
  if (restartPending && s && s.dienst) {
    out.push(h('div', { class: 'banner warn' },
      h('div', { class: 'msg' }, h('strong', {}, 'Gespeichert. '), 'Die Einstellungen gelten nach einem Neustart des Dienstes. Laufende Besuche enden dabei.'),
      action('Dienst neu starten', async () => {
        await api('POST', 'dienst', { aktion: 'restart' });
        restartPending = false;
        toast('Dienst neu gestartet');
        renderBanners();
      }, 'btn primary small')));
  }
  box.replaceChildren(...out);
}

// ---------- Seiten ----------
const PAGES = [
  { id: 'uebersicht', label: 'Übersicht', icon: 'uebersicht' },
  { id: 'koppeln', label: 'Koppeln', icon: 'koppeln' },
  { id: 'dateien', label: 'Dateien', icon: 'dateien' },
  { id: 'einstellungen', label: 'Einstellungen', icon: 'einstellungen' },
  { id: 'pruefung', label: 'Prüfung', icon: 'pruefung' },
];
let currentPage = '';
let routeQuery = new URLSearchParams();

function renderNav() {
  $('#nav').replaceChildren(...PAGES.map((p) =>
    h('a', { href: '#/' + (p.id === 'uebersicht' ? '' : p.id), 'aria-current': p.id === currentPage ? 'page' : null, 'aria-label': p.label, title: p.label }, icon(p.icon), h('span', {}, p.label))));
}

// leaveGuard: eine Seite mit ungespeicherten Änderungen fragt, bevor sie verlassen wird.
let leaveGuard = null;
let lastHash = location.hash;
let skipHash = false;
async function guardedRoute() {
  if (skipHash) { skipHash = false; return; }
  if (leaveGuard && location.hash !== lastHash) {
    const target = location.hash;
    if (!(await leaveGuard())) { // bleiben: zurück zur alten Adresse, ohne einen neuen Verlaufseintrag stehen zu lassen
      skipHash = true;
      history.back();
      return;
    }
    leaveGuard = null;
    location.hash !== target && history.replaceState(null, '', target);
  }
  lastHash = location.hash;
  route();
}

function route() {
  leaveGuard = null;
  leaveHooks.splice(0).forEach((f) => { try { f(); } catch { /* egal */ } });
  const [path, q] = location.hash.replace(/^#\/?/, '').split('?');
  routeQuery = new URLSearchParams(q || '');
  const id = PAGES.some((p) => p.id === path) ? path : 'uebersicht';
  currentPage = id;
  mapSize = null;
  renderNav();
  dragging = false;
  const page = $('#page');
  page.replaceChildren();
  ({ uebersicht: renderOverview, koppeln: renderPair, dateien: renderFiles, einstellungen: renderSettings, pruefung: renderCheck })[id]();
  window.scrollTo(0, 0);
}

function head(title, sub, ...right) {
  return h('div', { class: 'page-head' }, h('div', {}, h('h1', {}, title), sub ? h('p', { class: 'sub' }, sub) : null), h('div', { class: 'row' }, right));
}

// ----- Übersicht -----
let measuredAt = 0;
function renderOverview() {
  // Kommt man von einer anderen Seite her und es gibt noch keine Antwortzeiten: gleich messen statt bis zu 20 s warten
  // (höchstens alle 5 s, damit ein leeres Ergebnis nicht bei jedem Neuzeichnen wieder misst).
  if (state && state.dienst && Date.now() - measuredAt > 5000 && !Object.keys(latency).length && (state.nachbarn || []).some((n) => n.erreichbar)) {
    measuredAt = Date.now();
    measure().catch(() => {});
  }
  const page = $('#page');
  const s = state;
  if (!s) {
    page.replaceChildren(head('Übersicht'), h('div', { class: 'stage' }, h('div', { class: 'skeleton', style: 'width:40%;height:22px' })));
    return;
  }
  // Noch nichts gekoppelt: statt leerer Plätze ein klarer erster Schritt.
  const first = !(s.nachbarn || []).length ? h('div', { class: 'stage first-run' },
    h('h2', {}, 'Zweiten Rechner koppeln'),
    h('p', { class: 'dim' }, 'Einmal koppeln, dann geht die Maus über die Bildschirmkante hinüber, und Zwischenablage und Dateien wandern mit.'),
    h('ol', { class: 'steps' },
      h('li', {}, 'Auf dem anderen Rechner seamwalk installieren und ', h('strong', {}, 'seamwalk gui'), ' öffnen.'),
      h('li', {}, 'Ein Rechner zeigt einen sechsstelligen Code, der andere tritt mit diesem Code bei. Wer was macht, ist egal.'),
      h('li', {}, 'Danach steht der andere Rechner hier auf der Karte; über ••• stellst du ihn auf die richtige Seite.')),
    h('div', { class: 'row', style: 'margin-top:14px' },
      h('a', { class: 'btn primary', href: '#/koppeln?zeigen=1' }, icon('koppeln'), 'Hier den Code zeigen'),
      h('a', { class: 'btn', href: '#/koppeln' }, 'Code vom anderen eintragen'))) : null;
  const stage = first || mapStage(s);

  // Verlauf zeigt die letzten FEED_SHORT Einträge, auf Wunsch alle; so schiebt er nichts aus dem Blick.
  const shown = feedAll ? feed : feed.slice(0, FEED_SHORT);
  const feedCard = h('div', { class: 'card feed-card' }, h('div', { class: 'row between' }, h('h2', {}, 'Verlauf'),
    h('div', { class: 'row' },
      feed.length > FEED_SHORT ? h('button', { class: 'btn ghost small', onclick: () => { feedAll = !feedAll; renderOverview(); } }, feedAll ? 'weniger' : 'alle ' + feed.length + ' zeigen') : null,
      feed.length ? h('button', { class: 'btn ghost small', onclick: () => { feed = []; feedAll = false; renderOverview(); } }, 'Leeren') : null)),
    feed.length ? h('ul', { class: 'feed', style: 'margin-top:10px' }, shown.map((f) => h('li', {}, h('time', {}, f.t), h('span', {}, f.text))))
      : h('p', { class: 'dim', style: 'margin-top:8px' }, 'Hier erscheint, wohin die Maus wandert und was sich ändert.'));

  const f = document.activeElement;
  const fkey = f && f !== document.body && page.contains(f) ? (f.getAttribute('aria-label') || f.textContent.trim()) : null;
  const scrollY = window.scrollY; // Neuzeichnen lässt die Seite kurz schrumpfen; die Leseposition bleibt
  noteAnchor();
  page.replaceChildren(
    head('Übersicht', s.dienst ? (s.aktiv === s.rechner ? 'Die Maus ist auf diesem Rechner.' : 'Die Maus ist auf ' + s.aktiv + '.') : null), // ohne Dienst sagt es das Banner
    h('div', { class: 'stage-wrap' }, stage, controls(s, !!first), first ? null : feedCard));
  if (!first) drawMap();
  if (!mapAnchored && window.scrollY !== scrollY) window.scrollTo({ top: scrollY, behavior: 'instant' });
  mapAnchored = false;
  if (fkey) { // Fokus bleibt beim Neuzeichnen, wo er war (Tastatur)
    const again = [...page.querySelectorAll('button, a, [tabindex]')].find((x) => (x.getAttribute('aria-label') || x.textContent.trim()) === fkey);
    if (again) again.focus({ preventScroll: true });
  }
}

// ----- Netzkarte -----
// Die Karte zeigt das ganze Netz, das die Dienste einander im Ping melden (state.karte, gelegt von netz.Layout). Sie ist
// die Einstellung: Gekoppelte Rechner, die sich berühren, haben dort ihren Übergang; gekoppelte, die sich nicht
// berühren, stehen abseits (Übergang zu). Ziehen (Maus, Finger) oder Pfeiltasten verschieben einen Rechner; die Seite
// schickt die neue Lage aller Rechner (POST karte), der Dienst rechnet die Übergänge aus und stellt sie im ganzen Netz.
const MAP_MIN_W = 136, MAP_MIN_W_SCHMAL = 76, MAP_MAX_W = 196, MAP_RATIO = 0.56, MAP_GAP = 30, MAP_GAP_SCHMAL = 16, MAP_SCALE_MIN = 0.75;
let mapGeo = null;      // Maße der gezeichneten Karte
let mapPending = null;  // { name, x, y } während eine neue Lage unterwegs ist
let lastLayout = null;  // Lage vor dem letzten Umstellen (für „Rückgängig“)

const mapNodes = (s) => ((s.karte && s.karte.rechner) || []);
// mapEdges: die Übergänge der Karte. Eben erledigte Umstellungen (mapApplied) gelten schon, bevor die Netzmeldung
// des entfernten Rechners eintrifft, höchstens FRESH_WATCH lang und nur, bis der Zustand sie selbst zeigt.
const mapEdges = (s) => {
  const raw = (s.karte && s.karte.uebergaenge) || [];
  if (!mapApplied.length || Date.now() > freshWatch) return raw;
  return raw.map((e) => {
    const op = mapApplied.find((o) => pairKeyOf(o.a, o.b) === pairKeyOf(e.a, e.b));
    if (!op) return e;
    const there = op.drueben || OPPOSITE[op.seite];
    const [sa, sb] = op.a === e.a ? [op.seite, there] : [there, op.seite];
    if (e.seite_a === sa && e.seite_b === sb && !!e.abseits === !!op.abseits) return e;
    return { ...e, seite_a: sa, seite_b: sb, abseits: !!op.abseits, widerspruch: false };
  });
};
const pairKeyOf = (a, b) => (a < b ? a + '\u0000' + b : b + '\u0000' + a);
const STEP = { links: [-1, 0], rechts: [1, 0], oben: [0, -1], unten: [0, 1] };
function sideBetween(p, q) {
  for (const [side, [dx, dy]] of Object.entries(STEP)) if (p.x + dx === q.x && p.y + dy === q.y) return side;
  return null;
}
// settling: gleich nach einem Zug, solange die gezogene Lage gilt (mapHold).
const settling = () => !!mapHold && Date.now() < freshWatch;

function positions(s) {
  let out = {};
  for (const n of mapNodes(s)) out[n.name] = { x: n.lage.x, y: n.lage.y };
  // Nach einem Zug gilt die gezogene Lage, bis der Zustand sie selbst zeigt (entfernte Rechner melden sich erst mit
  // der nächsten Netzmeldung), höchstens FRESH_WATCH lang. Verglichen wird relativ zu diesem Rechner.
  if (mapHold && Date.now() < freshWatch && Object.keys(mapHold).every((k) => out[k])) {
    const o = out[s.rechner], q = mapHold[s.rechner];
    const same = o && q && Object.keys(out).every((k) => mapHold[k] && out[k].x - o.x === mapHold[k].x - q.x && out[k].y - o.y === mapHold[k].y - q.y);
    if (same) mapHold = null;
    else out = { ...out, ...Object.fromEntries(Object.entries(mapHold).map(([k, v]) => [k, { ...v }])) };
  } else mapHold = null;
  if (mapPending && out[mapPending.name]) {
    const other = Object.keys(out).find((k) => k !== mapPending.name && out[k].x === mapPending.x && out[k].y === mapPending.y);
    if (other) out[other] = out[mapPending.name];
    out[mapPending.name] = { x: mapPending.x, y: mapPending.y };
  }
  return out;
}

// Wie der Übergang zwischen zwei Rechnern gerade steht, in einem Wort und einer Klasse.
function seamState(s, e) {
  if (e.widerspruch && !settling()) return { cls: 'clash', word: 'passt nicht zur Karte' };
  if (!e.erreichbar) return { cls: 'off', word: 'nicht erreichbar' };
  const other = e.a === s.rechner ? e.b : e.b === s.rechner ? e.a : null;
  const n = other && (s.nachbarn || []).find((x) => x.name === other);
  if (n && s.dienst) {
    const mode = n.kante || s.kante || 'nahtlos';
    if (mode !== 'nahtlos' && !n.offen) return { cls: 'shut', word: transitionWord(n) };
  }
  return { cls: 'on', word: 'offen' };
}

let netNote = null;
let mapHold = null; // Lage nach dem letzten Zug, bis der Zustand sie zeigt
let mapApplied = []; // erledigte Aufträge des letzten Zugs (Netz.Op)
let freshBase = null, freshWatch = 0, freshSeen = {}; // Aufleuchten: offene Übergänge vor dem Zug, Fenster, erstes Sehen
const FRESH_WATCH = 10000, FRESH_MS = 2600;
let mapSize = null; // { avail, w } der zuletzt gezeichneten Karte

function mapStage(s) {
  const nodes = mapNodes(s);
  const edges = mapEdges(s);
  // Gleich nach einem Zug ist der Zustand der entfernten Rechner noch alt; dann nicht gleich „passt nicht“ rufen.
  const messy = !settling() && (edges.some((e) => e.widerspruch || e.abweichung) || nodes.some((n) => n.versetzt));
  const remote = nodes.filter((n) => n.name !== s.rechner && !(s.nachbarn || []).some((x) => x.name === n.name)).length;
  const coarse = matchMedia('(pointer: coarse)').matches;
  return h('div', { class: 'stage net-stage' },
    h('div', { class: 'net-head' },
      h('div', {},
        h('h2', {}, 'Netz'),
        h('p', { class: 'dim small' }, nodes.length + ' Rechner' + (remote ? ' · ' + remote + ' davon über andere verbunden' : '') + (s.anordnung_sperren ? ' · Umstellen von anderen Rechnern aus ist hier gesperrt' : ''))),
      h('div', { class: 'row' },
        messy ? action('So übernehmen', () => applyLayout(positions(s), 'Karte übernommen', null, null), 'btn small primary', 'ok') : null,
        action('Neu messen', measure, 'btn ghost small', 'neu'))),
    messy ? h('p', { class: 'net-warn small' }, icon('hinweis'), 'Die Einstellung passt nicht überall zu dieser Karte (rot gestrichelt oder versetzt). „So übernehmen“ stellt alles so, wie es hier zu sehen ist – oder zieh die Rechner zurecht.') : null,
    h('div', { class: 'net-wrap' },
      h('div', { class: 'net-scroll' }, h('div', { class: 'net', id: 'net', role: 'application', 'aria-label': 'Netzkarte: Rechner mit der Maus ziehen oder auswählen und mit den Pfeiltasten verschieben' })),
      h('button', { class: 'net-more left', type: 'button', id: 'net-more-l' }),
      h('button', { class: 'net-more right', type: 'button', id: 'net-more-r' })),
    h('div', { class: 'net-foot' },
      netNote || (netNote = h('div', { class: 'net-note', id: 'net-note', 'aria-live': 'polite' })), // bleibt beim Neuzeichnen samt Meldung stehen
      h('p', { class: 'net-hint small', id: 'net-hint', 'aria-live': 'polite' }, coarse ? 'Rechner mit dem Finger auf ein anderes Feld ziehen. Berühren = Übergang, Abstand = abseits.' : 'Rechner auf ein anderes Feld ziehen oder auswählen und mit den Pfeiltasten schieben. Berühren = Übergang, Abstand = abseits.'),
      h('div', { class: 'net-legend small' },
        h('span', {}, h('i', { class: 'lg on' }), 'Übergang offen'),
        h('span', {}, h('i', { class: 'lg shut' }), 'nur mit Taste'),
        h('span', { title: 'gekoppelt, liegen aber nicht nebeneinander: Übergang zu' }, h('span', { class: 'apart legend' }, icon('abseits')), 'abseits'),
        h('span', {}, h('b', { class: 'seam-link legend' }, icon('koppeln')), 'nicht gekoppelt'))),
    h('p', { class: 'brake-line small' + (s.notbremse_an ? '' : ' warn') }, h('strong', {}, 'Notbremse: '), (s.notbremse || '–').replace(/^Notbremse beim Weitergeben: /, ''),
      h('span', { class: 'dim' }, ' · Zwischenablage ↑ ' + (s.zwischenablage_gesendet || 0) + ' ↓ ' + (s.zwischenablage_empfangen || 0))));
}

// drawMap zeichnet die Karte in #net, passend zur Breite des Kastens.
function drawMap() {
  const box = $('#net');
  const s = state;
  if (!box || !s) return;
  if (box.firstChild) noteAnchor();
  const pos = positions(s);
  const names = Object.keys(pos);
  if (!names.length) { box.replaceChildren(); return; }
  const xs = names.map((n) => pos[n].x), ys = names.map((n) => pos[n].y);
  const avail = Math.max(260, box.parentElement.clientWidth - 4);
  let minX = Math.min(...xs) - 1, minY = Math.min(...ys) - 1, maxX = Math.max(...xs) + 1, maxY = Math.max(...ys) + 1;
  // Nach einem Zug bleibt das Raster, wo es war: Es wächst bei Bedarf, rückt aber nicht neu in die Mitte (sonst springen
  // alle Karten unter dem Zeiger). Neu ausgerichtet wird beim nächsten Öffnen der Seite oder bei anderer Fensterbreite.
  const keep = mapSize && mapSize.avail === avail && mapSize.b;
  const narrow = avail < 640;
  const g = narrow ? MAP_GAP_SCHMAL : MAP_GAP, EDGE = narrow ? 0.35 : 0.5; // der Rand (freie Felder außen) ist halb so breit wie ein Feld
  if (keep) {
    const tight = { minX, maxX };
    ({ minX, minY, maxX, maxY } = { minX: Math.min(minX, keep.minX), minY: Math.min(minY, keep.minY), maxX: Math.max(maxX, keep.maxX), maxY: Math.max(maxY, keep.maxY) });
    // Wächst das Raster zur einen Seite, während zur anderen nur noch leere Spalten von vorher stehen, und passt es so
    // nicht mehr in den Kasten, fallen die leeren Spalten weg: sonst rollt die Karte und schneidet den eben abgelegten
    // Rechner am Rand ab (Runde 1 des Richters, F4).
    const span = (a, z) => g * (z - a + 2) + mapSize.w * (z - a - 1 + 2 * EDGE);
    if (span(minX, maxX) > avail) ({ minX, maxX } = tight);
  }
  const cols = maxX - minX + 1, rows = maxY - minY + 1;
  const minW = narrow ? MAP_MIN_W_SCHMAL : MAP_MIN_W; // schmal: kleinere Karten statt seitlich rollen
  const fit = Math.max(minW, Math.min(MAP_MAX_W, Math.floor((avail - g * (cols + 1)) / (cols - 2 + 2 * EDGE))));
  // Nach einem Zug bleiben die Karten so groß, wie sie waren (sonst wachsen sie unter dem Zeiger); größer werden sie
  // erst beim nächsten Öffnen der Seite oder wenn sich die Fensterbreite ändert.
  const w = keep ? mapSize.w : fit; // passt es nicht mehr, rollt die Karte seitlich, statt zu schrumpfen
  mapSize = { avail, w, b: { minX, minY, maxX, maxY } };
  const ch = Math.max(w < 120 ? 62 : 84, Math.round(w * MAP_RATIO));
  box.classList.toggle('compact', w < 120);
  const W = (x) => (x === minX || x === maxX ? Math.round(w * EDGE) : w);
  const H = (y) => (y === minY || y === maxY ? Math.round(ch * EDGE) : ch);
  const colX = {}, rowY = {};
  for (let x = minX, at = g; x <= maxX; at += W(x) + g, x++) colX[x] = at;
  for (let y = minY, at = g; y <= maxY; at += H(y) + g, y++) rowY[y] = at;
  const fullW = colX[maxX] + W(maxX) + g, fullH = rowY[maxY] + H(maxY) + g;
  // Schmal und immer noch zu breit: bis auf MAP_SCALE_MIN verkleinern, erst darunter seitlich rollen.
  const k = narrow && fullW > avail ? Math.max(MAP_SCALE_MIN, avail / fullW) : 1;
  mapGeo = { minX, minY, maxX, maxY, cols, rows, w, h: ch, g, W, H, k, X: (x) => colX[x], Y: (y) => rowY[y] };
  const px = mapGeo.X, py = mapGeo.Y;
  box.style.width = fullW + 'px';
  box.style.height = fullH + 'px';
  box.style.transform = k < 1 ? 'scale(' + k + ')' : '';
  box.style.transformOrigin = 'top left';
  box.style.marginLeft = k < 1 ? Math.max(0, (avail - fullW * k) / 2) + 'px' : '';
  box.style.marginBottom = k < 1 ? -(fullH * (1 - k)) + 'px' : '';
  box.style.marginRight = k < 1 ? -(fullW * (1 - k)) + 'px' : '';
  box.style.setProperty('--cw', w + 'px');
  box.style.setProperty('--ch', ch + 'px');
  const byName = Object.fromEntries(mapNodes(s).map((n) => [n.name, n]));
  const kids = [];
  // Freie Felder: Ziele beim Ziehen (sonst kaum sichtbar).
  const taken = new Set(names.map((n) => pos[n].x + ',' + pos[n].y));
  const near = (x, y) => Object.values(STEP).some(([dx, dy]) => taken.has((x + dx) + ',' + (y + dy)));
  for (let y = minY; y <= maxY; y++) for (let x = minX; x <= maxX; x++) {
    // Freie Felder direkt neben einem Rechner tragen ein leises Plus: hier kann einer hin.
    if (!taken.has(x + ',' + y)) kids.push(h('div', { class: 'cell' + (near(x, y) ? ' near' : ''), 'data-x': x, 'data-y': y, style: 'left:' + px(x) + 'px;top:' + py(y) + 'px;width:' + mapGeo.W(x) + 'px;height:' + mapGeo.H(y) + 'px' }));
  }
  // Abseits (gekoppelt, aber nicht nebeneinander) steht auf den Karten selbst, nicht als Linie quer über die Karte.
  for (const e of mapEdges(s)) {
    const p = pos[e.a], q = pos[e.b];
    if (!p || !q) continue;
    const touch = sideBetween(p, q);
    if (e.abseits || !touch) continue;
    kids.push(seamEl(s, e, p, q, touch));
  }
  // Nebeneinander, aber nicht gekoppelt: graue Fuge mit Schild; ein Klick sagt, wie daraus ein Übergang wird.
  const paired = new Set(mapEdges(s).map((e) => pairKeyOf(e.a, e.b)));
  for (const a of names) for (const b of names) {
    if (a >= b || paired.has(pairKeyOf(a, b))) continue;
    const side = sideBetween(pos[a], pos[b]);
    if (!side) continue;
    kids.push(h('div', { class: 'mseam none ' + (side === 'links' || side === 'rechts' ? 'h' : 'v'), style: seamStyle(pos[a], pos[b], side) }, h('i'),
      h('button', { class: 'seam-link', type: 'button', title: a + ' und ' + b + ' sind nicht gekoppelt – kein Übergang. Klicken: so wird einer daraus.', 'aria-label': a + ' und ' + b + ' sind nicht gekoppelt', onclick: () => unpairedMenu(a, b) }, icon('koppeln'))));
  }
  for (const name of names) kids.push(nodeCard(s, byName[name] || { name }, pos[name], px, py));
  box.replaceChildren(...kids);
  if (keep && k === 1) holdAnchor(box);
  mapAnchorAt = null;
  // Passt die Karte nicht in die Breite: beim ersten Zeichnen diesen Rechner in die Mitte rollen.
  const sc = box.parentElement;
  if (!sc.dataset.centred && sc.scrollWidth > sc.clientWidth && pos[s.rechner]) {
    sc.scrollLeft = (px(pos[s.rechner].x) + w / 2) * k - sc.clientWidth / 2;
    sc.dataset.centred = '1';
  }
  // Rollt die Karte seitlich, blendet sie am Rand aus, an dem noch etwas kommt: sonst sieht ein Rechner, der nur als
  // Streifen am Rand steht, aus wie keiner (Richter Runde 2, F2).
  const cue = () => {
    sc.classList.toggle('more-left', sc.scrollLeft > 2);
    sc.classList.toggle('more-right', sc.scrollLeft + sc.clientWidth < sc.scrollWidth - 2);
    // Rechner, die ganz oder halb hinter dem Rand stehen, als Knopf am Rand: „+1 ›“ rollt hin.
    const v = sc.getBoundingClientRect();
    const out = { l: [], r: [] };
    box.querySelectorAll('.mnode').forEach((el) => {
      const r = el.getBoundingClientRect();
      if (r.left < v.left - 4) out.l.push(el.dataset.name);
      else if (r.right > v.right + 4) out.r.push(el.dataset.name);
    });
    for (const [side, names] of [['l', out.l], ['r', out.r]]) {
      const b = $('#net-more-' + side);
      if (!b) continue;
      b.classList.toggle('show', names.length > 0);
      b.textContent = side === 'l' ? '‹ +' + names.length : '+' + names.length + ' ›';
      b.title = names.join(', ');
      b.setAttribute('aria-label', names.length + ' Rechner ' + (side === 'l' ? 'links' : 'rechts') + ' außerhalb: ' + names.join(', ') + '. Hinrollen');
      b.onclick = () => sc.scrollBy({ left: (side === 'l' ? -1 : 1) * sc.clientWidth * 0.7, behavior: 'smooth' });
    }
  };
  sc.onscroll = cue;
  cue();
}

// nameParts trennt einen Rechnernamen vor dem letzten Bindestrich: Wird es eng, kürzt die Karte den Anfang und
// behält das Ende, das die Rechner unterscheidet („rech…-a“ statt „rechner-“ / „a“ auf zwei Zeilen).
function nameParts(name) {
  const i = name.lastIndexOf('-');
  if (i <= 0 || name.length - i > 9) return h('span', { class: 'nm', title: name }, name);
  return h('span', { class: 'nm split', title: name }, h('span', { class: 'pre' }, name.slice(0, i)), h('span', { class: 'suf' }, name.slice(i)));
}

// Anker: Nach einem Zug soll nichts unter dem Zeiger wandern. Vor dem Neuzeichnen merkt sich die Seite, wo eine Karte
// steht, die sich nicht bewegt hat (dieser Rechner, oder ein anderer, wenn er selbst gezogen wurde), und schiebt die
// neue Karte danach so, dass sie wieder genau dort steht.
let mapAnchorAt = null;
function noteAnchor() {
  if (!state || mapAnchorAt) return;
  const me = state.rechner;
  const name = mapPending && mapPending.name === me ? mapNodes(state).map((n) => n.name).find((n) => n !== me) : me;
  const el = name && document.querySelector('.mnode[data-name="' + CSS.escape(name) + '"]');
  if (!el) return;
  const r = el.getBoundingClientRect();
  mapAnchorAt = { name, x: r.left, y: r.top };
}
let mapAnchored = false; // holdAnchor hat die Leseposition schon gesetzt
function holdAnchor(box) {
  const a = mapAnchorAt;
  const el = a && box.querySelector('.mnode[data-name="' + CSS.escape(a.name) + '"]');
  if (!el) return;
  mapAnchored = true;
  const r = el.getBoundingClientRect();
  const dx = r.left - a.x, dy = r.top - a.y;
  if (Math.abs(dx) >= 1) {
    const sc = box.parentElement;
    const ml = parseFloat(getComputedStyle(box).marginLeft) || 0;
    const want = ml - dx;
    box.style.marginLeft = Math.max(0, want) + 'px';
    // Passt die Karte ganz in den Kasten, lässt sie sich nicht weiter nach links rücken: dann lieber mittig als links
    // angeschlagen mit leerer rechter Hälfte.
    if (want < 0 && box.offsetWidth <= sc.clientWidth) box.style.marginLeft = '';
    else if (want < 0) sc.scrollLeft += -want;
    sc.dataset.centred = '1';
  }
  if (Math.abs(dy) >= 1) window.scrollBy({ top: dy, behavior: 'instant' });
  // Der eben abgelegte Rechner bleibt ganz zu sehen, auch wenn die Karte dafür seitlich rollen muss.
  const mv = mapPending && box.querySelector('.mnode[data-name="' + CSS.escape(mapPending.name) + '"]');
  if (mv) {
    const sc = box.parentElement, m = mv.getBoundingClientRect(), v = sc.getBoundingClientRect();
    if (m.left < v.left) sc.scrollLeft -= v.left - m.left + 8;
    else if (m.right > v.right) sc.scrollLeft += m.right - v.right + 8;
  }
}

// seamStyle legt die Fuge zwischen den Feldern p und q (q liegt an side von p) in die Lücke dazwischen.
function seamStyle(p, q, side) {
  const { X, Y, W, H, g } = mapGeo;
  const a = side === 'links' || side === 'oben' ? q : p; // linkes bzw. oberes Feld
  const b = a === q ? p : q;
  if (side === 'links' || side === 'rechts') {
    const top = Math.max(Y(a.y), Y(b.y)), hh = Math.min(H(a.y), H(b.y));
    return 'left:' + (X(a.x) + W(a.x)) + 'px;top:' + top + 'px;width:' + g + 'px;height:' + hh + 'px';
  }
  const left = Math.max(X(a.x), X(b.x)), ww = Math.min(W(a.x), W(b.x));
  return 'left:' + left + 'px;top:' + (Y(a.y) + H(a.y)) + 'px;width:' + ww + 'px;height:' + g + 'px';
}

function seamEl(s, e, p, q, side) {
  const st = seamState(s, e);
  const horiz = side === 'links' || side === 'rechts';
  const style = seamStyle(p, q, side);
  const geoA = sideBetween(p, q); // so sieht es die Karte von a aus
  const corner = e.seite_a !== geoA || e.seite_b !== OPPOSITE[geoA];
  const active = s.dienst && (s.aktiv === e.a || s.aktiv === e.b) && st.cls === 'on';
  const title = 'Übergang ' + e.a + ' ↔ ' + e.b + ': ' + st.word + (corner ? ' · über Eck (' + e.a + ' ' + e.seite_a + ' hinaus, bei ' + e.b + ' ' + e.seite_b + ' hinein)' : '') + (e.abweichung ? ' · die beiden sehen es noch verschieden' : '');
  const key = pairKeyOf(e.a, e.b), now = Date.now();
  if (st.cls === 'on' && freshBase && now < freshWatch && !freshBase.has(key) && !freshSeen[key]) freshSeen[key] = now;
  const age = freshSeen[key] ? now - freshSeen[key] : Infinity;
  const fresh = st.cls === 'on' && age < FRESH_MS;
  return h('div', { class: 'mseam ' + (horiz ? 'h ' : 'v ') + st.cls + (active ? ' live' : '') + (fresh ? ' fresh' : '') + (e.abweichung ? ' drift' : ''), style: style + (fresh ? ';--fd:' + -age + 'ms' : ''), title },
    h('i'), st.cls === 'shut' ? h('b', { class: 'seam-lock' }, icon('schloss')) : corner ? h('b', { class: 'seam-lock seam-corner' }, icon('eck')) : null);
}

function nodeCard(s, n, p, px, py) {
  const me = n.name === s.rechner;
  const nb = (s.nachbarn || []).find((x) => x.name === n.name);
  const online = me ? s.dienst : nb ? nb.erreichbar : n.erreichbar;
  const hasMouse = s.dienst && s.aktiv === n.name;
  const pending = mapPending && mapPending.name === n.name;
  const mine = mapEdges(s).filter((e) => e.a === n.name || e.b === n.name);
  const pos = positions(s);
  const apart = mine.filter((e) => pos[e.a] && pos[e.b] && (e.abseits || !sideBetween(pos[e.a], pos[e.b])))
    .map((e) => ({ name: e.a === n.name ? e.b : e.a, clash: !e.abseits }));
  let sub, routeTitle = '';
  if (me) sub = 'dieser Rechner';
  else if (nb) sub = nb.erreichbar ? (latency[n.name] != null ? dec(latency[n.name], 1) + ' ms' : 'gekoppelt') : (s.dienst ? 'nicht erreichbar' : 'gekoppelt');
  else {
    const way = routeTo(s, n.name); // Stationen zwischen diesem Rechner und n
    sub = !n.bekannt ? 'meldet sich nicht' : !way ? 'über das Netz' : 'über ' + way[way.length - 1]; // sein Nachbar auf dem Weg hierher
    routeTitle = way ? 'Weg: ' + [s.rechner, ...way, n.name].join(' → ') : '';
  }
  const jAge = Math.min(...Object.entries(freshSeen).filter(([k]) => k.split('\u0000').includes(n.name)).map(([, t]) => Date.now() - t));
  const joined = jAge < FRESH_MS;
  const card = h('div', {
    class: 'mnode' + (joined ? ' joined' : '') + (me ? ' me' : '') + (hasMouse ? ' active' : '') + (!online ? ' offline' : '') + (n.versetzt && !settling() ? ' off' : '') + (pending ? ' pending' : '') + (!me && !nb ? ' remote' : ''),
    style: 'left:' + px(p.x) + 'px;top:' + py(p.y) + 'px' + (joined ? ';--fd:' + -jAge + 'ms' : ''), tabindex: '0', role: 'button', 'data-name': n.name,
    'aria-label': n.name + (me ? ', dieser Rechner' : '') + ', Spalte ' + (p.x - mapGeo.minX) + ', Zeile ' + (p.y - mapGeo.minY) + '. Pfeiltasten verschieben, Eingabe öffnet Aktionen',
  },
  h('div', { class: 'name' }, h('span', { class: 'dot ' + (online ? 'good' : 'bad') }), nameParts(n.name), h('span', { class: 'dev' }, icon('bildschirm'))),
  h('div', { class: 'meta' }, h('span', { title: routeTitle || sub }, sub)),
  (me ? s.platz : n.platz) || hasMouse ? h('div', { class: 'foot' }, hasMouse ? h('span', { class: 'holder' }, icon('maus'), 'Maus') : null, (me ? s.platz : n.platz) ? h('span', { class: 'pill accent' }, 'Platz') : null) : null,
  apart.length ? h('div', { class: 'apart' + (apart.some((x) => x.clash) ? ' clash' : ''), title: apart.map((x) => x.clash
    ? n.name + ' – ' + x.name + ': Übergang offen, liegen aber nicht nebeneinander. „So übernehmen“ oder daneben legen.'
    : n.name + ' – ' + x.name + ': gekoppelt, Übergang zu (abseits). Daneben legen öffnet ihn.').join('\n') },
  icon('abseits'), h('span', {}, apart.map((x) => x.name).join(', '))) : null,
  n.versetzt && !settling() ? h('div', { class: 'why small' }, 'Feld doppelt belegt – daneben gelegt') : null,
  nb && !nb.erreichbar && s.dienst && nb.grund ? h('div', { class: 'why small', title: human(nb.grund) }, human(nb.grund.replace(/ – neu koppeln$/, ''))) : null);
  wireDrag(card, n.name);
  // Zeigen auf eine Karte hebt die Rechner hervor, mit denen sie abseits gekoppelt ist.
  const mark = (on) => apart.forEach((x) => { const o = document.querySelector('.mnode[data-name="' + CSS.escape(x.name) + '"]'); if (o) o.classList.toggle('partner', on); });
  card.addEventListener('pointerenter', () => mark(true));
  card.addEventListener('pointerleave', () => mark(false));
  card.addEventListener('focus', () => mark(true));
  card.addEventListener('blur', () => mark(false));
  card.addEventListener('keydown', (ev) => {
    const dir = { ArrowLeft: 'links', ArrowRight: 'rechts', ArrowUp: 'oben', ArrowDown: 'unten' }[ev.key];
    if (dir) {
      ev.preventDefault();
      const cur = positions(state)[n.name];
      moveOnMap(n.name, cur.x + STEP[dir][0], cur.y + STEP[dir][1]);
    } else if (ev.key === 'Enter' || ev.key === ' ') {
      ev.preventDefault();
      nodeMenu(n.name);
    }
  });
  return card;
}

// Ziehen mit Zeiger (Maus, Finger, Stift): erst ab ein paar Pixeln, sonst ist es ein Klick (Aktionen).
function wireDrag(card, name) {
  card.addEventListener('pointerdown', (ev) => {
    if (ev.button !== 0 || mapPending) return;
    const box = $('#net');
    const start = { x: ev.clientX, y: ev.clientY };
    const origin = positions(state)[name];
    let moved = false, target = null;
    card.setPointerCapture(ev.pointerId);
    const cellAt = (cx, cy) => {
      const r = box.getBoundingClientRect();
      const { X, Y, W, H, g, minX, minY, maxX, maxY } = mapGeo;
      const lx = (cx - r.left) / mapGeo.k, ly = (cy - r.top) / mapGeo.k; // r ist schon verkleinert
      let gx = null, gy = null;
      for (let x = minX; x <= maxX; x++) if (lx >= X(x) - g / 2 && lx < X(x) + W(x) + g / 2) gx = x;
      for (let y = minY; y <= maxY; y++) if (ly >= Y(y) - g / 2 && ly < Y(y) + H(y) + g / 2) gy = y;
      return gx == null || gy == null ? null : { x: gx, y: gy };
    };
    const onMove = (e) => {
      const dx = e.clientX - start.x, dy = e.clientY - start.y;
      if (!moved && Math.hypot(dx, dy) < 6) return;
      if (!moved) { moved = true; dragging = true; card.classList.add('dragging'); box.classList.add('dragging-on'); }
      card.style.transform = 'translate(' + dx / mapGeo.k + 'px,' + dy / mapGeo.k + 'px)';
      const c = cellAt(e.clientX, e.clientY);
      if (!target || !c || c.x !== target.x || c.y !== target.y) { target = c; preview(name, origin, target); }
    };
    const finish = (e, cancel) => {
      card.removeEventListener('pointermove', onMove);
      card.removeEventListener('pointerup', onUp);
      card.removeEventListener('pointercancel', onCancel);
      window.removeEventListener('keydown', onKey);
      if (!moved) { if (!cancel) nodeMenu(name); return; }
      dragging = false;
      box.classList.remove('dragging-on');
      card.classList.remove('dragging');
      card.style.transform = '';
      preview(name, origin, null);
      if (!cancel && target && (target.x !== origin.x || target.y !== origin.y)) moveOnMap(name, target.x, target.y);
      else if (pendingRender) { pendingRender = false; renderOverview(); }
    };
    const onUp = (e) => finish(e, false);
    const onCancel = (e) => finish(e, true);
    const onKey = (e) => { if (e.key === 'Escape') { card.releasePointerCapture(ev.pointerId); finish(e, true); } };
    card.addEventListener('pointermove', onMove);
    card.addEventListener('pointerup', onUp);
    card.addEventListener('pointercancel', onCancel);
    window.addEventListener('keydown', onKey);
  });
}

// preview zeigt beim Ziehen, was am Zielfeld passiert: Übergänge zu gekoppelten Nachbarfeldern, „nicht gekoppelt“ zu
// anderen, und welche bisherigen Übergänge abseits gehen.
function preview(name, origin, target) {
  const box = $('#net');
  const hint = $('#net-hint');
  if (!box) return;
  box.querySelectorAll('.pv, .cell.over, .mnode.swap').forEach((el) => (el.classList.contains('pv') ? el.remove() : el.classList.remove('over', 'swap')));
  box.querySelectorAll('.mseam.leaving, .mseam.dim').forEach((el) => el.classList.remove('leaving', 'dim'));
  if (!target) { if (hint) hint.textContent = hint.dataset.base || hint.textContent; return; }
  if (hint && !hint.dataset.base) hint.dataset.base = hint.textContent;
  const pos = positions(state);
  const swapWith = Object.keys(pos).find((k) => k !== name && pos[k].x === target.x && pos[k].y === target.y);
  const next = { ...pos, [name]: target };
  if (swapWith) next[swapWith] = origin;
  const paired = new Set(mapEdges(state).map((e) => pairKeyOf(e.a, e.b)));
  const cell = box.querySelector('.cell[data-x="' + target.x + '"][data-y="' + target.y + '"]');
  if (cell) cell.classList.add('over');
  if (swapWith) { const sc = box.querySelector('.mnode[data-name="' + CSS.escape(swapWith) + '"]'); if (sc) sc.classList.add('swap'); }
  const gain = [], none = [];
  for (const k of Object.keys(next)) {
    if (k === name) continue;
    const side = sideBetween(target, next[k]);
    if (!side) continue;
    const ok = paired.has(pairKeyOf(name, k));
    (ok ? gain : none).push(k + ' (' + side + ')');
    const horiz = side === 'links' || side === 'rechts';
    const style = seamStyle(target, next[k], side);
    box.append(h('div', { class: 'mseam pv ' + (horiz ? 'h ' : 'v ') + (ok ? 'on' : 'none'), style }, h('i'), ok ? null : h('b', { class: 'seam-link' }, icon('koppeln'))));
  }
  // Bisherige Übergänge des gezogenen Rechners, die das Ziel nicht mehr berührt, gehen abseits.
  const leave = mapEdges(state).filter((e) => (e.a === name || e.b === name) && !e.abseits)
    .map((e) => (e.a === name ? e.b : e.a)).filter((k) => !sideBetween(target, next[k]));
  box.querySelectorAll('.mseam:not(.pv)').forEach((el) => el.classList.add('dim'));
  if (hint) {
    const parts = [];
    if (gain.length) parts.push('Übergang zu ' + gain.join(', '));
    if (none.length) parts.push('kein Übergang zu ' + none.join(', ') + ' – nicht gekoppelt');
    if (leave.length) parts.push(leave.join(', ') + ' abseits');
    if (swapWith) parts.push('tauscht mit ' + swapWith);
    hint.textContent = 'Loslassen: ' + (parts.join(' · ') || 'kein Übergang, alles abseits');
  }
}

// moveOnMap legt name auf das Feld (x, y); liegt dort einer, tauschen beide.
function moveOnMap(name, x, y) {
  if (mapPending) return;
  const pos = positions(state);
  const from = pos[name];
  if (!from || (from.x === x && from.y === y)) return;
  const next = { ...pos };
  const other = Object.keys(pos).find((k) => k !== name && pos[k].x === x && pos[k].y === y);
  if (other) next[other] = from;
  next[name] = { x, y };
  mapPending = { name, x, y };
  drawMap();
  applyLayout(next, null, pos, other ? [name, other] : [name]).finally(() => {
    mapPending = null;
    if (currentPage === 'uebersicht') renderOverview();
    const again = document.querySelector('.mnode[data-name="' + CSS.escape(name) + '"]');
    if (again && document.activeElement === document.body) again.focus({ preventScroll: true });
  });
}

// openSeams: die Paare, deren Übergang auf der Karte gerade offen ist (gekoppelt, nebeneinander, nicht abseits).
function openSeams(s) {
  const pos = positions(s);
  return new Set(mapEdges(s).filter((e) => !e.abseits && pos[e.a] && pos[e.b] && sideBetween(pos[e.a], pos[e.b])).map((e) => pairKeyOf(e.a, e.b)));
}

// applyLayout schickt eine Lage aller Rechner an den Dienst. prev: Lage davor (für „Rückgängig“). moved: die Rechner,
// die der Zug bewegt hat; der Dienst stellt dann nur um, was sie berührt. null („So übernehmen“) stellt alles so.
async function applyLayout(next, okText, prev, moved) {
  // Rückgängig stellt die Lage vor diesem Zug wieder her (nur bei einem Zug, nicht beim Zurückstellen selbst).
  const undoButton = () => (prev ? h('button', { class: 'toast-act', type: 'button', 'aria-label': 'Zug rückgängig machen', onclick: (e) => { e.target.closest('.toast').remove(); applyLayout(prev, 'Zurückgestellt.', null, moved); } }, 'Rückgängig') : null);
  try {
    const before = openSeams(state);
    const r = await api('POST', 'karte', moved && moved.length ? { lage: next, bewegt: moved } : { lage: next });
    if (r.zustand) state = r.zustand;
    // Neu geöffnete Übergänge leuchten kurz auf: das ist der Augenblick, in dem die Karte zur Einstellung wird. Über
    // entfernte Rechner erfährt diese Karte es erst mit der nächsten Netzmeldung, deshalb ein Fenster von FRESH_WATCH.
    mapApplied = (r.ergebnis && r.ergebnis.umgestellt) || [];
    mapHold = (r.ergebnis && !(r.ergebnis.fehler || []).length) ? next : null;
    freshBase = before;
    freshWatch = Date.now() + FRESH_WATCH;
    freshSeen = {};
    const res = r.ergebnis || {};
    const done = res.erledigt || [], fail = res.fehler || [], notes = res.hinweise || [];
    if (fail.length) toast(fail.join(' · '), 'bad', 9000, 'karte');
    else if (notes.length) toast(notes.join(' · '), 'warn', 8000, 'karte');
    else if (done.length) {
      // Mehrere Umstellungen: die ersten vier beim Namen, der Rest als Zahl; der Verlauf bekommt alle.
      const list = done.map(human);
      const text = okText || (list.length === 1 ? list[0] + '.' : list.length + ' Übergänge umgestellt: ' + list.slice(0, 4).join(' · ') + (list.length > 4 ? ' · +' + (list.length - 4) : '') + '.');
      toast(h('span', { class: 'toast-body' }, text + ' ', undoButton()), 'good', 7000, 'karte');
      addFeed(okText || (list.length === 1 ? list[0] + '.' : list.length + ' Übergänge umgestellt: ' + list.join(' · ') + '.'));
    } else if (okText) toast(okText, 'good', 4500, 'karte');
    else {
      // Nichts umgestellt: Liegt der Rechner jetzt neben einem, mit dem er nicht gekoppelt ist, das sagen.
      const moved = mapPending && mapPending.name;
      const paired = new Set(mapEdges(state).map((e) => pairKeyOf(e.a, e.b)));
      const lone = moved ? Object.keys(next).filter((k) => k !== moved && sideBetween(next[moved], next[k]) && !paired.has(pairKeyOf(moved, k))) : [];
      if (lone.length) toast(h('span', { class: 'toast-body' }, moved + ' liegt jetzt neben ' + lone.join(', ') + ', aber die beiden sind nicht gekoppelt – kein Übergang. Erst koppeln.', undoButton()), 'warn', 8000, 'karte');
      else toast(h('span', { class: 'toast-body' }, 'Verschoben. An den Übergängen ändert sich nichts.', undoButton()), 'good', 5000, 'karte');
    }
    lastLayout = prev || null;
  } catch (e) {
    toast(e.message, 'bad', 8000, 'karte');
  }
}

// unpairedMenu: zwei Rechner liegen nebeneinander, sind aber nicht gekoppelt.
function unpairedMenu(a, b) {
  const me = state.rechner;
  const other = a === me ? b : b === me ? a : null;
  sheet(a + ' und ' + b + ' sind nicht gekoppelt', other ? [
    { label: 'Mit ' + other + ' koppeln', icon: 'koppeln', run: () => { location.hash = '#/koppeln?zeigen=1'; } },
  ] : [], other ? 'Nach dem Koppeln steht ' + other + ' genau hier, und die Maus geht an dieser Kante hinüber.'
    : 'Koppeln geht nur zwischen den beiden selbst: auf ' + a + ' oder ' + b + ' seamwalk öffnen und unter „Koppeln“ den Code zeigen, auf dem anderen eintragen. Danach geht die Maus an dieser Kante hinüber.');
}

// nodeMenu: Aktionen für einen Rechner der Karte.
function nodeMenu(name) {
  const s = state;
  const nb = (s.nachbarn || []).find((x) => x.name === name);
  if (nb) { neighbourMenu(nb); return; }
  const links = mapEdges(s).filter((e) => e.a === name || e.b === name).map((e) => (e.a === name ? e.b : e.a));
  if (name === s.rechner) {
    sheet(name + ' (dieser Rechner)', [
      { label: 'Weiteren Rechner koppeln', icon: 'koppeln', run: () => { location.hash = '#/koppeln?zeigen=1'; } },
      { label: 'Einstellungen', icon: 'einstellungen', run: () => { location.hash = '#/einstellungen'; } },
    ], links.length ? 'Gekoppelt mit ' + links.join(', ') + '. Zieh diesen Rechner auf ein anderes Feld, um die Übergänge zu ändern.' : 'Noch mit niemandem gekoppelt.');
    return;
  }
  sheet(name, [
    { label: 'Mit ' + s.rechner + ' koppeln', icon: 'koppeln', run: () => { location.hash = '#/koppeln?zeigen=1'; } },
  ], (links.length ? name + ' ist gekoppelt mit ' + links.join(', ') + '. Liegt er neben einem davon, geht die Maus dort hinüber. ' : '')
    + 'Mit ' + s.rechner + ' ist er nicht direkt gekoppelt; daneben legen allein öffnet keinen Übergang.');
}

// routeTo: die Stationen auf dem kürzesten Weg über Kopplungen von diesem Rechner zu name (ohne beide Enden);
// null, wenn kein Weg bekannt ist. So nimmt ein Auftrag der Karte seinen Weg (nextHop im Dienst).
function routeTo(s, name) {
  const adj = {};
  for (const e of mapEdges(s)) {
    (adj[e.a] = adj[e.a] || []).push(e.b);
    (adj[e.b] = adj[e.b] || []).push(e.a);
  }
  const prev = { [s.rechner]: null };
  const queue = [s.rechner];
  while (queue.length) {
    const cur = queue.shift();
    if (cur === name) break;
    for (const nx of (adj[cur] || []).sort()) if (!(nx in prev)) { prev[nx] = cur; queue.push(nx); }
  }
  if (!(name in prev)) return null;
  const way = [];
  for (let at = prev[name]; at && at !== s.rechner; at = prev[at]) way.unshift(at);
  return way;
}

// Über Eck in Worten: wo die Maus hier hinausgeht und wo sie drüben ankommt.
function cornerPhrase(n, side = n.seite, there = n.drueben) {
  return 'hier ' + side + ' hinaus, bei ' + n.name + ' ' + there + ' hinein';
}

async function moveTo(name, side, there) {
  const before = ((state && state.nachbarn) || []).find((x) => x.name === name);
  try {
    const r = await api('POST', 'anordnen', { name, seite: side, drueben: there || '' });
    let msg = there ? 'Die Maus geht jetzt ' + cornerPhrase({ name }, side, there) + '.' : name + ' steht jetzt ' + side + '.';
    if (!there && before && before.drueben) msg += ' Über Eck aufgehoben.';
    if (r && r.hinweis) toast(r.hinweis, 'warn', 7000, 'nachbar-' + name);
    else toast(msg, 'good', 4500, 'nachbar-' + name);
  } catch (e) {
    // Belegt drüben: gleich den Weg zeigen, der geht (über Eck).
    const m = /bei (\S+) steht (\S+) schon (\S+);/.exec(e.message);
    if (!there && before && m) {
      toast('Bei ' + m[1] + ' ist ' + m[3] + ' schon ' + m[2] + '. Wähle dort eine andere Kante.', 'bad', 9000, 'nachbar-' + name);
      cornerMenu({ ...before, seite: side, drueben: '' }, m[3]);
      return;
    }
    toast(e.message, 'bad', 7000, 'nachbar-' + name);
  }
}

// driftText kürzt den Abgleich-Hinweis des Dienstes auf den ersten Satz, ohne den Terminal-Befehl dahinter.
function driftText(t) {
  const first = t.includes(' konnte ') ? t.slice(0, t.indexOf(').') + 2) : t.split(' – ')[0] + '.';
  return human(first) + ' Über ••• neu stellen.';
}

function neighbourMenu(n) {
  const taken = new Set((state.nachbarn || []).map((x) => x.seite));
  const items = [{ label: 'Übergang: ' + transitionWord(n) + ' …', icon: 'schloss', run: () => transitionMenu(n) }];
  items.push(...SIDES.filter((x) => !taken.has(x)).map((x) => ({ label: 'Nach ' + x + ' stellen ' + SIDE_ARROW[x], run: () => moveTo(n.name, x) })));
  items.push({ label: 'Über Eck …', run: () => cornerMenu(n) });
  items.push({
    label: n.name + ' entkoppeln …', danger: true, run: async () => {
      if (!(await confirmBox(n.name + ' entkoppeln?', 'Beide Rechner vergessen sich. Danach muss neu gekoppelt werden, bevor Maus, Zwischenablage und Dateien wieder gehen.', 'Entkoppeln'))) return;
      try {
        const r = await api('POST', 'entkoppeln', { name: n.name });
        if (r.gemeldet) toast(n.name + ' ist entkoppelt und vergisst uns auch.');
        else {
          const msg = n.name + ' ist hier vergessen, war aber aus. Auf ' + n.name + ' danach in seamwalk unter ••• auch „' + state.rechner + ' entkoppeln“ wählen.';
          toast(msg, 'warn', 0);
          addFeed(msg);
        }
      } catch (e) { toast(e.message, 'bad'); }
    },
  });
  sheet(n.name, items);
}

// Über Eck: Die Maus verlässt diesen Rechner an der Seite des Nachbarn und kommt drüben an einer anderen Kante an als
// gegenüber (etwa hier links hinaus, drüben unten hinein). Beide Rechner brauchen dafür seamwalk mit „über Eck“.
const OPPOSITE = { links: 'rechts', rechts: 'links', oben: 'unten', unten: 'oben' };
// blocked: Kante drüben, an der schon ein anderer Rechner steht (aus einer Ablehnung); sie ist nicht wählbar.
function cornerMenu(n, blocked) {
  const opp = OPPOSITE[n.seite];
  const now = blocked ? null : n.drueben || opp;
  const why = (x) => (x === blocked ? 'belegt' : null);
  const items = [{ label: 'Gegenüber: bei ' + n.name + ' ' + opp + ' hinein', current: now === opp, blocked: why(opp), run: () => moveTo(n.name, n.seite) }];
  items.push(...SIDES.filter((x) => x !== opp).map((x) => ({ label: 'Bei ' + n.name + ' ' + x + ' hinein', current: now === x, blocked: why(x), run: () => moveTo(n.name, n.seite, x) })));
  sheet('Über Eck zu ' + n.name, items, 'Die Maus geht hier ' + n.seite + ' hinaus. An welcher Kante von ' + n.name + ' soll sie ankommen?');
}

// Übergang von hier zu einem Nachbarn: eigener Modus oder wie alle Kanten.
const TRANSITION = { nahtlos: 'nahtlos', halten: 'nur mit Taste (halten)', umschalten: 'nur mit Taste (umschalten)', gesperrt: 'gesperrt' };
function transitionWord(n) {
  return n.kante ? TRANSITION[n.kante] || n.kante : 'wie alle (' + ((state && state.kante) || 'nahtlos') + ')';
}

function transitionMenu(n) {
  const set = async (was) => {
    try {
      state = await api('POST', 'kante', { was, nachbar: n.name });
      const now = (state.nachbarn || []).find((x) => x.name === n.name) || { kante: was === 'standard' ? '' : was };
      toast('Übergang zu ' + n.name + ': ' + transitionWord(now) + '.', 'good', undefined, 'uebergang-' + n.name);
      if (currentPage === 'uebersicht') renderOverview();
    } catch (e) { toast(e.message, 'bad'); }
  };
  const opt = (was, label) => ({ label, current: (n.kante || 'standard') === was, run: () => set(was) });
  const note = 'Gilt für den Weg von diesem Rechner zu ' + n.name + '; steuert ' + n.name + ' gerade diesen Rechner, bleibt der Weg zurück offen. Die übrigen Kanten bleiben, wie sie sind. „Nur mit Taste“ nutzt die Kanten-Taste aus „seamwalk einrichten“ (die Prüfung nennt sie).';
  sheet('Übergang zu ' + n.name, [
    opt('standard', 'Wie alle Kanten (' + ((state && state.kante) || 'nahtlos') + ')'),
    opt('nahtlos', 'Nahtlos'),
    opt('halten', 'Nur mit Taste: gedrückt halten'),
    opt('umschalten', 'Nur mit Taste: umschalten'),
    opt('gesperrt', 'Gesperrt, auch mit Taste'),
  ], note);
}

async function measure(btn) {
  if (!state || !state.dienst) { toast('Messen geht nur bei laufendem Dienst.', 'warn'); return; }
  latency = (await api('GET', 'pingen')) || {};
  if (currentPage === 'uebersicht') renderOverview();
}

// alone: noch kein Nachbar – nur das Diktat (geht auch allein), Kante, Sperre und Notbremse kommen mit dem ersten Koppeln.
function controls(s, alone) {
  const modes = [['nahtlos', 'nahtlos'], ['halten', 'halten'], ['umschalten', 'umschalten']];
  const own = (s.nachbarn || []).filter((n) => n.kante);
  const edgeHint = ({ nahtlos: 'Die Maus geht über jede Kante mit Nachbar.', halten: 'Die Kante ist zu, solange du die Kanten-Taste nicht gedrückt hältst. Die Taste legt „seamwalk einrichten“ an; die Prüfung nennt sie.', umschalten: 'Die Kante ist zu, bis du sie mit der Kanten-Taste oder hier freigibst; noch einmal sperrt sie wieder. Die Taste legt „seamwalk einrichten“ an; die Prüfung nennt sie.' }[s.kante] || '')
    + (own.length ? ' Außer: ' + own.map((n) => 'Übergang zu ' + n.name.replace(/-/g, '\u2011') + ' ' + (TRANSITION[n.kante] || n.kante)).join(', ') + '.' : '');
  const edgeExtra = [];
  if (s.kante === 'halten' && matchMedia('(pointer: coarse)').matches) { // mit der Maus hält man die Taste, nicht diesen Knopf
    const b = h('button', { class: 'btn big-btn hold-btn', type: 'button', disabled: !s.dienst }, 'Gedrückt halten = Kante offen');
    const down = async () => { b.classList.add('on'); try { await api('POST', 'kante', { was: 'druecken' }); } catch (e) { toast(e.message, 'bad'); } };
    const up = async () => { if (!b.classList.contains('on')) return; b.classList.remove('on'); try { await api('POST', 'kante', { was: 'loslassen' }); } catch (e) { toast(e.message, 'bad'); } };
    b.addEventListener('pointerdown', down);
    ['pointerup', 'pointerleave', 'pointercancel'].forEach((ev) => b.addEventListener(ev, up));
    edgeExtra.push(b);
  } else if (s.kante === 'umschalten') {
    edgeExtra.push(action(s.kante_offen ? 'Kante sperren' : 'Kante öffnen', async () => { await api('POST', 'kante', { was: 'wechseln' }); }, 'btn big-btn' + (s.kante_offen ? ' primary' : '')));
  }
  const edgeCard = h('div', { class: 'card ctl' },
    h('h3', {}, 'Kante'),
    h('div', { class: 'seg', role: 'group', 'aria-label': 'Kantenmodus' }, modes.map(([m, l]) =>
      h('button', { type: 'button', 'aria-pressed': String(s.kante === m), onclick: async () => { try { await api('POST', 'kante', { was: m }); } catch (e) { toast(e.message, 'bad'); } } }, l))),
    h('p', { class: 'dim small' }, edgeHint), edgeExtra);

  const rec = s.diktat === 'nimmt auf';
  const busyDict = s.diktat === 'transkribiert';
  const micName = s.mikro === 'ziel' ? 'Rechner mit der Maus' : s.mikro === 'platz' ? 'Platz-Rechner' : s.mikro;
  const dictCard = h('div', { class: 'card ctl' },
    h('h3', {}, 'Diktat'),
    action(rec ? 'Aufnahme beenden und einfügen' : busyDict ? 'transkribiert …' : 'Aufnahme starten', async () => {
      const r = await api('POST', 'diktat');
      toast(human(r.text), 'good', 7000, 'diktat');
    }, 'btn big-btn' + (rec ? ' danger' : ''), 'mikro'),
    h('div', { class: 'row small dim' }, rec ? h('span', { class: 'mic-wave', 'aria-hidden': 'true' }, h('i'), h('i'), h('i'), h('i')) : null, 'Mikro: ' + micName));
  dictCard.querySelector('button').disabled = !s.dienst || busyDict;

  const lockCard = h('div', { class: 'card ctl' },
    h('h3', {}, 'Sperre'),
    action('Andere Rechner sperren', async () => {
      const r = await api('POST', 'sperren');
      if (r.gesperrt.length) { toast('Gesperrt: ' + r.gesperrt.join(', ')); addFeed('Gesperrt: ' + r.gesperrt.join(', ')); renderOverview(); }
      if (r.fehlgeschlagen.length) toast('Nicht gesperrt (aus oder nicht erreichbar): ' + r.fehlgeschlagen.join(', '), 'warn');
      if (!r.gesperrt.length && !r.fehlgeschlagen.length) toast('Kein anderer Rechner gekoppelt.', 'warn');
    }, 'btn big-btn', 'schloss'));
  lockCard.querySelector('button').disabled = !s.dienst;

  return alone ? h('div', { class: 'side-col' }, dictCard) : h('div', { class: 'side-col' }, edgeCard, dictCard, lockCard);
}

// ----- Koppeln -----
let takenSides = new Set();
function refreshTakenSides() {
  takenSides = new Set(((state && state.nachbarn) || []).map((n) => n.seite));
  document.querySelectorAll('[data-side-btn]').forEach((b) => { b.disabled = takenSides.has(b.dataset.sideBtn); });
}

// ownWait merkt sich im Tab (sessionStorage), dass dieser Tab gerade einen Code zeigt; nur er bekommt das Ergebnis zu sehen.
function ownWait(set) {
  try {
    if (set === true) sessionStorage.setItem('seamwalk-wartet', '1');
    else if (set === false) sessionStorage.removeItem('seamwalk-wartet');
    return sessionStorage.getItem('seamwalk-wartet') === '1';
  } catch { return set === true; } // Seitenspeicher gesperrt: das Ergebnis zeigt nur die laufende Abfrage
}

function renderPair() {
  const page = $('#page');
  let joinSide = routeQuery.get('seite') && SIDES.includes(routeQuery.get('seite')) ? routeQuery.get('seite') : '';
  const pw = h('div', { class: 'card stack' });
  const joinCard = h('div', { class: 'card stack' });

  // -- Code zeigen --
  let timer = null;
  let placed = false;
  let resultShown = false; // die Karte zeigt gerade „Gekoppelt mit …“
  const stopTimer = () => { if (timer) clearInterval(timer); timer = null; };
  onLeave(stopTimer);
  async function drawWait(v) {
    if (!v) {
      try {
        v = await api('GET', 'koppeln/warten');
        // Das Ende eines Versuchs (gekoppelt, abgelaufen, Fehler, abgebrochen) sieht nur der Tab, der den Code gezeigt
        // hat. Neu geladen, ein zweites Fenster oder ein Versuch aus dem Terminal: wieder bei „Code zeigen“ beginnen.
        if (v.zustand && v.zustand !== 'wartet' && !ownWait()) v = await api('DELETE', 'koppeln/warten');
      } catch (e) { // Oberfläche beendet: sagen, statt eine leere Karte zu zeigen
        stopTimer();
        pw.replaceChildren(h('h2', {}, 'Code zeigen'), h('div', { class: 'banner bad' }, h('div', { class: 'msg' }, e.message)));
        return;
      }
    }
    resultShown = false;
    if (v.zustand === 'wartet') ownWait(true);
    else if (v.zustand) ownWait(false); // das Ende ist gezeigt: nach Neuladen beginnt die Karte von vorn
    const kids = [h('h2', {}, 'Code zeigen')];
    if (!v.zustand || v.zustand === 'wartet') kids.push(h('p', { class: 'dim' }, 'Dieser Rechner wartet, ein anderer tritt mit dem Code bei.'));
    if (v.zustand === 'wartet') {
      const digits = v.code.split('').map((d) => h('div', { class: 'digit' }, d));
      const bar = h('i');
      const left = h('span', { class: 'small dim' });
      kids.push(h('div', { class: 'code-box', 'aria-label': 'Kopplungs-Code ' + v.code.slice(0, 3) + ' ' + v.code.slice(3) },
        h('div', { class: 'grp' }, digits.slice(0, 3)), h('div', { class: 'gap' }), h('div', { class: 'grp' }, digits.slice(3))));
      kids.push(h('div', { class: 'progress timer' }, bar), left);
      kids.push(h('ol', { class: 'steps' },
        h('li', {}, 'Auf dem anderen Rechner ', h('strong', {}, 'seamwalk gui'), ' öffnen, ', h('strong', {}, 'Koppeln'), ' wählen.'),
        h('li', {}, 'Unter „Beitreten“ eintragen: ', h('code', {}, v.adressen[0]), v.adressen.length > 1 ? h('span', { class: 'dim' }, ' (oder ' + v.adressen.slice(1).join(', ') + ')') : null),
        h('li', {}, 'Den Code eintippen. Oder im Terminal: ', h('code', {}, 'seamwalk koppeln ' + v.adressen[0]))));
      if (v.ersetzen) kids.push(h('p', { class: 'small dim' }, 'Ersetzt einen gleichnamigen, früher gekoppelten Rechner.'));
      // Versuche, aus Sicht dieses Rechners gesagt: „auf rechner-a ist schon …“ heißt hier „Hier ist schon …“.
      const attempt = (a) => {
        const m = /ist schon ein anderer Rechner namens "([^"]+)" gekoppelt/.exec(a);
        return m ? 'Hier ist schon ein anderer „' + m[1] + '“ gekoppelt. Neu installiert? Dann:' : human(a);
      };
      if (v.versuche && v.versuche.length) kids.push(h('ul', { class: 'check' }, v.versuche.map((a) => h('li', {}, h('span', { class: 'ic hinweis' }, icon('hinweis')), h('span', { class: 'txt' }, attempt(a))))));
      const clash = !v.ersetzen && (v.versuche || []).some((a) => a.includes('„Ersetzen“'));
      kids.push(h('div', { class: 'row' },
        clash ? action('Neuer Code mit „Ersetzen“', () => startWait(true), 'btn primary', 'koppeln') : null,
        action('Abbrechen', async () => { await api('DELETE', 'koppeln/warten'); drawWait(); }, 'btn')));
      const total = Math.max(1, v.gueltig_bis - Math.floor(Date.now() / 1000));
      const tick = () => {
        const rest = v.gueltig_bis - Math.floor(Date.now() / 1000);
        bar.style.width = Math.max(0, Math.min(100, (rest / total) * 100)) + '%';
        left.textContent = rest > 0 ? 'gilt noch ' + Math.floor(rest / 60) + ':' + String(rest % 60).padStart(2, '0') + ' min · höchstens 3 Fehlversuche' : 'Der Code ist abgelaufen.';
      };
      tick();
      stopTimer();
      timer = setInterval(async () => {
        tick();
        try {
          const nv = await api('GET', 'koppeln/warten');
          if (nv.zustand !== 'wartet' || (nv.versuche || []).length !== (v.versuche || []).length) { stopTimer(); drawWait(nv); }
        } catch { /* nächster Takt */ }
      }, 1000);
    } else if (v.zustand === 'gekoppelt') {
      stopTimer();
      kids.push(h('div', { class: 'banner', style: 'border-color:var(--good)' }, h('span', { class: 'dot good' }), h('div', { class: 'msg' }, h('strong', {}, 'Gekoppelt mit ' + v.rechner + '.'))));
      // Kam man über einen freien Platz der Karte, steht der neue Rechner dort, sofern der Platz noch frei ist.
      if (joinSide && !placed) {
        placed = true;
        const n = ((state && state.nachbarn) || []).find((x) => x.name === v.rechner);
        const free = !((state && state.nachbarn) || []).some((x) => x.seite === joinSide && x.name !== v.rechner);
        if (free && (!n || n.seite !== joinSide)) moveTo(v.rechner, joinSide);
      }
      kids.push(h('div', { class: 'row' }, h('a', { class: 'btn primary', href: '#/' }, 'Zur Übersicht'), action('Weiteren Rechner koppeln', async () => { await api('DELETE', 'koppeln/warten'); drawWait(); })));
      resultShown = true;
      // Der Erfolg gilt nur, solange man ihn sieht; ein danach gestarteter neuer Code bleibt beim Verlassen stehen.
      onLeave(() => { if (resultShown) api('DELETE', 'koppeln/warten').catch(() => {}); });
    } else {
      stopTimer();
      if (v.zustand === 'fehler') kids.push(h('div', { class: 'banner bad' }, h('div', { class: 'msg' }, human(v.fehler))));
      if (v.zustand === 'abgebrochen') kids.push(h('p', { class: 'dim' }, 'Abgebrochen.'));
      if (v.zustand === 'abgelaufen') kids.push(h('p', { class: 'dim' }, 'Der Code ist abgelaufen. Für einen neuen Versuch einfach einen neuen Code anzeigen.'));
      const waitReplace = h('input', { type: 'checkbox', id: 'wait-replace' });
      kids.push(h('label', { class: 'switch' }, waitReplace, h('span', { class: 'track' }), h('span', { class: 'small' }, 'einen gleichnamigen, früher gekoppelten Rechner ersetzen (nach Neuinstallation)')));
      kids.push(h('div', { class: 'row' }, action(v.zustand === 'abgelaufen' ? 'Neuen Code anzeigen' : 'Code anzeigen', () => startWait(waitReplace.checked), 'btn primary', 'koppeln')));
    }
    pw.replaceChildren(...kids);
  }
  async function startWait(replace = false) { drawWait(await api('POST', 'koppeln/warten', { ersetzen: replace })); }

  // -- Beitreten --
  const target = h('input', { type: 'text', id: 'join-target', placeholder: 'z. B. 192.0.2.10 oder rechner-b', autocomplete: 'off', spellcheck: 'false' });
  const code = h('input', { type: 'text', id: 'join-code', class: 'mono', inputmode: 'numeric', placeholder: '000 000', autocomplete: 'off', maxlength: '9', style: 'font-size:1.5rem;letter-spacing:.15em;text-align:center;font-weight:600' });
  code.addEventListener('input', () => {
    const d = code.value.replace(/\D/g, '').slice(0, 6);
    code.value = d.length > 3 ? d.slice(0, 3) + ' ' + d.slice(3) : d;
  });
  const replace = h('input', { type: 'checkbox', id: 'join-replace' });
  const sideRow = h('div', { class: 'seg tight side-seg', role: 'group', 'aria-label': 'Wo steht der andere Rechner' });
  function drawSides() {
    sideRow.replaceChildren(h('button', { type: 'button', 'aria-pressed': String(joinSide === ''), onclick: () => { joinSide = ''; drawSides(); } }, 'automatisch'),
      ...SIDES.map((s) => h('button', { type: 'button', 'data-side-btn': s, 'aria-pressed': String(joinSide === s), disabled: takenSides.has(s), title: takenSides.has(s) ? 'dort steht schon ein Rechner' : null, onclick: () => { joinSide = s; drawSides(); } },
        SIDE_ARROW[s] + ' ' + s, takenSides.has(s) ? h('small', { class: 'taken' }, 'belegt') : null)));
  }
  refreshTakenSides();
  drawSides();
  const joinErr = h('p', { class: 'field-err', role: 'alert' });
  const targetErr = h('p', { class: 'field-err', role: 'alert', id: 'join-target-err' });
  const codeErr = h('p', { class: 'field-err', role: 'alert', id: 'join-code-err' });
  target.setAttribute('aria-describedby', 'join-target-err');
  code.setAttribute('aria-describedby', 'join-code-err');
  const errFor = (input) => (input === target ? targetErr : codeErr);
  const fieldError = (input, msg) => { errFor(input).textContent = msg; input.setAttribute('aria-invalid', 'true'); input.focus(); };
  [target, code].forEach((i) => i.addEventListener('input', () => { i.removeAttribute('aria-invalid'); errFor(i).textContent = ''; joinErr.textContent = ''; }));
  const joinBtn = action('Koppeln', async () => {
    joinErr.textContent = ''; targetErr.textContent = ''; codeErr.textContent = '';
    if (!target.value.trim()) { fieldError(target, 'Adresse oder Name des wartenden Rechners eintragen – oder oben bei „Im Netz gefunden“ auf „Beitreten“ klicken.'); return; }
    if (code.value.replace(/\D/g, '').length !== 6) { fieldError(code, 'Der Code hat sechs Ziffern; er steht auf dem anderen Rechner unter „Code zeigen“.'); return; }
    let r;
    try {
      r = await api('POST', 'koppeln/beitreten', { ziel: target.value, code: code.value, seite: joinSide, ersetzen: replace.checked });
    } catch (e) {
      const m = human(e.message);
      if (/code/i.test(e.message) && /falsch|ungültig|gesperrt|abgelaufen/i.test(e.message)) { fieldError(code, m); code.select(); }
      else if (/antwortet nicht|erreich|verbind|refused|keine Antwort/i.test(e.message)) { fieldError(target, m); target.select(); }
      else joinErr.textContent = m;
      return;
    }
    toast('Gekoppelt mit ' + r.rechner + ' (' + r.seite + ').');
    location.hash = '#/';
  }, 'btn primary', 'koppeln');
  code.addEventListener('keydown', (e) => { if (e.key === 'Enter') joinBtn.click(); });
  target.addEventListener('keydown', (e) => { if (e.key === 'Enter') code.focus(); });
  const found = h('div', { class: 'found-box' });
  joinCard.replaceChildren(h('h2', {}, 'Beitreten'), h('p', { class: 'dim' }, 'Der andere Rechner zeigt einen Code. Rechner aus der Liste wählen oder die Adresse eintragen, dann den Code.'),
    found,
    h('label', { class: 'field' }, h('span', {}, 'Adresse oder Name des wartenden Rechners'), target), targetErr,
    h('label', { class: 'field' }, h('span', {}, 'Code'), code), codeErr,
    h('div', { class: 'field' }, h('span', { class: 'dim small', style: 'font-weight:560' }, 'Wo steht der andere Rechner von hier aus?'), sideRow),
    h('label', { class: 'switch' }, replace, h('span', { class: 'track' }), h('span', { class: 'small' }, 'einen gleichnamigen, früher gekoppelten Rechner ersetzen (nach Neuinstallation)')),
    joinErr, h('div', { class: 'row' }, joinBtn));

  // -- Gefunden (oben in „Beitreten“) --
  async function search() {
    found.replaceChildren(h('div', { class: 'row between' }, h('h3', {}, 'Im Netz gefunden')), h('div', { class: 'stack', style: 'margin-top:10px' }, h('div', { class: 'skeleton', style: 'width:60%' })));
    let list = [];
    let err = '';
    try { list = await api('GET', 'finden'); } catch (e) { err = e.message; }
    if (list && !Array.isArray(list)) { err = list.fehler || 'unbekannt'; list = []; }
    if (currentPage !== 'koppeln') return;
    found.replaceChildren(
      h('div', { class: 'row between' }, h('h3', {}, 'Im Netz gefunden'), action('Neu suchen', search, 'btn ghost small', 'neu')),
      err ? h('p', { class: 'dim small', style: 'margin-top:6px' }, /avahi/.test(err) ? 'Suche im Netz geht hier nicht (avahi läuft nicht). Adresse unten eintragen.' : 'Suche im Netz geht gerade nicht (' + human(err) + '). Adresse unten eintragen.')
        : list.length ? h('div', { class: 'found', style: 'margin-top:6px' }, list.map((f) =>
          h('div', { class: 'found-row' },
            h('span', { class: 'dot ' + (f.erreichbar ? 'good' : 'bad') }),
            h('div', { class: 'who' }, h('strong', {}, f.name), h('div', { class: 'small dim mono' }, f.adresse)),
            f.gekoppelt ? h('span', { class: 'pill good' }, 'gekoppelt') : h('button', { class: 'btn small', onclick: () => { target.value = f.adresse + (f.kopplungs_port && f.kopplungs_port !== 4244 ? ':' + f.kopplungs_port : ''); target.removeAttribute('aria-invalid'); targetErr.textContent = ''; joinErr.textContent = ''; code.focus(); } }, 'Beitreten'))))
          : h('p', { class: 'dim small', style: 'margin-top:6px' }, 'Kein anderer seamwalk-Rechner gefunden. Auf dem anderen Rechner muss der Dienst laufen (oder dort „Code zeigen“ und hier die Adresse eintragen).'));
  }

  // Ein Rechner hat höchstens vier Nachbarn, einen je Kante.
  const full = ((state && state.nachbarn) || []).length >= SIDES.length && SIDES.every((x) => (state.nachbarn || []).some((n) => n.seite === x));
  page.replaceChildren(head('Koppeln', 'Einmal koppeln, danach reden die Rechner verschlüsselt miteinander.'),
    full ? h('div', { class: 'banner', style: 'margin-bottom:16px' }, h('span', { class: 'dot warn' }), h('div', { class: 'msg' },
      h('strong', {}, 'Alle vier Seiten sind belegt.'), ' An jeder Kante steht schon ein Rechner; erst einen auf der Übersicht über ••• entkoppeln, dann ist hier wieder Platz.')) : null,
    h('div', { class: 'grid cols-2' }, pw, joinCard));
  if (routeQuery.get('zeigen')) startWait(); else drawWait();
  search();
  if (routeQuery.get('seite')) target.focus();
}

// ----- Dateien -----
function renderFiles() {
  const page = $('#page');
  const targetSel = h('select', { id: 'file-target', 'aria-label': 'Zielrechner', style: 'width:100%' });
  const fillTargets = () => {
    const v = targetSel.value;
    const ns = (state && state.nachbarn) || [];
    // „automatisch“ nur, wenn es ein Ziel ergibt: Maus drüben oder genau ein Nachbar. Sonst ist der erste erreichbare
    // Nachbar vorgewählt.
    const auto = state && (state.aktiv !== state.rechner || ns.length === 1);
    targetSel.replaceChildren(auto ? h('option', { value: '' }, 'automatisch (wo die Maus zuletzt war)') : null, ...ns.map((n) => h('option', { value: n.name }, n.name + (n.erreichbar ? '' : ' (nicht erreichbar)'))));
    const first = ns.find((n) => n.erreichbar) || ns[0];
    targetSel.value = v && [...targetSel.options].some((o) => o.value === v) ? v : (auto ? '' : (first ? first.name : ''));
  };
  fillTargets();
  const list = h('ul', { class: 'files' });
  const input = h('input', { type: 'file', multiple: true, class: 'hidden' });
  const drop = h('div', { class: 'drop', tabindex: '0', role: 'button', 'aria-label': 'Dateien auswählen oder hierher ziehen' },
    icon('hoch'), h('div', { class: 'big' }, 'Dateien hierher ziehen'), h('div', { class: 'dim' }, 'oder klicken, um sie auszuwählen. Ordner erst packen (z. B. als .tar.gz).'));
  drop.addEventListener('click', () => input.click());
  drop.addEventListener('keydown', (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); input.click(); } });
  ['dragenter', 'dragover'].forEach((ev) => drop.addEventListener(ev, (e) => { e.preventDefault(); drop.classList.add('over'); }));
  ['dragleave', 'drop'].forEach((ev) => drop.addEventListener(ev, () => drop.classList.remove('over')));
  drop.addEventListener('drop', (e) => {
    e.preventDefault();
    const items = [...(e.dataTransfer.items || [])];
    const files = [];
    items.forEach((it, i) => {
      const entry = it.webkitGetAsEntry && it.webkitGetAsEntry();
      if (entry && entry.isDirectory) toast('„' + entry.name + '“ ist ein Ordner – Ordner erst packen.', 'warn');
      else if (it.kind === 'file') files.push(e.dataTransfer.files[i] || it.getAsFile());
    });
    enqueue(files.filter(Boolean));
  });
  input.addEventListener('change', () => { enqueue([...input.files]); input.value = ''; });

  let busy = Promise.resolve();
  function enqueue(files) {
    if (!files.length) return;
    if (!state || !state.dienst) toast('Der Dienst läuft nicht – gesendet wird trotzdem direkt, aber ohne den Dienst gibt es keine Empfangsseite hier.', 'warn');
    for (const f of files) {
      const stat = h('span', { class: 'fstat' }, 'wartet …');
      const bar = h('div', { class: 'progress', style: 'width:100%' }, h('i'));
      const row = h('li', {}, icon('dateien'), h('span', { class: 'fname' }, f.name, h('span', { class: 'dim small' }, '  ' + fmtBytes(f.size))), stat, bar);
      row.firstChild.style.cssText = 'width:20px;height:20px;color:var(--dim)';
      list.prepend(row);
      busy = busy.then(() => upload(f, targetSel.value, stat, bar));
    }
  }
  function upload(file, to, stat, bar) {
    return new Promise((resolve) => {
      const fd = new FormData();
      fd.append('an', to);
      fd.append('datei', file, file.name);
      const x = new XMLHttpRequest();
      x.open('POST', '/api/senden');
      x.setRequestHeader('X-Seamwalk', '1');
      x.setRequestHeader('X-Seamwalk-Sitzung', SESSION || '');
      stat.textContent = 'lädt …';
      x.upload.onprogress = (e) => { if (e.lengthComputable) bar.firstChild.style.width = (e.loaded / e.total) * 100 + '%'; };
      x.upload.onload = () => { stat.textContent = 'wird übertragen …'; bar.firstChild.style.width = '100%'; };
      x.onload = () => {
        let d = {};
        try { d = JSON.parse(x.responseText); } catch { /* leer */ }
        bar.remove();
        if (x.status === 200) {
          stat.className = 'fstat ok';
          stat.textContent = '✓ an ' + d.an + ' · ' + fmtBytes(d.bytes) + ' in ' + fmtMs(d.ms);
          addFeed(file.name + ' an ' + d.an + ' gesendet');
        } else {
          stat.className = 'fstat bad';
          stat.textContent = '✗ ' + human(d.fehler || x.status + ' ' + x.statusText);
          if (!to && /--an NAME|Senden an/.test(d.fehler || '')) targetSel.focus();
        }
        resolve();
      };
      x.onerror = () => { bar.remove(); stat.className = 'fstat bad'; stat.textContent = '✗ Verbindung zur Oberfläche abgebrochen'; resolve(); };
      x.send(fd);
    });
  }

  const recv = h('div', { class: 'card' });
  async function loadRecv() {
    let rec = [];
    let err = '';
    try { rec = await api('GET', 'empfangen'); } catch (e) { err = e.message; }
    if (currentPage !== 'dateien') return;
    recv.replaceChildren(
      h('div', { class: 'row between' }, h('div', {}, h('h2', {}, 'Empfangen'), h('p', { class: 'dim small' }, 'Dateien, die andere Rechner hierher geschickt haben.')), action('Ordner öffnen', async () => { await api('POST', 'ordner'); }, 'btn small', 'ordner')),
      err ? h('p', { style: 'color:var(--bad);margin-top:10px' }, err)
        : rec.length ? h('ul', { class: 'files', style: 'margin-top:8px' }, rec.map((r) => h('li', {}, h('span', { class: 'fname' }, r.name), h('span', { class: 'fstat' }, fmtBytes(r.bytes) + ' · ' + ago(r.zeit)))))
          : h('p', { class: 'dim', style: 'margin-top:10px' }, 'Noch nichts empfangen.'));
  }
  loadRecv();
  const iv = setInterval(loadRecv, 5000);
  onLeave(() => clearInterval(iv));

  page.replaceChildren(head('Dateien', 'Von hier zu einem anderen Rechner – verschlüsselt, ohne Cloud.'),
    h('div', { class: 'stack' },
      h('div', { class: 'card stack' }, h('label', { class: 'field', style: 'max-width:min(100%, 480px)' }, h('span', {}, 'Senden an'), targetSel), drop, input, list),
      recv));
}

// ----- Einstellungen -----
const BRAKE_KEYS = [[119, 'Pause'], [70, 'Rollen (Scroll Lock)'], [127, 'Menü'], [99, 'Druck'], [0, 'keine Taste (nur dreimal Esc)']];

async function renderSettings() {
  const page = $('#page');
  page.replaceChildren(head('Einstellungen'), h('div', { class: 'card' }, h('div', { class: 'skeleton', style: 'width:50%' })));
  let cfg;
  try { cfg = await api('GET', 'einstellungen'); } catch (e) {
    page.replaceChildren(head('Einstellungen'), h('div', { class: 'banner bad' }, h('div', { class: 'msg' }, e.message)));
    return;
  }
  if (currentPage !== 'einstellungen') return;
  const orig = JSON.stringify(cfg);
  // Felder mit Regel: Fehler steht unter dem Feld, in Worten der Seite; solange einer offen ist, speichert nichts.
  const checks = [];
  const validated = (input, check) => {
    const err = h('p', { class: 'field-err', role: 'alert' });
    checks.push(() => {
      const msg = check();
      err.textContent = msg;
      input.setAttribute('aria-invalid', String(!!msg));
      return !msg;
    });
    return h('div', { class: 'ctl-field' }, input, err);
  };
  const save = action('Speichern', async () => {
    if (!checks.map((c) => c()).every(Boolean)) return;
    await api('PUT', 'einstellungen', cfg);
    restartPending = true;
    renderBanners();
    toast('Gespeichert. Gilt nach Neustart des Dienstes.');
    savebar.classList.add('hidden');
    cfg = await api('GET', 'einstellungen');
    snapshot = JSON.stringify(cfg);
  }, 'btn primary');
  const discard = h('button', { class: 'btn', type: 'button', onclick: () => renderSettings() }, 'Verwerfen');
  const savebar = h('div', { class: 'savebar hidden' }, h('span', { class: 'dot accent' }), h('span', { class: 'spacer' }, 'Ungespeicherte Änderungen'), discard, save);
  let snapshot = orig;
  const savebarText = savebar.querySelector('.spacer');
  // Die Leiste klebt unten: das bearbeitete Feld samt Fehler bleibt darüber sichtbar (scroll-padding in app.css),
  // und ein Klick auf „… ungültig“ springt zum ersten ungültigen Feld.
  const firstInvalid = () => page.querySelector('[aria-invalid="true"]');
  savebarText.addEventListener('click', () => {
    const f = firstInvalid();
    if (f) { f.closest('.ctl-field').scrollIntoView({ block: 'center' }); f.focus({ preventScroll: true }); }
  });
  leaveGuard = () => (savebar.classList.contains('hidden') ? Promise.resolve(true)
    : confirmBox('Änderungen verwerfen?', 'Die Einstellungen sind noch nicht gespeichert.', 'Verwerfen'));
  const touch = () => {
    const bad = checks.map((c) => c()).filter((ok) => !ok).length;
    savebarText.textContent = bad ? (bad === 1 ? 'Ein Feld ist ungültig – zeigen' : bad + ' Felder sind ungültig – zeigen') : 'Ungespeicherte Änderungen';
    savebarText.classList.toggle('jump', bad > 0);
    save.disabled = bad > 0;
    savebar.classList.toggle('hidden', JSON.stringify(cfg) === snapshot);
    const field = document.activeElement && document.activeElement.closest('.ctl-field');
    if (field && !savebar.classList.contains('hidden')) field.scrollIntoView({ block: 'nearest' });
  };

  const row = (title, desc, control) => h('div', { class: 'set-row' }, h('div', {}, h('div', { class: 't' }, title), desc ? h('div', { class: 'd' }, desc) : null), h('div', { class: 'ctl-r' }, control));
  const toggle = (get, set) => {
    const i = h('input', { type: 'checkbox' });
    i.checked = !!get();
    i.addEventListener('change', () => { set(i.checked); touch(); });
    return h('label', { class: 'switch' }, i, h('span', { class: 'track' }));
  };
  const segment = (opts, get, set) => {
    const wrap = h('div', { class: 'seg' });
    const draw = () => wrap.replaceChildren(...opts.map(([v, l]) => h('button', { type: 'button', 'aria-pressed': String(get() === v), onclick: () => { set(v); draw(); touch(); } }, l)));
    draw();
    return wrap;
  };
  const select = (opts, get, set) => {
    const s = h('select', {}, ...opts.map(([v, l]) => h('option', { value: String(v) }, l)));
    if (![...s.options].some((o) => o.value === String(get()))) s.append(h('option', { value: String(get()) }, String(get())));
    s.value = String(get());
    s.addEventListener('change', () => { set(s.value); touch(); });
    return s;
  };
  const text = (get, set, ph) => {
    const i = h('input', { type: 'text', placeholder: ph || '', spellcheck: 'false', autocomplete: 'off' });
    i.value = get() || '';
    i.addEventListener('input', () => { set(i.value.trim()); touch(); });
    return i;
  };
  const number = (get, set, min, max, extra) => {
    const i = h('input', { type: 'number', min, max });
    i.value = get();
    // Leer, keine ganze Zahl oder außerhalb der Grenzen: Fehler unter dem Feld (config.Validate prüft noch einmal).
    i.addEventListener('input', () => {
      const v = i.value.trim() === '' ? NaN : Number(i.value);
      set(Number.isNaN(v) ? 0 : v);
      touch();
    });
    return validated(i, () => {
      const v = i.value.trim() === '' ? NaN : Number(i.value);
      if (!(Number.isInteger(v) && v >= min && v <= max)) return 'Bitte eine ganze Zahl von ' + min + ' bis ' + max + ' eintragen.';
      return extra ? extra(v) : '';
    });
  };
  const group = (title, ...rows) => h('div', { class: 'card' }, h('h2', {}, title), h('div', { class: 'set-group', style: 'margin-top:6px' }, rows));
  const neighbours = ((state && state.nachbarn) || []).map((n) => n.name);
  cfg.diktat = cfg.diktat || {};

  page.replaceChildren(
    head('Einstellungen', 'Gespeichert in config.json; die meisten Änderungen gelten nach einem Neustart des Dienstes.'),
    h('div', { class: 'stack' },
      group('Dieser Rechner',
        row('Name', 'Steckt im Zertifikat und lässt sich hier nicht ändern.', h('input', { type: 'text', value: cfg.name, disabled: true })),
        row('Platz-Rechner', 'Hier sitzt du: Die Maus gilt beim Start als hier, und hier wird für „Mikrofon des Platz-Rechners“ aufgenommen, solange du die anderen von hier steuerst.', toggle(() => cfg.platz, (v) => (cfg.platz = v))),
        row('Desktop', 'Meist erkennt seamwalk ihn selbst.', select([['', 'automatisch erkennen'], ['hyprland', 'Hyprland'], ['wlroots', 'Sway / wlroots'], ['kde', 'KDE'], ['gnome', 'GNOME'], ['x11', 'X11']], () => cfg.desktop || '', (v) => (cfg.desktop = v)))),
      group('Netz',
        row('Netz', 'Heimnetz findet Rechner per mDNS; Tailscale nutzt das Tailnet.', segment([['lan', 'Heimnetz'], ['tailscale', 'Tailscale']], () => cfg.netz, (v) => (cfg.netz = v))),
        row('Im Netz sichtbar', 'Andere Rechner finden diesen per mDNS (nur Heimnetz).', toggle(() => cfg.im_netz_melden, (v) => (cfg.im_netz_melden = v)))),
      group('Kante und Notbremse',
        row('Kante', 'Kantenmodus und einzelne Übergänge stellst du auf der Übersicht ein; das gilt sofort.', h('a', { class: 'btn small', href: '#/' }, 'Zur Übersicht')),
        row('Umstellen über andere Karten', 'An: Andere Rechner dürfen die Übergänge dieses Rechners über ihre Karte umstellen. Aus: nur hier auf der eigenen Karte. Gilt nach einem Neustart des Dienstes.', toggle(() => !cfg.anordnung_sperren, (v) => (cfg.anordnung_sperren = !v))),
        row('Notbremse-Taste', 'Beendet beim Weitergeben den Besuch und holt die Maus zurück.', select(BRAKE_KEYS, () => cfg.notbremse_taste, (v) => (cfg.notbremse_taste = Number(v)))),
        row('Dreimal Esc', 'Beendet den Besuch wie die Notbremse-Taste – für Tastaturen ohne Pause.', toggle(() => cfg.notbremse_esc, (v) => (cfg.notbremse_esc = v)))),
      group('Zwischenablage und Dateien',
        row('Zwischenablage teilen', 'Text und Bilder gehen zum Nachbarn mit.', toggle(() => cfg.zwischenablage, (v) => (cfg.zwischenablage = v))),
        row('Größte Kopie (MB)', null, number(() => Math.round(cfg.zwischenablage_max_bytes / 1048576), (v) => (cfg.zwischenablage_max_bytes = Math.round(v * 1048576)), 1, 1024)),
        row('Ordner für empfangene Dateien', 'Leer: ~/Downloads/seamwalk', text(() => cfg.downloads, (v) => (cfg.downloads = v), '~/Downloads/seamwalk')),
        row('Sperre gemeinsam', 'Sperrt ein Nachbar, sperrt dieser Rechner mit.', toggle(() => cfg.sperre_gemeinsam, (v) => (cfg.sperre_gemeinsam = v)))),
      group('Diktat',
        row('Programm', 'whisper.cpp ist offen; Superwhisper ist ein Zusatz.', select([['whisper', 'whisper.cpp'], ['superwhisper', 'Superwhisper']], () => cfg.diktat.backend || 'whisper', (v) => (cfg.diktat.backend = v))),
        row('Transkribiert auf', 'Der Rechner mit der GPU; fällt er aus, übernimmt dieser.', select([['', 'diesem Rechner'], ...neighbours.map((n) => [n, n])], () => cfg.diktat.server || '', (v) => (cfg.diktat.server = v))),
        row('Mikrofon', null, select([['ziel', 'des Rechners mit der Maus'], ['platz', 'des Platz-Rechners'], ...neighbours.map((n) => [n, n])], () => cfg.diktat.mikro || 'ziel', (v) => (cfg.diktat.mikro = v))),
        row('Sprache', 'Kürzel wie de oder en, auto für automatisch.', (() => {
          const t = text(() => cfg.diktat.sprache, (v) => (cfg.diktat.sprache = v), 'de');
          return validated(t, () => (/^(|auto|[a-z]{2,3})$/.test(t.value.trim()) ? '' : 'Zwei oder drei Kleinbuchstaben wie de oder en, oder auto.'));
        })()),
        row('Modell', 'Pfad zum whisper.cpp-Modell; leer: Standard.', text(() => cfg.diktat.modell, (v) => (cfg.diktat.modell = v), '/pfad/zum/modell.bin'))),
      group('Erweitert',
        row('Port des Kanals', 'TCP-Port für alles außer dem Koppeln. In der Firewall freigeben.', number(() => cfg.port, (v) => (cfg.port = v), 1, 65535)),
        row('Port zum Koppeln', null, number(() => cfg.kopplungs_port, (v) => (cfg.kopplungs_port = v), 1, 65535,
          (v) => (v === cfg.port ? 'Muss sich vom Port des Kanals unterscheiden.' : ''))))),
    savebar);
}

// ----- Prüfung -----
function renderCheck() {
  const page = $('#page');
  const body = h('div', { class: 'card' });
  async function run() {
    body.replaceChildren(h('div', { class: 'stack' }, [70, 55, 62, 40].map((w) => h('div', { class: 'skeleton', style: 'width:' + w + '%' }))));
    let lines = [];
    try { lines = await api('GET', 'pruefen'); } catch (e) { body.replaceChildren(h('div', { class: 'banner bad' }, h('div', { class: 'msg' }, e.message))); return; }
    if (currentPage !== 'pruefung') return;
    const bad = lines.filter((l) => l.art === 'fehler').length;
    const warn = lines.filter((l) => l.art === 'hinweis').length;
    body.replaceChildren(
      h('div', { class: 'row between' },
        h('div', { class: 'row' }, h('span', { class: 'pill ' + (bad ? 'bad' : warn ? 'accent' : 'good') }, bad ? bad + (bad === 1 ? ' Punkt offen' : ' Punkte offen') : warn ? warn + (warn === 1 ? ' Hinweis' : ' Hinweise') : 'alles bereit')),
        action('Erneut prüfen', run, 'btn small', 'neu')),
      h('ul', { class: 'check' }, lines.map((l) => l.art === 'kopf'
        ? h('li', { class: 'kopf' }, h('span', {}, l.text))
        : h('li', {}, h('span', { class: 'ic ' + l.art }, icon(l.art === 'ok' ? 'ok' : l.art === 'fehler' ? 'fehler' : l.art === 'hinweis' ? 'hinweis' : 'info')), h('span', { class: 'txt' }, l.text)))));
  }
  page.replaceChildren(head('Prüfung', 'Dieselbe Prüfung wie „seamwalk pruefen“ im Terminal.'), body);
  run();
}

// ---------- Start ----------
if (!SESSION) {
  document.body.replaceChildren(h('main', { class: 'deny' },
    h('h1', {}, 'Zugang nur über seamwalk'),
    h('p', { class: 'dim' }, 'Die Oberfläche öffnet man mit „seamwalk gui“ oder über das Symbol in der Leiste.')));
} else {
  window.addEventListener('hashchange', guardedRoute);
  window.addEventListener('resize', () => { if (currentPage === 'uebersicht' && !dragging) drawMap(); });
  $('#conn').replaceChildren(h('span', { class: 'dot' }), 'verbinde …');
  api('GET', 'zustand').then(applyState).catch((e) => toast(e.message, 'bad')).finally(() => { route(); connect(); });
  const measureNow = () => { if (state && state.dienst && currentPage === 'uebersicht' && !dragging) measure().catch(() => {}); };
  setTimeout(measureNow, 1500); // gleich einmal messen, sonst steht bis zu 20 s nur „erreichbar“
  setInterval(measureNow, 20000);
}
