'use strict';
const key = location.hash.slice(1);
const $ = id => document.getElementById(id);
const S = { sites: [], jobs: [], edits: [], settings: {}, site: null };

const ICONS = {
  folder: 'M2.5 5.5a1 1 0 0 1 1-1h4l2 2h7a1 1 0 0 1 1 1v8a1 1 0 0 1-1 1h-13a1 1 0 0 1-1-1z',
  file: 'M5 2.5h6.5L15.5 6.5v11H5zM11.5 2.5v4h4', drive: 'M3 6h14v8H3zM6 11h.01M9 11h5',
  home: 'M3 9.5 10 3.5l7 6M5 8v8.5h10V8', up: 'M10 16V4M5 9l5-5 5 5', refresh: 'M16 10a6 6 0 1 1-2-4.5M16 3v3.5h-3.5', plus: 'M10 4v12M4 10h12',
  newdir: 'M2.5 5.5a1 1 0 0 1 1-1h4l2 2h7a1 1 0 0 1 1 1v8a1 1 0 0 1-1 1h-13a1 1 0 0 1-1-1zM10 9v5M7.5 11.5h5',
  right: 'M4 10h12M11 5l5 5-5 5', left: 'M16 10H4M9 5l-5 5 5 5', server: 'M3.5 4h13v5h-13zM3.5 11h13v5h-13zM6.5 6.5h.01M6.5 13.5h.01',
  image: 'M3.5 4h13v12h-13zM3.5 13.5l4-4 3 3 2-2 4 4M12.5 7.5h.01', code: 'M7 6l-4 4 4 4M13 6l4 4-4 4',
  media: 'M4 4h12v12H4zM8.5 7.5l4 2.5-4 2.5z', zip: 'M4 5.5h12v11H4zM3 3h14v2.5H3zM8.5 9h3', text: 'M5 2.5h10v15H5zM7.5 6.5h5M7.5 9.5h5M7.5 12.5h3',
  chev: 'M8 5l5 5-5 5', more: 'M5 10h.01M10 10h.01M15 10h.01', close: 'M5 5l10 10M15 5L5 15', sortUp: 'M6 12l4-4 4 4', sortDown: 'M6 8l4 4 4-4', trash: 'M4 6h12M8 6V4h4v2M6 6l.7 10h6.6L14 6',
  gear: 'M4 6h7M15 6h1M4 14h1M9 14h7M13 4v4M7 12v4', pen: 'M4 16l1-4 8.5-8.5 3 3L8 15z', down: 'M5 8l5 5 5-5', rocket: 'M10 17V7M6 11l4-4 4 4M4 3h12',
};
const NS = 'http://www.w3.org/2000/svg';
function icon(name) {
  const s = document.createElementNS(NS, 'svg'), p = document.createElementNS(NS, 'path');
  s.setAttribute('viewBox', '0 0 20 20'); s.setAttribute('aria-hidden', 'true');
  p.setAttribute('d', ICONS[name]); s.append(p); return s;
}
function el(tag, props, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (k in e && k !== 'list') e[k] = v; else e.setAttribute(k, v);
  }
  e.append(...kids.filter(k => k != null)); return e;
}
const btn = (label, ic, onclick, className = '') => el('button', { type: 'button', onclick, className }, ic && icon(ic), label);
const ibtn = (label, ic, onclick) => el('button', { type: 'button', onclick, className: 'icon', title: label, 'aria-label': label }, icon(ic));
async function api(route, body) {
  let r;
  try {
    r = await fetch('/api/' + route, { method: 'POST', headers: { 'X-Blitz-Key': key }, body: JSON.stringify(body || {}) });
  } catch { throw new Error("l'application ne répond plus"); }
  if (!r.ok) throw new Error('erreur interne ' + r.status);
  const d = await r.json();
  if (d.error) throw new Error(d.error);
  return d;
}
function toast(text, bad) {
  const t = el('div', { className: 'toast' + (bad ? ' bad' : ''), role: bad ? 'alert' : 'status' }, el('span', { textContent: shown(text) }));
  const x = ibtn('Fermer ce message', 'close', () => t.remove()); t.append(x); $('toasts').append(t);
  let timer; const go = () => { timer = setTimeout(() => t.remove(), bad ? 9000 : 3500); };
  t.onpointerenter = t.onfocusin = () => clearTimeout(timer); t.onpointerleave = t.onfocusout = go; go();
}
const TYPES = Object.create(null);
for (const [k, v] of Object.entries({
  image: 'png jpg jpeg gif webp svg avif ico bmp heic tif psd', media: 'mp4 mkv mov avi webm mp3 wav flac ogg m4a', zip: 'zip gz tar 7z rar tgz xz bz2 iso jar',
  code: 'js ts jsx tsx mjs cjs php py go rs rb java c h cpp cs sh ps1 bat html htm css scss sass less vue svelte sql lua swift kt json yml yaml toml xml env ini conf cfg',
  text: 'txt md log pdf doc docx odt rtf csv xls xlsx ods ppt pptx',
})) for (const x of v.split(' ')) TYPES[x] = k;
const typeIcon = f => f.kind === 'drive' ? 'drive' : f.dir ? 'folder' : TYPES[f.name.split('.').pop().toLowerCase()] || 'file';
const oops = e => toast(cap(e.message), true);
const shown = s => s.replace(/[\u0000-\u001f\u007f-\u009f\u200b-\u200f\u2028-\u202e\u2060-\u2069\ufeff]/g, '�');
const cap = s => s.charAt(0).toUpperCase() + s.slice(1);
function size(n) {
  if (n < 1024) return n + ' o';
  let i = -1; do { n /= 1024; i++; } while (n >= 1024 && i < 3);
  return n.toLocaleString('fr', { maximumFractionDigits: n < 10 ? 1 : 0 }) + ' ' + ['Ko', 'Mo', 'Go', 'To'][i];
}
const dfmt = new Intl.DateTimeFormat('fr', { day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit' });
const date = t => Math.abs(t) < 8e12 ? dfmt.format(t * 1000).replace(',', '') : '';
function dur(s) {
  s = Math.round(s);
  return s < 60 ? s + ' s' : s < 3600 ? Math.floor(s / 60) + ' min ' + s % 60 + ' s' : Math.floor(s / 3600) + ' h ' + Math.floor(s % 3600 / 60) + ' min';
}
const plural = (n, w) => n + ' ' + w + (n > 1 ? 's' : '');

function dialog({ title, body = [], ok = 'OK', danger, cancel = 'Annuler', extra = [], run }) {
  return new Promise(done => {
    const err = el('div', { className: 'err', role: 'alert' });
    const okB = el('button', { type: 'submit', className: danger ? 'destroy' : 'primary', textContent: ok });
    let result = null;
    const d = el('dialog', {});
    const finish = v => { result = v; d.close(); };
    const form = el('form', {
      onsubmit: async e => {
        e.preventDefault(); err.textContent = ''; okB.disabled = true;
        try { finish(run ? await run() : true); } catch (x) { err.textContent = cap(x.message); }
        okB.disabled = false;
      },
    }, el('h2', { textContent: title }), ...body, err,
      el('div', { className: 'btns' }, ...extra.map(([l, v, c]) => btn(l, null, () => finish(v), c || '')), el('span', { className: 'grow' }),
        cancel && btn(cancel, null, () => finish(null)), okB));
    d.append(form); d.onclose = () => { d.remove(); done(result); };
    document.body.append(d); d.showModal();
    const f = d.querySelector('input:not([type=checkbox])'); if (f) { f.focus(); f.select(); } else (danger && cancel ? okB.previousSibling : okB).focus();
  });
}
const field = (label, input, hint) => el('label', { className: 'field' }, el('span', { textContent: label }), input, hint && el('small', { textContent: hint }));
const p = t => el('p', { textContent: t });
async function askName(title, value, ok) {
  const i = el('input', { value, spellcheck: false, 'aria-label': 'Nom' });
  setTimeout(() => { const dot = value.lastIndexOf('.'); if (dot > 0) i.setSelectionRange(0, dot); });
  return dialog({ title, body: [i], ok, run: () => { if (!i.value.trim()) throw new Error('écris un nom'); return i.value.trim(); } });
}

function menu(x, y, items) {
  const m = $('menu');
  m.replaceChildren(...items.filter(Boolean).map(i => i === '-' ? el('hr') : el('button', {
    type: 'button', role: 'menuitem', className: i[2] || '', onclick: () => { hideMenu(); i[1](); },
  }, el('span', { textContent: i[0] }), i[3] && el('kbd', { textContent: i[3] }))));
  menuFrom = document.activeElement;
  m.hidden = false;
  m.style.left = Math.min(x, innerWidth - m.offsetWidth - 6) + 'px';
  m.style.top = Math.max(6, Math.min(y, innerHeight - m.offsetHeight - 6)) + 'px';
  m.querySelector('button').focus();
}
let menuFrom;
const hideMenu = () => { if ($('menu').hidden) return; $('menu').hidden = true; menuFrom?.focus?.(); };
addEventListener('pointerdown', e => { if (!$('menu').contains(e.target)) hideMenu(); });
addEventListener('blur', hideMenu);
$('menu').onkeydown = e => {
  const b = [...$('menu').querySelectorAll('button')], i = b.indexOf(document.activeElement);
  if (e.key === 'Escape') hideMenu();
  else if (e.key === 'ArrowDown') b[(i + 1) % b.length].focus();
  else if (e.key === 'ArrowUp') b[(i - 1 + b.length) % b.length].focus();
  else return;
  e.preventDefault();
};
addEventListener('contextmenu', e => { if (!e.target.closest('input,pre,code')) e.preventDefault(); });

const ROW = 29;
let dragging = null;

class Pane {
  constructor(id) {
    this.remote = id === 'remote'; this.path = ''; this.files = []; this.view = []; this.places = null;
    this.sel = new Set(); this.cur = -1; this.anchor = 0; this.sort = ['name', 1]; this.seq = 0; this.error = '';
    const r = this.root = $(id);
    this.pathIn = el('input', { className: 'path', spellcheck: false, 'aria-label': 'Dossier affiché', hidden: true,
      onkeydown: e => { if (e.key === 'Enter') this.open(this.remote && this.pathIn.value.trim() === '~' ? '' : this.pathIn.value).then(() => { this.editPath(false); this.list.focus(); }); else if (e.key === 'Escape') { this.editPath(false); this.list.focus(); } },
      onblur: () => this.editPath(false) });
    this.crumbs = el('nav', { className: 'crumbs', 'aria-label': 'Chemin', title: 'Clique dans le vide ou fais Ctrl+L pour saisir un chemin', onclick: e => { if (e.target === this.crumbs) this.editPath(true); } });
    this.find = el('input', { className: 'find', placeholder: 'Filtrer', 'aria-label': 'Filtrer les fichiers', oninput: () => { this.sel.clear(); this.draw(); } });
    this.upB = ibtn('Dossier parent', 'up', () => this.goUp());
    this.mk = ibtn('Nouveau dossier', 'newdir', () => this.mkdir()); this.more = ibtn('Autres actions sur la sélection', 'more', () => { const r = this.more.getBoundingClientRect(); this.actions(r.left, r.top - 8, this.picked()); });
    this.bin = ibtn('Supprimer (Suppr)', 'trash', () => this.del());
    this.list = el('div', { className: 'list', tabIndex: 0, role: 'listbox', 'aria-multiselectable': 'true', 'aria-label': this.remote ? 'Fichiers du serveur' : 'Fichiers de ce PC' });
    this.info = el('span'); this.go = this.remote
      ? btn('Télécharger', 'left', () => this.transfer(), 'primary') : btn('Envoyer', 'right', () => this.transfer(), 'primary');
    this.heads = {}; const col = (k, l) => this.heads[k] = el('button', { type: 'button', textContent: l, onclick: () => { this.sort = [k, this.sort[0] === k ? -this.sort[1] : 1]; this.draw(); } });
    r.append(el('div', { className: 'bar' }, el('strong', { textContent: this.remote ? 'Serveur' : 'Ce PC' }), this.upB, this.remote ? ibtn('Dossier de départ', 'home', () => this.open('')) : null, this.crumbs, this.pathIn,
      ibtn('Actualiser', 'refresh', () => this.load()), this.mk, this.find),
      el('div', { className: 'cols' }, col('name', 'Nom'), col('size', 'Taille'), col('mtime', 'Modifié')), this.list,
      el('div', { className: 'foot' }, this.info, this.bin, this.more, this.go), el('div', { className: 'hint', 'aria-hidden': 'true' }));
    this.list.onscroll = () => this.rows();
    this.list.onkeydown = e => this.keyed(e);
    this.list.onpointerdown = e => this.pointed(e);
    this.list.ondblclick = e => { const i = this.at(e); if (i >= 0) this.enter(this.view[i]); };
    this.list.oncontextmenu = e => this.context(e);
    new ResizeObserver(() => { this.rows(); this.fitPath(); }).observe(this.list);
    this.dnd();
  }
  editPath(on) {
    if (this.pathIn.hidden === !on) return;
    this.pathIn.hidden = !on; this.crumbs.hidden = on;
    if (on) { this.pathIn.value = this.path || this.failed || ''; this.pathIn.focus(); this.pathIn.select(); } else this.fitPath();
  }
  drawPath() {
    const steps = [], s = this.remote ? '/' : '\\', path = this.ok ? this.path : this.failed || '';
    if (this.remote) steps.push(['Racine', '/']); else steps.push(['Emplacements', '']);
    let at = this.remote ? '' : path.startsWith('\\\\') ? '\\\\' : '';
    for (const part of path.split(s).filter(Boolean)) {
      at += (this.remote ? '/' : at && !at.endsWith(s) ? s : '') + part;
      steps.push([part, !this.remote && /^[a-z]:$/i.test(at) ? at + s : at]);
    }
    this.crumbs.replaceChildren(...steps.flatMap(([name, to], i) => {
      const last = i === steps.length - 1, b = el('button', { type: 'button', textContent: name, title: to || name, onclick: () => this.open(to) });
      if (last) b.setAttribute('aria-current', 'location');
      if (!i) { b.replaceChildren(icon(this.remote ? 'server' : 'drive'), ...(last ? [name] : [])); b.className = 'home'; b.title = name; b.setAttribute('aria-label', name); }
      return i ? [icon('chev'), b] : [b];
    }));
    this.fitPath();
  }
  fitPath() {
    const c = this.crumbs; if (c.hidden || !c.children.length) return;
    c.querySelector('.fold')?.remove(); const k = [...c.children]; const hide = (x, on) => x.toggleAttribute('hidden', on); k.forEach(x => hide(x, false));
    const cut = [], end = k[k.length - 1]; end.style.flex = 'none';
    for (let i = 2; i < k.length - 1 && c.scrollWidth > c.clientWidth; i += 2) {
      hide(k[i], true); if (i > 2) hide(k[i - 1], true); cut.push(k[i]);
      if (i === 2) k[2].before(el('button', { type: 'button', className: 'fold', textContent: '…', 'aria-label': 'Dossiers intermédiaires',
        onclick: e => { const r = e.target.getBoundingClientRect(); menu(r.left, r.bottom + 4, cut.map(b => [b.textContent || b.title, () => b.click()])); } }));
    }
    if (k.length > 2 && c.scrollWidth > c.clientWidth) { hide(k[0], true); hide(k[1], true); cut.unshift(k[0]); }
    end.style.flex = '';
  }
  join(name, dir = this.path) {
    const s = this.remote ? '/' : '\\';
    return dir.endsWith(s) ? dir + name : dir + s + name;
  }
  call(route, body = {}) { return api((this.remote ? 'remote/' : 'local/') + route, { site: S.site, path: this.path, ...body }); }
  async open(path) { this.find.value = ''; this.sel.clear(); this.cur = -1; this.list.scrollTop = 0; return this.load(path); }
  async load(path = this.path) {
    const n = ++this.seq, site = S.site; this.root.classList.add('load');
    try {
      const d = await this.call('list', { path });
      if (n !== this.seq) return false;
      const moved = d.path !== this.path;
      Object.assign(this, { path: d.path, parent: d.parent, places: d.places, error: '' });
      this.files = d.places ? d.places.map(x => ({ name: x.name, dir: true, place: x.path, kind: x.kind })) : d.files;
      const names = new Set(this.files.map(f => f.name));
      for (const s of this.sel) if (!names.has(s)) this.sel.delete(s);
      this.ok = true; if (this.remote) online(true); if (moved) saveDirs(site);
      this.draw(); return true;
    } catch (e) {
      if (n !== this.seq) return false;
      if (this.remote && !/introuvable$|accès refusé/.test(e.message)) online(false);
      if (this.ok && path !== this.path) oops(e);
      else { this.error = e.message; this.files = []; this.failed = path; this.draw(); }
      return false;
    } finally { if (n === this.seq) this.root.classList.remove('load'); }
  }
  reset() { this.ok = false; this.files = []; this.sel.clear(); this.error = ''; this.path = ''; this.find.value = ''; this.draw(); }
  draw() {
    const [k, dir] = this.sort, q = this.find.value.toLowerCase();
    this.view = this.files.filter(f => !q || f.name.toLowerCase().includes(q));
    if (!this.places) {
      const cmp = new Intl.Collator('fr', { numeric: true }).compare;
      this.view.sort((a, b) => b.dir - a.dir || (k === 'name' ? 0 : (a[k] - b[k]) * dir) || cmp(a.name, b.name) * (k === 'name' ? dir : 1));
    }
    this.drawPath();
    for (const [n, h] of Object.entries(this.heads)) {
      const l = { name: 'Nom', size: 'Taille', mtime: 'Modifié' }[n], on = n === k && !this.places;
      h.replaceChildren(l, ...(on ? [icon(dir > 0 ? 'sortUp' : 'sortDown')] : [])); h.className = on ? 'on' : '';
      h.setAttribute('aria-label', 'Trier par ' + l.toLowerCase() + (on ? ', tri actuel ' + (dir > 0 ? 'croissant' : 'décroissant') : ''));
    }
    this.upB.disabled = this.remote ? this.path === '/' || !this.path : !!this.places; this.mk.disabled = !!this.places || !this.ok;
    this.rows(true); this.status();
  }
  rows(full) {
    const { list, view } = this;
    if (this.error || !view.length) {
      if (!full) return;
      list.replaceChildren(el('div', { className: 'msg' + (this.error ? ' err' : '') },
        p(this.error ? cap(this.error) : !this.ok ? 'Chargement…' : this.find.value ? 'Aucun fichier ne correspond.' : this.remote ? 'Ce dossier est vide. Glisse des fichiers ici, ou sélectionne-les à gauche puis clique sur Envoyer.' : 'Ce dossier est vide.'),
        !this.error && this.ok && this.find.value ? btn('Effacer le filtre', null, () => { this.find.value = ''; this.draw(); }) : null,
        this.error && btn('Réessayer', 'refresh', () => this.load(this.failed)),
        this.error && this.failed && this.failed !== '/' ? btn(this.remote ? 'Aller à la racine' : 'Emplacements', null, () => this.open(this.remote ? '/' : '')) : null));
      return;
    }
    const a = Math.max(0, Math.floor(list.scrollTop / ROW) - 8), b = Math.min(view.length, a + Math.ceil(list.clientHeight / ROW) + 16);
    const out = [el('div', { style: 'height:' + view.length * ROW + 'px' })];
    for (let i = a; i < b; i++) {
      const f = view[i], on = this.sel.has(f.name);
      const r = el('div', { className: 'row' + (on ? ' sel' : '') + (i === this.cur ? ' cur' : ''), role: 'option', id: this.root.id + '-' + i, 'aria-setsize': view.length, 'aria-posinset': i + 1, 'aria-selected': String(on), draggable: !this.places, title: shown(f.name) },
        el('div', { className: 'n ' + (f.dir && f.kind !== 'drive' ? 'd' : typeIcon(f)) }, icon(typeIcon(f)), el('span', { textContent: shown(f.name) })),
        el('div', { className: 's', textContent: f.dir ? '' : size(f.size) }), el('div', { className: 't', textContent: f.mtime ? date(f.mtime) : '' }));
      r.style.top = i * ROW + 'px'; r.dataset.i = i; out.push(r);
    }
    list.replaceChildren(...out);
  }
  status() {
    const s = this.picked(), f = s.filter(x => !x.dir), n = this.view.length;
    this.info.textContent = this.places || !this.ok ? '' : !s.length ? plural(n, 'élément')
      : plural(s.length, 'élément') + ' sélectionné' + (s.length > 1 ? 's' : '') + (f.length ? ', ' + size(f.reduce((t, x) => t + x.size, 0)) : '');
    this.bin.disabled = this.more.disabled = !s.length || !!this.places;
    if (this.cur >= 0) this.list.setAttribute('aria-activedescendant', this.root.id + '-' + this.cur); else this.list.removeAttribute('aria-activedescendant');
    this.go.disabled = !s.length || !!this.places || !other(this).ok || !!other(this).places;
  }
  picked() { return this.files.filter(f => this.sel.has(f.name)); }
  at(e) { const r = e.target.closest('.row'); return r ? +r.dataset.i : -1; }
  select(i, e = {}) {
    const f = this.view[i];
    if (e.shiftKey) {
      if (!e.ctrlKey) this.sel.clear();
      for (let k = Math.min(i, this.anchor); k <= Math.max(i, this.anchor); k++) this.sel.add(this.view[k].name);
    } else if (e.ctrlKey) { this.sel.has(f.name) ? this.sel.delete(f.name) : this.sel.add(f.name); this.anchor = i; }
    else { this.sel.clear(); this.sel.add(f.name); this.anchor = i; }
    this.cur = i; this.paint();
  }
  paint() {
    for (const r of this.list.querySelectorAll('.row')) {
      const on = this.sel.has(this.view[r.dataset.i].name);
      r.classList.toggle('sel', on); r.classList.toggle('cur', +r.dataset.i === this.cur); r.setAttribute('aria-selected', on);
    }
    this.status();
  }
  pointed(e) {
    if (e.target.closest('button')) return;
    const i = this.at(e);
    if (i < 0) { if (e.offsetX < this.list.clientWidth) { this.sel.clear(); this.paint(); } return; }
    if (e.button === 2 && this.sel.has(this.view[i].name)) return;
    if (e.button === 0 && this.sel.has(this.view[i].name) && !e.ctrlKey && !e.shiftKey) {
      this.list.addEventListener('click', () => { if (!dragging) this.select(i); }, { once: true }); return;
    }
    this.select(i, e);
  }
  keyed(e) {
    const n = this.view.length, page = Math.floor(this.list.clientHeight / ROW), c = e.ctrlKey;
    const move = i => { if (!n) return; i = Math.max(0, Math.min(n - 1, i)); this.select(i, { shiftKey: e.shiftKey });
      const t = i * ROW; if (t < this.list.scrollTop) this.list.scrollTop = t; else if (t + ROW > this.list.scrollTop + this.list.clientHeight) this.list.scrollTop = t + ROW - this.list.clientHeight; };
    if (e.key === 'ArrowDown') move(this.cur + 1); else if (e.key === 'ArrowUp') move(this.cur - 1);
    else if (e.key === 'PageDown') move(this.cur + page); else if (e.key === 'PageUp') move(this.cur - page);
    else if (e.key === 'Home') move(0); else if (e.key === 'End') move(n - 1);
    else if (e.key === 'Enter' && !c && this.view[this.cur]) this.enter(this.view[this.cur]);
    else if (e.key === 'Backspace') this.goUp();
    else if (e.key === 'Delete') this.del(); else if (e.key === 'F2') this.rename();
    else if (c && e.key === 'a') { this.view.forEach(f => this.sel.add(f.name)); this.paint(); }
    else if (c && e.key === 'Enter') this.transfer();
    else if (e.key === 'ContextMenu' || e.shiftKey && e.key === 'F10') { const r = this.list.getBoundingClientRect(); this.actions(r.left + 40, r.top + 30, this.picked()); }
    else if (!c && !e.altKey && e.key.length === 1) {
      const k = e.key.toLowerCase(), from = this.cur + 1;
      for (let j = 0; j < n; j++) { const i = (from + j) % n; if (this.view[i].name.toLowerCase().startsWith(k)) { move(i); break; } }
    } else return;
    e.preventDefault();
  }
  goUp() { if (this.path && !this.upB.disabled) this.open(this.parent); }
  enter(f) {
    if (f.place) return this.open(f.place);
    if (f.dir) return this.open(this.join(f.name));
    if (this.remote) { toast('Ouverture de ' + f.name + '…'); this.call('open', { path: this.join(f.name) }).then(poll).catch(oops); }
    else { this.sel = new Set([f.name]); this.transfer(); }
  }
  context(e) {
    e.preventDefault(); if (!this.ok) return;
    this.actions(e.clientX, e.clientY, this.at(e) >= 0 ? this.picked() : []);
  }
  actions(x, y, s) {
    const one = s.length === 1 && s[0];
    if (this.places) return one && menu(x, y, [['Ouvrir', () => this.enter(one)]]);
    menu(x, y, s.length ? [
      one && one.dir ? ['Ouvrir', () => this.enter(one)] : one && this.remote ? ['Ouvrir et modifier', () => this.enter(one)] : null,
      [this.remote ? 'Télécharger' : 'Envoyer', () => this.transfer(), '', 'Ctrl+Entrée'], '-',
      one && ['Renommer', () => this.rename(), '', 'F2'],
      this.remote && ['Permissions…', () => this.chmod()],
      ['Copier le chemin', () => navigator.clipboard.writeText(s.map(f => this.join(f.name)).join('\n'))],
      !this.remote && ["Afficher dans l'Explorateur", () => this.call('reveal', { path: one ? this.join(one.name) : this.path }).catch(oops)],
      '-', ['Supprimer', () => this.del(), 'danger', 'Suppr'],
    ] : [['Nouveau dossier', () => this.mkdir()], ['Actualiser', () => this.load(), '', 'F5'], ['Tout sélectionner', () => { this.view.forEach(f => this.sel.add(f.name)); this.paint(); }, '', 'Ctrl+A'],
      !this.remote && ["Ouvrir dans l'Explorateur", () => this.call('reveal').catch(oops)]]);
  }
  async mkdir() {
    const name = await askName('Nouveau dossier', '', 'Créer'); if (!name) return;
    try { await this.call('mkdir', { name }); await this.load(); this.sel = new Set([name]); this.paint(); } catch (e) { oops(e); }
  }
  async rename() {
    const s = this.picked(); if (s.length !== 1 || this.places) return;
    const to = await askName('Renommer', s[0].name, 'Renommer'); if (!to || to === s[0].name) return;
    try { await this.call('rename', { name: s[0].name, to }); await this.load(); this.sel = new Set([to]); this.paint(); } catch (e) { oops(e); }
  }
  async del() {
    const s = this.picked(); if (!s.length || this.places) return;
    const what = s.length === 1 ? '« ' + shown(s[0].name) + ' »' : plural(s.length, 'élément');
    const yes = await dialog({ title: 'Supprimer ' + what + ' ?', danger: true, ok: 'Supprimer',
      body: [p(this.remote ? 'La suppression sur le serveur est définitive' + (s.some(f => f.dir) ? ', y compris tout le contenu des dossiers.' : '.') : 'Ce sera placé dans la corbeille.')] });
    if (!yes) return;
    const paths = s.map(f => this.join(f.name)); this.root.classList.add('load');
    try { await this.call('delete', { paths }); } catch (e) { oops(e); }
    this.load();
  }
  async chmod() {
    const s = this.picked(), i = el('input', { value: (s[0].mode || 0).toString(8).padStart(3, '0'), maxLength: 3 });
    const ok = await dialog({ title: 'Permissions', ok: 'Appliquer', body: [field('Valeur octale', i, 'Exemples : 644 pour un fichier, 755 pour un dossier ou un script. Le contenu des dossiers ne change pas.')],
      run: () => { if (!/^[0-7]{3}$/.test(i.value)) throw new Error('écris trois chiffres entre 0 et 7'); return this.call('chmod', { paths: s.map(f => this.join(f.name)), mode: parseInt(i.value, 8) }); } });
    if (ok) this.load();
  }
  transfer(names = [...this.sel], to = other(this).path) {
    if (this.places || !names.length || !to) return;
    return queue(this.remote ? 'download' : 'upload', names, names.map(n => this.join(n)), to);
  }
  dnd() {
    const { list, root } = this; let over = null;
    const mark = r => { if (over !== r) { over?.classList.remove('over'); over = r; over?.classList.add('over'); } };
    const accept = e => dragging ? dragging.pane !== this : this.remote && e.dataTransfer.types.includes('Files');
    list.ondragstart = e => {
      const i = this.at(e); if (i < 0) return;
      dragging = { pane: this, names: [...this.sel] }; e.dataTransfer.setData('text/plain', dragging.names.join('\n')); e.dataTransfer.effectAllowed = 'copy';
    };
    list.ondragend = () => { setTimeout(() => { dragging = null; }); };
    root.ondragover = e => {
      if (!this.ok || this.places || !accept(e)) return;
      e.preventDefault(); e.stopPropagation(); e.dataTransfer.dropEffect = 'copy'; root.classList.add('drop');
      const r = e.target.closest('.row'); mark(r && this.view[r.dataset.i]?.dir ? r : null);
      root.lastChild.textContent = (this.remote ? 'Envoyer dans ' : 'Télécharger dans ') + (over ? this.view[over.dataset.i].name : this.path === '/' ? 'la racine' : this.path.split(/[\\/]/).filter(Boolean).pop());
    };
    root.ondragleave = e => { if (!root.contains(e.relatedTarget)) { root.classList.remove('drop'); mark(null); } };
    root.ondrop = e => {
      e.preventDefault(); root.classList.remove('drop');
      const to = over ? this.join(this.view[over.dataset.i].name) : this.path; mark(null);
      if (!this.ok || this.places || !accept(e)) return;
      if (dragging) dragging.pane.transfer(dragging.names, to); else dropFiles(e.dataTransfer, to).catch(oops);
    };
  }
}
addEventListener('dragover', e => { e.preventDefault(); e.dataTransfer.dropEffect = 'none'; });
addEventListener('drop', e => e.preventDefault());

addEventListener('dragend', () => document.querySelectorAll('.pane.drop').forEach(p => p.classList.remove('drop')));
const local = new Pane('local'), remote = new Pane('remote');
const other = x => x === local ? remote : local;
let dirTimer;
const here = new Map();
function saveDirs(site) {
  clearTimeout(dirTimer);
  dirTimer = setTimeout(() => {
    const s = S.sites.find(x => x.id === site);
    if (!s || site !== S.site || !remote.ok) return;
    s.localDir = local.path; here.set(site, remote.path);
    api('site/dirs', { site, local: local.path }).catch(() => {});
  }, 400);
}

async function conflicts(names, there) {
  const have = new Set(there.map(f => f.name.toLowerCase())), hit = names.filter(n => have.has(n.toLowerCase()));
  if (!hit.length) return false;
  const r = await dialog({
    title: hit.length === 1 ? '« ' + shown(hit[0]) + ' » existe déjà' : plural(hit.length, 'élément') + ' existent déjà', ok: 'Remplacer', extra: [['Garder les existants', 'skip']],
    body: [p('Remplacer met à jour les fichiers différents ; les fichiers identiques ne sont pas renvoyés. Dans les dossiers, rien n’est supprimé.')],
  });
  return r === null ? null : r === 'skip';
}
async function queue(kind, names, paths, to) {
  try {
    const there = await api(kind === 'upload' ? 'remote/list' : 'local/list', { site: S.site, path: to });
    const skip = await conflicts(names, there.files); if (skip === null) return;
    await api(kind, { site: S.site, paths, to, skip }); tab('jobs'); poll();
  } catch (e) { oops(e); }
}
async function dropFiles(dt, to) {
  const site = S.site, roots = [...dt.items].filter(i => i.kind === 'file').map(i => {
    const e = i.webkitGetAsEntry(), f = e ? null : i.getAsFile();
    return e || f && { name: f.name, isFile: true, file: ok => ok(f) };
  }).filter(Boolean);
  if (!roots.length) return;
  const there = await api('remote/list', { site, path: to }), skip = await conflicts(roots.map(r => r.name), there.files);
  if (skip === null) return;
  const have = new Set(there.files.map(f => f.name)), files = [], dirs = [];
  const walk = async (e, at) => {
    const path = at + e.name;
    if (e.isFile) return files.push([path, await new Promise((a, b) => e.file(a, b))]);
    dirs.push(path); const rd = e.createReader();
    for (;;) { const l = await new Promise((a, b) => rd.readEntries(a, b)); if (!l.length) break; for (const x of l) await walk(x, path + '/'); }
  };
  for (const r of roots) if (!skip || !have.has(r.name)) await walk(r, '');
  if (!files.length && !dirs.length) return toast('Rien à envoyer : tout existe déjà.');
  const title = roots[0].name + (roots.length > 2 ? ' et ' + (roots.length - 1) + ' autres' : roots[1] ? ' et ' + roots[1].name : '');
  const { id } = await api('drop/begin', { site, to, title, dirs, files: files.length, size: files.reduce((t, f) => t + f[1].size, 0) });
  tab('jobs'); poll();
  const failed = []; let next = 0;
  await Promise.all(Array.from({ length: 5 }, async () => {
    while (next < files.length) {
      const [path, f] = files[next++]; let err;
      try {
        const q = new URLSearchParams({ job: id, path, mtime: Math.floor(f.lastModified / 1000) });
        err = (await (await fetch('/api/drop/file?' + q, { method: 'PUT', headers: { 'X-Blitz-Key': key }, body: f })).json()).error;
      } catch { err = 'lecture impossible'; }
      if (err === 'annulé') { next = files.length; break; }
      if (err) failed.push(path + ' : ' + err);
    }
  }));
  await api('drop/end', { id, failed }); poll();
}

const TABS = [...document.querySelectorAll('#tabs [role=tab]')];
function tab(name, open = true) {
  for (const t of TABS) { t.setAttribute('aria-selected', t.dataset.tab === name); t.tabIndex = t.dataset.tab === name ? 0 : -1; }
  for (const n of ['jobs', 'edits', 'term']) $('tab-' + n).hidden = n !== name;
  if (open) fold(false); else drawNow();
}
function fold(on) {
  $('dock').classList.toggle('folded', on); $('split').hidden = on;
  $('fold').title = on ? 'Déplier' : 'Réduire'; $('fold').setAttribute('aria-label', $('fold').title + ' le panneau'); $('fold').setAttribute('aria-expanded', !on); drawNow();
}
for (const t of TABS) {
  t.onclick = () => { tab(t.dataset.tab); if (t.dataset.tab === 'term') $('line').focus(); };
  t.onkeydown = e => {
    const i = TABS.indexOf(t), n = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: TABS.length - 1 }[e.key]; if (n === undefined) return;
    e.preventDefault(); const to = TABS[(n + TABS.length) % TABS.length]; tab(to.dataset.tab); to.focus();
  };
}
$('fold').onclick = () => fold(!$('dock').classList.contains('folded'));
$('now').onclick = () => tab('jobs');
function drawNow() {
  $('clearJobs').hidden = $('tab-jobs').hidden || !S.jobs.some(j => !['queued', 'running'].includes(j.status));
  const run = S.jobs.filter(j => j.status === 'running'), n = $('now'); n.hidden = !run.length || !$('dock').classList.contains('folded'); if (n.hidden) return;
  const sum = k => run.reduce((t, j) => t + j[k], 0), pct = sum('total') ? Math.floor(sum('bytes') / sum('total') * 100) : 0;
  n.firstChild.textContent = (run.length > 1 ? plural(run.length, 'transfert') : run[0].title) + ', ' + pct + ' %, ' + size(Math.round(sum('speed'))) + '/s'; n.querySelector('b').style.width = pct + '%';
}
function setDock(h, keep) {
  h = Math.round(Math.max(120, Math.min(innerHeight - 330, h))); document.documentElement.style.setProperty('--dock', h + 'px'); $('split').setAttribute('aria-valuenow', h);
  if (keep) { S.settings.dock = h; clearTimeout(dockTimer); dockTimer = setTimeout(() => api('settings', S.settings).catch(oops), 500); }
  return h;
}
let dockTimer;
$('split').onpointerdown = e => {
  const y = e.clientY, h = $('dock').offsetHeight; $('split').setPointerCapture(e.pointerId);
  $('split').onpointermove = m => setDock(h + y - m.clientY, true); $('split').onpointerup = $('split').onpointercancel = () => { $('split').onpointermove = null; };
};
$('split').onkeydown = e => { const d = { ArrowUp: 24, ArrowDown: -24 }[e.key]; if (d) { e.preventDefault(); setDock($('dock').offsetHeight + d, true); } };
$('clearJobs').onclick = () => api('job/clear').then(poll).catch(oops);

const cards = new Map();
function drawJobs() {
  const box = $('tab-jobs'), list = [...S.jobs].reverse(), ids = new Set(list.map(j => j.id));
  for (const [id, c] of cards) if (!ids.has(id)) { c.e.remove(); cards.delete(id); }
  if (!list.length) { box.replaceChildren(el('div', { className: 'msg' }, p('Aucun transfert. Sélectionne des fichiers et clique sur Envoyer ou Télécharger, ou glisse-les d’un côté à l’autre.'))); return; }
  box.querySelector('.msg')?.remove();
  list.forEach((j, i) => {
    const sig = JSON.stringify(j); let c = cards.get(j.id);
    if (!c) { c = { e: el('div', { className: 'job' }) }; cards.set(j.id, c); }
    if (c.sig !== sig) { c.sig = sig; jobCard(c.e, j); }
    if (box.children[i] !== c.e) box.insertBefore(c.e, box.children[i] || null);
  });
}
function jobCard(e, j) {
  const act = r => () => api(r, { id: j.id }).then(poll).catch(oops), live = j.status === 'running' || j.status === 'queued';
  const site = S.sites.find(s => s.id === j.site), open = e.querySelector('details')?.open;
  let sub, cls = '';
  const done = plural(j.files, 'fichier') + ', ' + size(j.bytes - j.reused) + (j.reused ? (j.kind === 'download' ? ' reçus, ' : ' envoyés, ') + size(j.reused) + ' déjà là' : '');
  if (j.status === 'queued') sub = 'En attente';
  else if (j.status === 'running') {
    sub = j.check ? 'Vérification de ce qui est déjà là… ' + Math.floor(j.checked / j.check * 100) + ' %' : !j.total && !j.count ? 'Analyse des fichiers…' : j.bytes >= j.total && j.files >= j.count ? (j.kind === 'deploy' ? 'Commande en cours…' : 'Finalisation…')
      : size(j.bytes) + ' sur ' + size(j.total) + ', ' + j.files + '/' + plural(j.count, 'fichier') + (j.speed > 0 ? ', ' + size(j.speed) + '/s, reste ' + dur((j.total - j.bytes) / j.speed) : '');
  } else if (j.status === 'done') { cls = ' ok'; sub = j.count ? done + ' en ' + dur(Math.max(1, j.seconds)) + (j.skipped ? ', ' + j.skipped + ' déjà à jour' : '') : 'Tout était déjà à jour'; if (j.deleted) sub += ', ' + plural(j.deleted, 'élément') + ' supprimé' + (j.deleted > 1 ? 's' : ''); }
  else if (j.status === 'cancelled') sub = 'Annulé. Reprendre continue là où le transfert s’est arrêté.'; else { cls = ' bad'; sub = cap(j.error); }
  const more = j.failed?.length ? ['Fichiers en échec', j.failed.join('\n')] : j.output ? ['Sortie de la commande', j.output] : null;
  const pct = j.total ? j.bytes / j.total * 100 : j.count ? j.files / j.count * 100 : 0;
  const kids = [icon(j.kind === 'download' ? 'left' : j.kind === 'deploy' ? 'rocket' : 'right'),
    el('div', { className: 't', title: shown(j.current) }, shown(j.title), el('em', { textContent: '  vers ' + shown(j.dest) + (j.kind !== 'download' && site ? ' (' + site.name + ')' : '') })),
    el('div', { className: 'acts' }, live ? btn('Annuler', null, act('job/cancel'), 'small') : j.retry && (j.status === 'failed' || j.status === 'cancelled') ? btn('Reprendre', null, act('job/retry'), 'small') : null)];
  if (j.status === 'running') { const b = el('i'); b.style.width = pct + '%'; kids.push(el('div', { className: 'meter', role: 'progressbar', 'aria-label': 'Progression de ' + j.title, 'aria-valuenow': Math.round(pct) }, b)); }
  kids.push(el('div', { className: 'sub' + cls, textContent: sub }));
  if (more) kids.push(el('details', { open: !!open || j.status === 'failed' && !!more }, el('summary', { textContent: more[0] }), el('pre', { textContent: more[1] })));
  e.replaceChildren(...kids);
}
function drawEdits() {
  const box = $('tab-edits');
  if (!S.edits.length) return box.replaceChildren(el('div', { className: 'msg' }, p('Double-clique sur un fichier du serveur pour l’ouvrir. À chaque enregistrement, il est renvoyé automatiquement.')));
  box.replaceChildren(...S.edits.map(e => el('div', { className: 'job' }, icon('pen'), el('div', { className: 't', textContent: shown(e.remote) }),
    el('div', { className: 'acts' }, btn('Fermer', null, () => api('edit/close', { id: e.id }).then(poll).catch(oops), 'small')),
    el('div', { className: 'sub' + (e.state === 'error' ? ' bad' : e.saves ? ' ok' : ''), textContent: e.state === 'error' ? cap(e.error) : e.state === 'sending' ? 'Envoi…' : e.saves ? 'Enregistré sur le serveur (' + e.saves + ' fois)' : 'Ouvert, en attente de modifications' }))));
}

let dockSet = false, timer, polling = false, again = false, editSig = '';
async function poll() {
  if (polling) { again = true; return; }
  polling = true; clearTimeout(timer);
  try {
    const old = new Map(S.jobs.map(j => [j.id, j.status])), saves = new Map(S.edits.map(e => [e.id, e.saves]));
    const d = await api('state'); Object.assign(S, d);
    document.documentElement.dataset.theme = S.settings.theme === 'auto' ? (matchMedia('(prefers-color-scheme:dark)').matches ? 'dark' : 'light') : S.settings.theme;
    let L = false, R = false;
    for (const j of S.jobs) if (old.get(j.id) !== j.status && !['queued', 'running'].includes(j.status)) {
      if (j.kind === 'download') L = true; else if (j.site === S.site) R = true;
      if (j.status === 'failed') toast(j.title + ' : ' + j.error, true);
    }
    for (const e of S.edits) if ((saves.get(e.id) || 0) < e.saves) { toast(e.remote.split('/').pop() + ' enregistré sur le serveur'); R = true; }
    if (L && local.ok) local.load(); if (R && remote.ok) remote.load();
    drawUpdate(); drawJobs(); drawNow(); if (!dockSet) { dockSet = true; setDock(S.settings.dock); } const sig = JSON.stringify(S.edits); if (sig !== editSig) { editSig = sig; drawEdits(); }
    $('nJobs').textContent = S.jobs.filter(j => ['queued', 'running'].includes(j.status)).length || ''; $('nEdits').textContent = S.edits.length || '';
  } catch (e) { console.error(e); }
  polling = false;
  if (again) { again = false; return poll(); }
  timer = setTimeout(poll, S.jobs.some(j => j.status === 'running') ? 400 : 1200);
}

function drawUpdate() {
  const b = $('update'); b.hidden = !S.update; b.disabled = S.updating;
  const t = S.updating ? 'Téléchargement… ' + S.percent + ' %' : 'Installer Blitz ' + S.update; if (b.textContent !== t) b.textContent = t;
}
$('update').onclick = async () => {
  const ok = await dialog({ title: 'Installer Blitz ' + S.update + ' ?', ok: 'Installer', body: [p('Blitz se ferme, s’installe et se rouvre. Tes serveurs et tes réglages sont conservés.')] });
  if (ok) { api('update').then(poll).catch(oops); setTimeout(poll, 300); }
};
const commands = host => {
  if (!/^[\w.:-]+$/.test(host)) host = 'ADRESSE';
  const far = host.includes(':') ? '[' + host + ']' : host;
  const dir = 'blitz-' + (S.version === 'dev' ? 'server' : S.version), cmd = c => el('div', { className: 'cmd' }, el('code', { textContent: c }), btn('Copier', null, () => { navigator.clipboard.writeText(c); toast('Commande copiée'); }));
  return [cmd('scp -r "' + (S.serverDir || 'server') + '" root@' + far + ':' + dir), cmd('ssh -t root@' + host + ' sh ' + dir + '/install.sh')];
};
async function checkServer(id) {
  const b = $('upgrade'); b.hidden = true;
  const i = await api('server/info', { site: id }).catch(() => null);
  if (S.site !== id || !i?.old) return;
  b.hidden = false; b.disabled = false; b.textContent = 'Mettre à jour le serveur';
  b.onclick = async () => {
    const s = S.sites.find(x => x.id === id), host = s.addr.replace(/:\d+$/, '').replace(/^\[|\]$/g, ''), now = (i.version ? 'Ce serveur utilise Blitz ' + i.version : 'Ce serveur utilise une ancienne version de Blitz') + ', cette application la ' + i.mine + '.';
    if (!i.auto) return dialog({ title: 'Mettre à jour le serveur', ok: 'Fermer', cancel: null, body: [p(now + ' Ce serveur ne peut pas se mettre à jour depuis l’application. Dans un terminal sur ce PC :'), ...commands(host), p('Tes options, ton jeton et ton lien sont conservés.')] });
    const ok = await dialog({ title: 'Mettre à jour le serveur ?', ok: 'Mettre à jour', body: [p(now), p('Le nouveau programme est envoyé et essayé avant de remplacer l’ancien. Le serveur redémarre ensuite, ce qui coupe un instant les transferts en cours.')] });
    if (!ok) return;
    b.disabled = true; b.textContent = 'Mise à jour…';
    try { const r = await api('server/upgrade', { site: id }); toast('Le serveur utilise maintenant Blitz ' + r.version); if (S.site === id) { remote.load(); checkServer(id); } }
    catch (e) { oops(e); b.disabled = false; b.textContent = 'Mettre à jour le serveur'; }
  };
}

function drawSites() {
  $('sites').replaceChildren(...S.sites.map(s => {
    const b = btn('', 'server', () => openSite(s.id), 'item'); b.append(el('span', { textContent: s.name })); b.title = s.addr;
    b.setAttribute('aria-current', s.id === S.site);
    b.oncontextmenu = e => { e.preventDefault(); menu(e.clientX, e.clientY, [['Modifier', () => siteDialog(s)], ['Retirer de la liste', () => removeSite(s), 'danger']]); };
    return b;
  }));
  const s = S.sites.find(x => x.id === S.site);
  $('welcome').hidden = !!S.sites.length; $('work').hidden = !s;
  if (s) { $('siteName').textContent = s.name; $('siteAddr').textContent = s.addr; }
}
function online(on) {
  const l = $('link');
  l.className = on === undefined ? 'try' : on ? 'on' : 'off'; const t = on === undefined ? 'Connexion…' : on ? 'Connecté' : 'Erreur'; if (l.textContent !== t) l.textContent = t;
}
async function openSite(id) {
  const s = S.sites.find(x => x.id === id); if (!s) return;
  if (S.site !== id) { abort?.abort(); $('out').textContent = ''; }
  S.site = id; drawSites();
  const l = s.localDir, r = here.get(id) || '';
  local.reset(); remote.reset(); online();
  await Promise.all([local.load(l).then(ok => ok || local.open('')), remote.load(r).then(ok => ok || /introuvable|accès refusé/.test(remote.error) && remote.open('/'))]);
  local.status(); remote.status(); if (remote.ok) checkServer(id); else $('upgrade').hidden = true;
}
async function removeSite(s) {
  if (!await dialog({ title: 'Retirer « ' + s.name + ' » ?', danger: true, ok: 'Retirer', body: [p('Il disparaît de cette liste. Rien n’est supprimé sur le serveur.')] })) return;
  try { await api('site/delete', { site: s.id }); await poll(); if (S.site === s.id) S.site = null; drawSites(); if (!S.site && S.sites[0]) openSite(S.sites[0].id); } catch (e) { oops(e); }
}
async function saveSite(data) {
  let r = await api('site/save', data);
  if (r.trust) {
    const ok = await dialog({ title: 'Première connexion', ok: 'Faire confiance', body: [p('Voici l’empreinte du serveur. Compare-la avec celle affichée par « blitz serve » : si elle est différente, quelqu’un intercepte peut-être la connexion.'), el('code', { textContent: r.trust })] });
    if (!ok) throw new Error('connexion abandonnée');
    r = await api('site/save', { ...data, pin: r.trust });
  }
  await poll(); await openSite(r.id); return true;
}
function siteDialog(s) {
  const link = el('input', { placeholder: 'blitz://…', spellcheck: false }), name = el('input', { value: s?.name || '', placeholder: 'Mon serveur' }),
    addr = el('input', { value: s?.addr || '', placeholder: 'exemple.com:7777', spellcheck: false }), tok = el('input', { type: 'password', placeholder: s ? 'inchangé' : '' });
  const manual = [field('Adresse', addr), field('Jeton', tok)];
  return dialog({
    title: s ? 'Modifier le serveur' : 'Ajouter un serveur', ok: s ? 'Enregistrer' : 'Connecter',
    body: s ? [field('Nom', name), ...manual] : [field('Lien de connexion', link, 'Affiché à la fin de l’installation sur le serveur.'), field('Nom (facultatif)', name), el('details', {}, el('summary', { textContent: 'Saisir l’adresse et le jeton à la main' }), ...manual)],
    run: () => saveSite({ id: s?.id || '', name: name.value, link: link.value, addr: addr.value, token: tok.value, pin: s && s.addr === addr.value.trim() ? s.pin : '' }),
  });
}
$('addSite').append(icon('plus'), 'Ajouter'); $('addSite').onclick = () => siteDialog();
$('editSite').append(icon('pen')); $('editSite').title = 'Modifier ce serveur'; $('editSite').setAttribute('aria-label', 'Modifier ce serveur');
$('editSite').onclick = () => siteDialog(S.sites.find(s => s.id === S.site));
$('fold').append(icon('down'));

function welcome() {
  const link = el('input', { placeholder: 'blitz://…', spellcheck: false, 'aria-label': 'Lien de connexion' }), err = el('p', { className: 'danger', role: 'alert' });
  const go = el('button', { type: 'submit', className: 'primary', textContent: 'Connecter' });
  $('welcome').append(el('div', {}, el('h1', { textContent: 'Connecte ton premier serveur' }), p('Blitz a besoin de son propre programme sur le serveur. Il remplace SFTP.'),
    el('ol', {},
      el('li', {}, el('h2', { textContent: '1. Installe Blitz sur le serveur' }), p('Dans un terminal sur ce PC, en remplaçant ADRESSE par celle de ton serveur Linux :'),
        ...commands('ADRESSE')),
      el('li', {}, el('h2', { textContent: '2. Colle le lien affiché à la fin' }),
        el('form', { className: 'cmd', onsubmit: async e => { e.preventDefault(); err.textContent = ''; go.disabled = true; try { if (!link.value.trim()) throw new Error('colle d’abord le lien'); await saveSite({ link: link.value }); link.value = ''; } catch (x) { err.textContent = cap(x.message); } go.disabled = false; } }, link, go), err,
        btn('Je n’ai pas de lien', null, () => siteDialog(), 'link')))));
}

$('deploy').append(icon('rocket'), 'Déployer');
$('deploy').onclick = async () => {
  const s = S.sites.find(x => x.id === S.site); let plan, gone;
  const l = el('input', { value: s.deployLocal || local.path, spellcheck: false }), r = el('input', { value: s.deployRemote || remote.path, spellcheck: false }), c = el('input', { value: s.deployCmd, placeholder: 'npm install && pm2 restart app', spellcheck: false });
  const x = el('input', { value: s.deploySkip, placeholder: 'node_modules, .git, *.log', spellcheck: false }), del = el('input', { type: 'checkbox', checked: s.deployDelete });
  const what = () => ({ site: s.id, local: l.value.trim(), remote: r.value.trim(), cmd: c.value, skip: x.value, delete: del.checked });
  const ok = await dialog({ title: 'Déployer', ok: 'Déployer', body: [p('Envoie le contenu d’un dossier, uniquement ce qui a changé, puis lance une commande sur le serveur.'),
    field('Dossier sur ce PC', l), field('Dossier sur le serveur', r), field('Ne pas envoyer (facultatif)', x, 'Noms séparés par des virgules. Ils ne sont pas supprimés non plus.'), el('label', { className: 'check' }, del, 'Supprimer du serveur ce qui n’est plus dans ce dossier'), field('Commande à lancer ensuite (facultatif)', c, 'Elle s’exécute dans le dossier du serveur.')],
    run: async () => { plan = what(); gone = plan.delete ? await api('deploy/preview', plan) : null; if (!gone?.count) await api('deploy', plan); return true; } });
  if (!ok) return;
  if (gone?.count) {
    const sure = await dialog({ title: 'Supprimer ' + plural(gone.count, 'élément') + ' du serveur ?', ok: 'Supprimer et déployer', danger: true,
      body: [p('Absents du dossier de ce PC, ils seront supprimés définitivement de ' + shown(plan.remote) + ' après l’envoi :'), el('pre', { className: 'gone', textContent: gone.gone.map(shown).join('\n') + (gone.count > gone.gone.length ? '\n… et ' + (gone.count - gone.gone.length) + ' autres' : '') })],
      run: () => api('deploy', plan) });
    if (!sure) return;
  }
  tab('jobs'); poll();
};
$('openSettings').append(icon('gear'), 'Réglages');
$('openSettings').onclick = async () => {
  const s = S.settings, pick = (v, opts) => el('select', {}, ...opts.map(([a, b]) => el('option', { value: a, textContent: b, selected: String(a) === String(v) })));
  const theme = pick(s.theme, [['auto', 'Comme Windows'], ['light', 'Clair'], ['dark', 'Sombre']]), conns = pick(s.conns, [2, 4, 8, 12, 16, 24, 32].map(n => [n, n])), jobs = pick(s.jobs, [1, 2, 3, 4].map(n => [n, n]));
  const ed = el('input', { value: s.editor, placeholder: 'notepad.exe', spellcheck: false }), hid = el('input', { type: 'checkbox', checked: s.showHidden }), zip = pick(s.compress, [['auto', 'Automatique'], ['always', 'Toujours'], ['never', 'Jamais']]), upd = el('input', { type: 'checkbox', checked: !s.noUpdates });
  const ok = await dialog({ title: 'Réglages', ok: 'Enregistrer', body: [field('Apparence', theme), field('Connexions par transfert', conns, 'Augmente si le serveur est loin et que ta ligne n’est pas saturée.'), field('Transferts simultanés', jobs), field('Compression', zip, 'Automatique : seulement si le serveur est loin.'),
    field('Éditeur de texte', ed, 'Programme utilisé pour modifier les fichiers du serveur.'), el('label', { className: 'check' }, hid, 'Afficher les fichiers cachés de ce PC'),
    el('label', { className: 'check' }, upd, 'Chercher les nouvelles versions sur GitHub'), el('small', { textContent: 'Blitz ' + S.version })],
    run: () => api('settings', { ...S.settings, theme: theme.value, conns: +conns.value, jobs: +jobs.value, editor: ed.value.trim().replace(/^"|"$/g, ''), showHidden: hid.checked, compress: zip.value, noUpdates: !upd.checked }) });
  if (ok) { await poll(); if (local.ok) local.load(); }
};
let abort = null, hist = [], hi = 0;
function print(t) { const o = $('out'), end = o.scrollTop + o.clientHeight > o.scrollHeight - 30; o.textContent = (o.textContent + t).slice(-200000); if (end) o.scrollTop = o.scrollHeight; }
$('cmd').onsubmit = async e => {
  e.preventDefault(); const i = $('line'), cmd = i.value.trim(); if (!cmd || abort) return;
  hist.push(cmd); hi = hist.length; i.value = ''; print(remote.path + ' $ ' + cmd + '\n');
  const cd = cmd.match(/^cd(?:\s+(\S+))?$/);
  if (cd) { const t = cd[1] || '~'; await remote.open(t === '~' ? '' : t.startsWith('/') ? t : remote.join(t)); return; }
  const me = abort = new AbortController(); $('stop').hidden = false;
  try {
    const r = await fetch('/api/run', { method: 'POST', signal: me.signal, headers: { 'X-Blitz-Key': key }, body: JSON.stringify({ site: S.site, dir: remote.path, cmd }) });
    const rd = r.body.pipeThrough(new TextDecoderStream()).getReader(); let tail = '', ended = false;
    for (;;) {
      const { done, value } = await rd.read(); if (done) break;
      const z = ended ? -1 : value.lastIndexOf('\0');
      if (z >= 0 && /^\0(!|-?\d)/.test(value.slice(z))) { print(value.slice(0, z)); tail = value.slice(z + 1); ended = true; } else if (ended) tail += value; else print(value);
    }
    if (tail.startsWith('!')) print('[' + tail.slice(1) + ']\n'); else if (tail !== '0') print('[code de sortie ' + tail + ']\n');
    remote.load();
  } catch (x) { print(me.signal.aborted ? '\n[arrêté]\n' : '\n[' + x.message + ']\n'); }
  if (abort === me) { abort = null; $('stop').hidden = true; }
};
$('stop').onclick = () => abort?.abort();
$('line').onkeydown = e => { if (e.key === 'ArrowUp' && hi > 0) { e.target.value = hist[--hi]; e.preventDefault(); } else if (e.key === 'ArrowDown') { hi = Math.min(hist.length, hi + 1); e.target.value = hist[hi] || ''; } };
const drawPath = Pane.prototype.draw;
Pane.prototype.draw = function () { drawPath.call(this); if (this.remote) $('cwd').textContent = (this.path || '/') + ' $'; };

addEventListener('keydown', e => {
  const pane = remote.root.contains(document.activeElement) ? remote : local, k = e.key.toLowerCase();
  if (e.ctrlKey && k === 'l' && !document.querySelector('dialog')) { e.preventDefault(); pane.editPath(true); }
  if (e.ctrlKey && k === 'f' && !document.querySelector('dialog')) { e.preventDefault(); pane.find.focus(); }
  if (e.key === 'F5') { e.preventDefault(); local.ok && local.load(); remote.ok && remote.load(); }
  if (e.ctrlKey && ['p', 'g', 'j', 'u', 's', 'r'].includes(e.key.toLowerCase())) e.preventDefault();
});

(async () => {
  tab('jobs', false); drawEdits(); await poll(); fold(!S.jobs.length); welcome(); drawSites();
  const id = S.sites.some(s => s.id === S.last) ? S.last : S.sites[0]?.id;
  if (id) openSite(id);
})();
