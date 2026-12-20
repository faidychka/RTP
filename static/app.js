'use strict';
const $ = s => document.querySelector(s);
const TZ = Intl.DateTimeFormat().resolvedOptions().timeZone;

// ---------- html: every ${value} is escaped unless it is itself html`` ----------
class Safe { constructor(s) { this.s = s; } toString() { return this.s; } }
const esc = v => String(v ?? '').replace(/[&<>"']/g, c => `&#${c.charCodeAt(0)};`);
const put = v => v instanceof Safe ? v.s : Array.isArray(v) ? v.map(put).join('') : v === false || v == null ? '' : esc(v);
const html = (t, ...v) => new Safe(t.reduce((a, s, i) => a + put(v[i - 1]) + s));

// ---------- icons and flags: plain emoji, drawn as Apple pictures by apple-emoji.js ----------
const EMOJI = { trending_up: '📈', speed: '⚡', badge: '👥', dns: '🖥️', link: '🔗', network_ping: '📶', schedule: '⏰', notifications: '🔔', monitor_heart: '🎛️', settings: '⚙️', history: '⏳', receipt_long: '🧾', cost: '💸', ruler: '📏', jump: '🎢', plane: '✈️', disk: '💾',
  error: '⚠️', lan: '🟢', public: '🌍', key: '🔑', palette: '🎨', style: '📱', gpp_bad: '🚫', monitoring: '📊', flag: '🏷️', insights: '💡', download: '📥', close: '✕' };
const ic = n => html`<span class="msi" aria-hidden="true">${EMOJI[n]}</span>`;
const LANDS = new Intl.DisplayNames(['ru'], { type: 'region', fallback: 'none' });
const isLand = c => /^[A-Z]{2}$/.test(c) && c !== 'XX';
const land = c => isLand(c) && LANDS.of(c) || c;
const flag = c => isLand(c) ? html`<span class="cc" title="${land(c)}">${String.fromCodePoint(...[...c].map(x => x.charCodeAt(0) + 127397))}</span>` : '';
// The first match names the icon of a card or a stat.
const ICONS = [[/обход/i, 'network_ping'], [/telegram/i, 'plane'], [/бекап/i, 'disk'], [/ровн/i, 'ruler'], [/скачок/i, 'jump'], [/скорост/i, 'speed'], [/съел|дорог/i, 'cost'], [/длительн|долг|дольше/i, 'history'], [/идут|сесси/i, 'lan'], [/не прошёл|лимит|упёрлись/i, 'error'], [/рост/i, 'trending_up'], [/топ|рекорд|главн|больше всего устр|медиан/i, 'trending_up'], [/онлайн|подключ|на связи/i, 'lan'], [/качали|юзер|новые|статус|пользуются|место/i, 'badge'],
  [/час|время|больше всего кача|дня|дни|день|кончается|когда|тише|сидит/i, 'schedule'], [/перестали|ни разу/i, 'history'], [/нод|сервер|процесс|нагрузка/i, 'dns'], [/хост|куда|инбаунд/i, 'link'], [/стран|IP/, 'public'], [/токен/i, 'key'], [/дизайн/i, 'palette'],
  [/устройств|платформ|приложени/i, 'style'], [/подписк/i, 'receipt_long'], [/торрент/i, 'gpp_bad'], [/оплата|итого/i, 'receipt_long'], [/скорость/i, 'speed'], [/трафик|^за |канал/i, 'monitoring'], [/тег|сквад|провайдер/i, 'flag']];
const iconFor = t => ic((ICONS.find(([re]) => re.test(t)) || [0, 'insights'])[1]);

// ---------- format ----------
const nf = (n, d = 0) => Number(n || 0).toLocaleString('ru-RU', { maximumFractionDigits: d });
const U = ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ', 'ПБ'];
function bytes(b) {
  let i = 0; b = Number(b) || 0;
  while (Math.abs(b) >= 1024 && i < 5) { b /= 1024; i++; }
  return nf(b, b < 10 && i > 2 ? 2 : b < 100 && i > 1 ? 1 : 0) + ' ' + U[i];
}
const pct = (a, b) => b > 0 ? nf(a / b * 100, a / b < .1 ? 1 : 0) + '%' : '0%';
const date = (t, o) => new Date(t * 1000).toLocaleString('ru-RU', o);
const dt = t => t ? date(t, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : 'нет';
const day = t => t ? date(t, { day: 'numeric', month: 'short', year: 'numeric' }) : 'нет';
const iso = s => s ? Date.parse(s) / 1000 : 0;
function ago(t) {
  if (!t) return 'никогда';
  const s = Math.max(0, Date.now() / 1000 - t);
  return s < 90 ? 'только что' : s < 5400 ? nf(s / 60) + ' мин назад' : s < 129600 ? nf(s / 3600) + ' ч назад' : nf(s / 86400) + ' дн назад';
}
const dur = s => s >= 86400 ? nf(s / 86400) + ' дн' : s >= 3600 ? nf(s / 3600) + ' ч' : nf(s / 60) + ' мин';
function plural(n, one, few, many) {
  const a = n % 10, b = n % 100;
  return nf(n) + ' ' + (a === 1 && b !== 11 ? one : a > 1 && a < 5 && (b < 10 || b > 20) ? few : many);
}
const usersN = n => plural(n, 'юзер', 'юзера', 'юзеров');
function delta(cur, prev) {
  if (!prev) return html`<span>раньше данных нет</span>`;
  const d = (cur - prev) / prev * 100;
  return html`${d >= 0 ? '▲' : '▼'} ${nf(Math.abs(d), Math.abs(d) < 10 ? 1 : 0)}% к прошлому периоду`;
}
const STATUS = { ACTIVE: ['ok', 'активен'], DISABLED: ['bad', 'отключён'], LIMITED: ['warn', 'лимит'], EXPIRED: ['bad', 'истёк'], DELETED: ['', 'удалён'] };
const status = s => html`<span class="st ${STATUS[s]?.[0]}">${STATUS[s]?.[1] || s || 'неизвестно'}</span>`;

// ---------- api ----------
async function api(path, body) {
  const r = await fetch('/api/' + path, body === undefined ? {} : { method: 'POST', body: JSON.stringify(body) });
  if (r.status === 401 && path !== 'login') { showLogin(); throw new Error('Нужен вход'); }
  if (r.status === 204) return null;
  const j = await r.json().catch(() => ({ error: 'Сервер не отвечает' }));
  if (!r.ok) throw new Error(j.error || 'Ошибка ' + r.status);
  return j;
}

// ---------- tooltip: any element with data-tip="title|label=value|..." ----------
const tip = $('#tip');
function showTip(el, x, y) {
  const [h, ...rows] = el.dataset.tip.split('|');
  tip.innerHTML = html`<b>${h}</b>${rows.map(r => { const [k, v] = r.split('='); return html`<div><span class="dim">${k}</span><span>${v}</span></div>`; })}`;
  tip.hidden = false;
  (el.closest('dialog') || document.body).append(tip);
  const b = tip.getBoundingClientRect();
  tip.style.left = Math.max(8, Math.min(x + 14, innerWidth - b.width - 8)) + 'px';
  tip.style.top = (y + b.height + 22 > innerHeight ? y - b.height - 10 : y + 16) + 'px';
}
addEventListener('pointermove', e => { const t = e.target.closest?.('[data-tip]'); t ? showTip(t, e.clientX, e.clientY) : tip.hidden = true; });
addEventListener('focusin', e => { const t = e.target.closest?.('[data-tip]'); if (t) { const b = t.getBoundingClientRect(); showTip(t, b.x, b.y); } });
addEventListener('scroll', () => tip.hidden = true, true);
const tipText = s => String(s).replace(/[|=]/g, ' ');

// ---------- charts ----------
// columns draws stacked columns: rows of {label, long, v: [a, b]}. It is redrawn on resize.
let drawers = [];
function columns(rows, o = {}) {
  const id = 'c' + Math.random().toString(36).slice(2), f = o.format || bytes, names = o.names || ['Обычный', 'Обходы'];
  const two = rows.some(r => r.v[1] > 0);
  drawers.push(() => {
    const el = document.getElementById(id);
    if (!el) return false;
    const W = el.clientWidth - 24;
    if (W < 40 || el.w === W) return true;
    el.w = W;
    const H = o.height || 220, L = o.left || 62, B = 22, T = 8, iw = W - L, ih = H - B - T;
    const top = Math.max(...rows.map(r => r.v[0] + (r.v[1] || 0)), 0);
    let unit = 1;
    if (!o.format) while (top / unit >= 1024) unit *= 1024;
    const tick = v => o.format ? f(v) : nf(v / unit, 2) + ' ' + U[Math.round(Math.log(unit) / Math.log(1024))];
    const raw = top / unit / 4 || 1, p = 10 ** Math.floor(Math.log10(raw)), st = [1, 2, 5, 10].find(x => x * p >= raw) * p * unit;
    const max = Math.max(st, Math.ceil(top / st) * st), y = v => T + ih - v / max * ih;
    const bw = iw / rows.length, w = Math.max(1, Math.min(24, bw - 2));
    const every = Math.ceil(rows.length / Math.max(2, Math.floor(iw / (o.lw || 64))));
    let s = '';
    for (let v = 0; v <= max + st / 2; v += st) s += `<line class="grid" x1="${L}" x2="${W}" y1="${y(v)}" y2="${y(v)}"/><text x="${L - 8}" y="${y(v) + 4}" text-anchor="end">${esc(tick(v))}</text>`;
    const bar = (x, y0, h, cls, round) => {
      if (h <= 0) return '';
      const r = round ? Math.min(4, w / 2, h) : 0;
      return `<path class="${cls}" d="M${x} ${y0 + h}V${y0 + r}q0 ${-r} ${r} ${-r}h${w - 2 * r}q${r} 0 ${r} ${r}V${y0 + h}z"/>`;
    };
    rows.forEach((r, i) => {
      const x0 = L + i * bw, x = x0 + (bw - w) / 2, a = r.v[0], b = r.v[1] || 0, ya = y(a), yb = y(a + b), gap = a && b && ya - yb > 3 ? 2 : 0;
      const t = [r.long || r.label, ...(two ? [names[0] + '=' + f(a), names[1] + '=' + f(b), 'Всего=' + f(a + b)] : [names[0] + '=' + f(a)]), ...(r.more || [])];
      s += `<g class="b" tabindex="-1" data-tip="${esc(t.join('|'))}"><rect class="hit" x="${x0}" y="${T}" width="${bw}" height="${ih}"/>${bar(x, ya, y(0) - ya, 'c1', !b)}${bar(x, yb, ya - yb - gap, 'c2', true)}</g>`;
      if (i % every === 0) s += `<text x="${x0 + bw / 2}" y="${H - 6}" text-anchor="middle">${esc(r.label)}</text>`;
    });
    el.innerHTML = `<svg viewBox="0 0 ${W} ${H}" height="${H}" role="img" aria-label="${esc(o.title || 'График')}">${s}</svg>`;
    return true;
  });
  return html`<div class="chart" id="${id}" style="min-height:${o.height || 220}px"></div>
    <details><summary>Таблицей</summary><div class="scroll"><table><thead><tr><th>Когда</th><th class="n">${names[0]}</th>${two && html`<th class="n">${names[1]}</th>`}</tr></thead>
    <tbody>${rows.map(r => html`<tr><td>${r.long || r.label}</td><td class="n">${f(r.v[0])}</td>${two && html`<td class="n">${f(r.v[1])}</td>`}</tr>`)}</tbody></table></div></details>`;
}
const draw = () => { drawers = drawers.filter(f => f()); };
addEventListener('resize', draw);
addEventListener('toggle', draw, true);

const LEGEND = html`<div class="legend"><span><i></i>Обычный</span><span><i class="lte"></i>Обходы (LTE)</span></div>`;

function timeline(points, w, o = {}) {
  const daily = w.step >= 86400;
  return columns(points.map(p => {
    const d = { day: 'numeric', month: 'short' }, t = { hour: '2-digit', minute: '2-digit' };
    const label = date(p.t, w.step >= 30 * 86400 ? { month: 'short', year: '2-digit' } : daily ? d : w.step > 3600 ? { day: 'numeric', hour: '2-digit', month: 'short' } : t);
    const long = w.step > 86400 ? date(p.t, d) + ' – ' + date(Math.min(p.t + w.step, w.to || Infinity) - 1, { ...d, year: 'numeric' }) : daily ? date(p.t, { ...d, weekday: 'short' }) : date(p.t, { ...d, ...t }) + ' – ' + date(p.t + w.step, t);
    return { label, long, v: [Math.max(0, p.b - p.lte), p.lte], more: p.u ? ['Юзеров=' + nf(p.u)] : [] };
  }), { lw: w.step > 3600 && !daily ? 92 : 64, ...o });
}

const bars = (list, o = {}) => {
  const top = Math.max(...list.map(x => x.b), 1);
  return list.length ? html`<div class="rank">${list.map(x => html`<div class="r"><div>${flag(x.cc)}${x.open ? html`<button class="link" data-open="${x.open}">${x.name}</button>` : x.name}</div>
    <div>${x.approx && '≈ '}${(o.format || bytes)(x.b)}</div>
    <div class="track" data-tip="${tipText(x.name)}|${x.lte > 0 ? `Обычный=${(o.format || bytes)(x.b - x.lte)}|Обходы=${(o.format || bytes)(x.lte)}` : `Всего=${(o.format || bytes)(x.b)}`}"><b style="width:${(x.b - (x.lte || 0)) / top * 100}%${x.lte >= x.b && ';display:none'}"></b>${x.lte > 0 && html`<b class="lte" style="width:${x.lte / top * 100}%"></b>`}</div></div>`)}</div>`
    : html`<p class="dim">${o.empty || 'За этот период трафика нет'}</p>`;
};

const DAYS = ['Пн', 'Вт', 'Ср', 'Чт', 'Пт', 'Сб', 'Вс'];
function heat(p) {
  const top = Math.max(...p.grid.flat(), 1);
  return html`<div class="scroll"><div class="heat">${DAYS.map((d, i) => html`<span>${d}</span>${p.grid[i].map((v, h) => p.seen[i][h]
    ? html`<b style="background:color-mix(in oklab, var(--c1) ${6 + v / top * 94}%, var(--s2))" data-tip="${d}, ${h}:00–${h + 1}:00|В среднем за час=${bytes(v)}|Замеров=${p.seen[i][h]}"></b>`
    : html`<b class="none" data-tip="${d}, ${h}:00–${h + 1}:00|Данных пока нет="></b>`)}`)}
    <span></span>${Array.from({ length: 24 }, (_, h) => html`<span>${h % 3 === 0 ? h : ''}</span>`)}</div></div>
    <p class="small dim" style="margin-top:12px">меньше<i class="ramp"></i>больше, до ${bytes(top)} в час</p>`;
}

// ---------- building blocks ----------
const card = (title, body, o = {}) => html`<section class="card"><div class="head"><h2 class="card-title">${o.icon ? ic(o.icon) : iconFor(title)}<span>${title}</span></h2>${o.side}</div>${o.note && html`<p class="hint">${o.note}</p>`}${body}</section>`;
const kpis = list => html`<div class="g-stats">${list.filter(Boolean).map(([k, v, d]) => html`<div class="card stat"><div class="stat-label">${iconFor(k)}${k}</div><div class="stat-value">${v}</div><div class="stat-sub">${d}</div></div>`)}</div>`;
const note = (t, bad) => html`<div class="note ${bad && 'bad'}" ${bad ? new Safe('role="alert"') : ''}>${ic(bad ? 'error' : 'info')}<div>${t}</div></div>`;
const mini = (b, lte, top) => html`<div class="mini"><b style="width:${Math.max(0, b - lte) / top * 100}%"></b>${lte > 0 && html`<b class="lte" style="width:${lte / top * 100}%"></b>`}</div>`;

// table keeps its own sort and page; cols: {t: title, k: sort key fn, r: render, n: numeric}
const tables = {};
function table(id, rows, cols, o = {}) {
  const old = tables[id] || {};
  tables[id] = { rows, cols, o, sort: old.sort ?? o.sort ?? 0, dir: old.dir ?? -1, show: old.show || o.show || 100 };
  return html`<div class="scroll" id="t-${id}">${tableHTML(id)}</div>`;
}
function tableHTML(id) {
  const t = tables[id], k = t.cols[t.sort].k;
  let rows = t.filter ? t.rows.filter(t.filter) : t.rows;
  if (k) rows = [...rows].sort((a, b) => { const x = k(a), y = k(b); return (typeof x === 'string' ? x.localeCompare(y) : x - y) * t.dir; });
  t.view = rows;
  return html`<table><thead><tr>${t.cols.map((c, i) => html`<th class="${c.n && 'n'}" ${i === t.sort && c.k ? new Safe(`aria-sort="${t.dir < 0 ? 'descending' : 'ascending'}"`) : ''}>${c.k ? html`<button data-sort="${id}:${i}">${c.t}${i === t.sort && (t.dir < 0 ? ' ↓' : ' ↑')}</button>` : c.t}</th>`)}</tr></thead>
    <tbody>${rows.slice(0, t.show).map((r, i) => html`<tr>${t.cols.map(c => html`<td class="${c.n && 'n'}">${c.r(r, i)}</td>`)}</tr>`)}</tbody></table>
    ${!rows.length && html`<p class="dim" style="padding:12px 10px">${t.o.empty || 'Ничего не нашлось'}</p>`}
    ${rows.length > t.show && html`<p style="padding:12px 10px"><button data-more="${id}">Показать ещё (осталось ${nf(rows.length - t.show)})</button></p>`}`;
}
const redraw = id => { const e = $('#t-' + id); if (e) e.innerHTML = tableHTML(id); };

const userLink = u => html`<button class="link" data-open="users/${u.id}">${u.name}</button>`;
const toBar = u => ({ name: u.name, b: u.b, lte: u.lte, open: 'users/' + u.id });

// ---------- pages ----------
const RANGES = [['15m', '15 мин'], ['1h', '1 ч'], ['3h', '3 ч'], ['6h', '6 ч'], ['12h', '12 ч'], ['24h', '24 ч'], ['3d', '3 дня'], ['7d', '7 дней'], ['14d', '14 дней'], ['30d', '30 дней'], ['90d', '90 дней'], ['365d', '365 дней'], ['all', 'Всё время']];
const PDAYS = [['7', '7 дней'], ['14', '14 дней'], ['30', '30 дней'], ['90', '90 дней'], ['365', '365 дней'], ['9999', 'Всё время']];
let range = localStorage.range || '24h', pdays = localStorage.pdays || '30', st = {}, seq = 0;
const getSum = () => api('summary?r=' + range);
const getPat = q => api(`patterns?days=${pdays}&tz=${encodeURIComponent(TZ)}${q || ''}`);
const peak = a => a.indexOf(Math.max(...a));
const hh = h => `${h}:00–${(h + 1) % 24}:00`;

function windowNote(w) {
  if (w.partial) return note(html`За этот период данные ещё неполные: сбор начался ${dt(st.firstPoll)}. Сама Remnawave хранит трафик только по дням, поэтому часы панель считает сама.`);
  if (w.daily) return note(html`${range === 'all' && `Всё время: с ${day(st.began)}, по нодам, которые сейчас есть в панели. `}${range === '365d' && st.began > w.from && `Remnawave работает с ${day(st.began)}, раньше данных нет. `}Период считается целыми сутками UTC, сегодняшний день неполный.${st.filled < st.historyDays && ` История загружается: ${st.filled} из ${st.historyDays} дней.`}`);
  return '';
}

const LIVE_RANGE = 'live';
const userFilter = html`<div class="filters"><input type="search" class="in" id="uq" placeholder="Имя, тег или сквад" aria-label="Поиск"><label class="check"><input type="checkbox" id="ulte">только с обходами</label><button id="csv">${ic('download')}CSV</button></div>`;
const rate = b => { const v = b * 8 / 1e6; return v >= 1000 ? nf(v / 1000, v < 10000 ? 2 : 1) + ' Гбит/с' : nf(v, v < 1 ? 2 : v < 10 ? 1 : 0) + ' Мбит/с'; };
const bigRate = b => { const [n, u] = rate(b).split(' '); return html`${n} <small>${u}</small>`; };

// ---------- sessions ----------
const hm = s => s >= 172800 ? `${nf(Math.floor(s / 86400))} дн ${nf(Math.floor(s % 86400 / 3600))} ч` : s < 3600 ? nf(s / 60) + ' мин' : `${nf(Math.floor(s / 3600))} ч ${nf(Math.floor(s % 3600 / 60))} мин`;
const clock = t => date(t, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
const steady = x => x.steadySecs >= 600 ? html`${rate(x.steadyRate)} <span class="dim">${hm(x.steadySecs)}</span>` : html`<span class="dim">скачет</span>`;
const sessLink = x => html`<button class="link" data-open="sessions/${x.id}/${x.start}">${x.name}</button>`;
const shortEnd = x => date(x.start, { day: 'numeric' }) === date(x.end, { day: 'numeric' }) && x.end - x.start < 86400 ? date(x.end, { hour: '2-digit', minute: '2-digit' }) : clock(x.end);
async function sessPage(by) {
  const r = await api(`sessions?r=${range}&by=${by}`), x = r.rows, len = u => u.end - u.start, top = Math.max(...x.map(by === 'long' ? len : u => u.b), 1);
  const first = x[0], even = [...x].filter(u => u.steadyRate >= 5e6 / 8).sort((a, b) => b.steadySecs - a.steadySecs)[0], bar = v => html`<div class="mini"><b style="width:${v / top * 100}%"></b></div>`;
  const t = table('sess', x, [
    { t: 'Юзер', k: u => u.name.toLowerCase(), r: u => html`${sessLink(u)} ${u.tag && html`<span class="tag">${u.tag}</span>`}${u.count > 1 && html` <span class="dim">из ${u.count}</span>`}` },
    { t: 'Длительность', n: 1, k: len, r: u => html`${hm(len(u))}${by === 'long' && bar(len(u))}` },
    { t: 'Съел', n: 1, k: u => u.b, r: u => html`${bytes(u.b)}${by === 'cost' && bar(u.b)}` },
    { t: 'В среднем', n: 1, k: u => u.avg, r: u => rate(u.avg) },
    { t: 'Ровно держал', n: 1, k: u => u.steadySecs, r: steady },
    { t: 'Пик', n: 1, k: u => u.peak, r: u => rate(u.peak) },
    { t: 'Когда', n: 1, k: u => u.start, r: u => html`${clock(u.start)} – ${u.live ? html`<span class="pos">сейчас</span>` : shortEnd(u)}` },
    { t: 'Нода', k: u => u.nodeName, r: u => u.nodeName },
  ], { sort: by === 'long' ? 1 : 2, empty: 'Сессий за этот период ещё нет' });
  return [null, html`${kpis([
    by === 'long' ? ['Самая долгая', first ? hm(len(first)) : 'нет', first?.name] : ['Самая дорогая', first ? bytes(first.b) : 'нет', first && `${first.name}, за ${hm(len(first))}`],
    ['Идут сейчас', nf(r.open), 'сессий'],
    ['Дольше 3 часов', nf(r.longer[0]), `юзеров, дольше 6 ч: ${nf(r.longer[1])}, дольше 12 ч: ${nf(r.longer[2])}`],
    ['Ровнее всех', even ? rate(even.steadyRate) : 'нет', even && `${even.name} держал ${hm(even.steadySecs)}`],
  ])}
  ${card(by === 'long' ? 'Кто дольше всех сидит в одной сессии' : 'Кто больше всех съел за одну сессию', t, { note: 'Нажми на юзера, чтобы увидеть график скачков. У каждого показана лучшая сессия за период, «из 3» значит, что всего их было три.' })}
  ${note(html`Сессия это время, пока юзер качает с паузами не дольше 10 минут. Сама Remnawave сессий не отдаёт, панель считает их по трафику каждые 2 минуты, с момента подключения. Законченные хранятся 90 дней, если длились от часа или съели от 1 ГБ. «Ровно держал» значит, что скорость отклонялась от средней не больше чем на 30%.`)}`];
}

async function sessCard(c) {
  const s = c.session, pts = c.series.map(p => { const sec = Math.max(60, Math.min(p.t + c.step, s.end) - Math.max(p.t, s.start)); return { t: p.t, sec, v: p.b / sec, lte: p.lte / sec }; });
  const HM = { hour: '2-digit', minute: '2-digit' }, M = 1e6 / 8;
  let jump = { d: 0 };
  pts.forEach((p, i) => { const q = pts[i - 1]; if (q && Math.abs(p.v - q.v) > Math.abs(jump.d)) jump = { d: p.v - q.v, from: q.v, to: p.v, t: p.t }; });
  const levels = [[0, 'до 1 Мбит/с'], [M, '1–5 Мбит/с'], [5 * M, '5–20 Мбит/с'], [20 * M, '20–50 Мбит/с'], [50 * M, '50–100 Мбит/с'], [100 * M, '100–200 Мбит/с'], [200 * M, '200+ Мбит/с']]
    .map(([from, name], i, a) => ({ name, b: pts.filter(p => p.v >= from && p.v < (a[i + 1]?.[0] ?? Infinity)).reduce((x, p) => x + p.sec, 0) })).filter(x => x.b);
  return html`<div class="modal-head"><h1>Сессия ${s.name}</h1>${CLOSE}</div><div class="modal-body stack">
    <div class="facts"><div>${s.live ? html`<span class="st ok">идёт сейчас</span>` : html`<span class="st">закончилась</span>`}</div><div>Начало <span>${clock(s.start)}</span></div>${!s.live && html`<div>Конец <span>${clock(s.end)}</span></div>`}<div><button class="link" data-open="users/${s.id}">Вся статистика юзера</button></div></div>
    ${kpis([['Длительность', hm(s.end - s.start), ''], ['Съел за сессию', bytes(s.b), c.lte > 0 ? `обходы ${c.lteApprox ? '≈ ' : ''}${bytes(c.lte)}` : 'без обходов'],
      ['Средняя скорость', bigRate(s.avg), `пик ${rate(s.peak)}`], ['Ровно держал', s.steadySecs >= 600 ? bigRate(s.steadyRate) : 'скачет', s.steadySecs >= 600 ? hm(s.steadySecs) + ' подряд' : 'скорость всё время меняется'],
      jump.d && ['Самый резкий скачок', bigRate(jump.to), `было ${rate(jump.from)}, ${date(jump.t, HM)}`]])}
    ${card('Скорость по времени', columns(pts.map(p => ({ label: date(p.t, HM), long: clock(p.t) + ' – ' + date(p.t + c.step, HM), v: [Math.max(0, p.v - p.lte), p.lte] })), { format: rate, height: 240, left: 92 }), { side: LEGEND, note: c.step > 300 ? 'По часам: подробности по 5 минут хранятся сутки' : 'Средняя скорость за каждые 5 минут' })}
    <div class="cols">${card('Сколько времени на какой скорости', bars(levels, { format: hm }))}
      ${card('Ноды', bars(c.nodes.map(n => ({ ...n, lte: n.lte ? n.b : 0, open: 'nodes/' + n.id }))))}
      ${card('Хосты', bars(c.hosts.map(h => ({ ...h, lte: h.lte ? h.b : 0 }))))}
      ${card('Другие сессии', c.others.length ? html`<div class="scroll"><table><thead><tr><th>Начало</th><th class="n">Длилась</th><th class="n">Съел</th><th class="n">Средняя</th></tr></thead><tbody>${c.others.map(o => html`<tr><td><button class="link" data-open="sessions/${o.id}/${o.start}">${clock(o.start)}</button></td><td class="n">${hm(o.end - o.start)}</td><td class="n">${bytes(o.b)}</td><td class="n">${rate(o.avg)}</td></tr>`)}</tbody></table></div>` : html`<p class="dim">Других пока нет</p>`)}</div></div>`;
}

const PAGES = {
  now: ['Скорость сейчас', false, async () => {
    const s = await api('summary?r=' + LIVE_RANGE), w = s.window, us = s.users, n = us.length, top = us[0]?.b || 1;
    if (!w.to) return [null, note('Считаю первую скорость. Она появится здесь сама, обычно за 2 минуты.')];
    const M = 1e6 / 8, steps = [[0, 'до 0,1'], [.1 * M, '0,1–1'], [M, '1–5'], [5 * M, '5–20'], [20 * M, '20–50'], [50 * M, '50–100'], [100 * M, '100+']];
    const fast = us.filter(u => u.b >= 20 * M).length, a = s.lteExact ? '' : '≈ ';
    const t = table('users', us, [
      { t: 'Юзер', k: u => u.name.toLowerCase(), r: u => html`${userLink(u)} ${u.tag && html`<span class="tag">${u.tag}</span>`}` },
      { t: 'Скорость', n: 1, k: u => u.b, r: u => html`${rate(u.b)}${mini(u.b, u.lte, top)}` },
      { t: 'Через обходы', n: 1, k: u => u.lte, r: u => u.lte ? html`${u.lteApprox && '≈ '}${rate(u.lte)}` : html`<span class="dim">нет</span>` },
      { t: 'Доля от всех', n: 1, k: u => u.b, r: u => pct(u.b, s.total) },
      { t: 'Нода', k: u => u.topNode, r: u => html`${u.topNode}${u.nodes > 1 && html` <span class="dim">и ещё ${u.nodes - 1}</span>`}` },
      { t: 'Хост', k: u => u.topHost, r: u => u.topHost || html`<span class="dim">неизвестен</span>` },
      { t: 'Статус', k: u => u.status, r: u => status(u.status) },
    ], { sort: 1, empty: 'Сейчас никто не качает' });
    return [null, html`${Date.now() / 1000 - w.to > 600 && note(`Это старая скорость юзеров: последний замер был ${ago(w.to)}.`, true)}
    ${kpis([
      ['Через ноды прямо сейчас', html`<span id="lv-tx">…</span>`, html`<span id="lv-rx"></span>`], ['Онлайн', html`<span id="lv-on">${nf(st.online)}</span>`, `качают ${usersN(n)}`],
      ['Скорость юзеров', bigRate(s.total), `в среднем ${rate(n ? s.total / n : 0)} на юзера`],
      ['Обходы (LTE)', html`${a}${bigRate(s.lte)}`, `${pct(s.lte, s.total)} скорости, ${usersN(s.lteUsers)}`],
      ['Быстрые юзеры', nf(fast), `от 20 Мбит/с, ${pct(us.slice(0, fast).reduce((x, u) => x + u.b, 0), s.total)} всей скорости`],
    ])}
    <div class="cols">${card('Скорость нод вживую', html`<div id="lv-chart"></div>`, { note: 'Отдача всех нод за 10 минут, каждые 10 секунд' })}
      ${card('Ноды вживую', html`<div id="lv-nodes"></div>`, { note: 'Отдача каждой ноды прямо сейчас' })}</div>
    ${card('Кто сколько качает сейчас', t, { side: userFilter, note: `Обновлено в ${date(w.to, { hour: '2-digit', minute: '2-digit', second: '2-digit' })}. Каждая нода отчитывается о своих юзерах раз в 2 минуты, строки меняются сразу после отчёта.` })}
    <div class="cols">
      ${card('Сколько юзеров на какой скорости', columns(steps.map(([from, label], i) => ({ label, long: label + ' Мбит/с', v: [us.filter(u => u.b >= from && u.b < (steps[i + 1]?.[0] ?? Infinity)).length] })), { format: v => nf(v), names: ['Юзеров'], lw: 60, height: 200 }), { note: 'Мбит/с' })}
      ${card('Скорость за 3 часа', columns(s.series.map(p => ({ label: date(p.t, { hour: '2-digit', minute: '2-digit' }), v: [Math.max(0, p.b - p.lte) / 300, p.lte / 300] })), { format: rate, height: 200, left: 92 }), { side: LEGEND })}
      ${card('Хосты', bars(s.hosts.filter(x => x.b).slice(0, 12).map(x => ({ name: x.remark, b: x.b, lte: x.lte ? x.b : 0, approx: x.approx })), { format: rate }))}
    </div>`];
  }],

  overview: ['Обзор', true, async () => {
    const [s, p] = await Promise.all([getSum(), getPat()]);
    const n = s.users.length, hot = peak(p.hour);
    return [s.window, html`${kpis([
      ['Трафик', bytes(s.total), delta(s.total, s.prev)],
      ['Обходы (LTE)', (s.lteExact ? '' : '≈ ') + bytes(s.lte), `${pct(s.lte, s.total)} трафика, ${usersN(s.lteUsers)}`],
      ['Качали', nf(n), `юзеров, ${pct(n, st.users)} от всех ${nf(st.users)}`],
      ['Онлайн сейчас', nf(st.online), `ноды: ${st.nodesUp} из ${st.nodes} на связи`],
      ['В среднем на юзера', bytes(n ? s.total / n : 0), `медиана ${bytes(n ? s.users[n >> 1].b : 0)}`],
      ['Самый нагруженный час', p.hour[hot] ? hh(hot) : 'копим данные', p.hour[hot] ? `в среднем ${bytes(p.hour[hot])} за час` : ''],
    ])}
    ${card('Трафик по времени', timeline(s.series, s.window), { side: LEGEND })}
    <div class="cols">
      ${card('Топ юзеров', bars(s.users.slice(0, 10).map(toBar)), { side: html`<a href="#users" class="all">все</a>` })}
      ${card('Ноды', bars(s.nodes.filter(x => x.b).slice(0, 10).map(x => ({ ...x, open: 'nodes/' + x.id }))), { side: html`<a href="#nodes" class="all">все</a>` })}
      ${card('Хосты', bars(s.hosts.filter(x => x.b).slice(0, 10).map(x => ({ name: x.remark, b: x.b, lte: x.lte ? x.b : 0, approx: x.approx }))), { side: html`<a href="#hosts" class="all">все</a>` })}
      ${card('Когда качают', columns(p.hour.map((v, h) => ({ label: String(h), long: hh(h), v: [v - p.hourLte[h], p.hourLte[h]] })), { lw: 30, height: 200 }), { note: 'Средний трафик за час, по твоему времени', side: html`<a href="#time" class="all">подробнее</a>` })}
    </div>`];
  }],

  long: ['Долгие сессии', true, () => sessPage('long')],
  cost: ['Дорогие сессии', true, () => sessPage('cost')],

  users: ['Юзеры', true, async () => {
    const s = await getSum(), n = s.users.length, top = s.users[0]?.b || 1;
    const part = q => { const k = Math.max(1, Math.ceil(n * q)); return n ? pct(s.users.slice(0, k).reduce((a, u) => a + u.b, 0), s.total) : '0%'; };
    const G = 2 ** 30, steps = [[0, 'до 100 МБ'], [.1 * G, '0,1–1 ГБ'], [G, '1–5 ГБ'], [5 * G, '5–20 ГБ'], [20 * G, '20–50 ГБ'], [50 * G, '50–100 ГБ'], [100 * G, '100+ ГБ']];
    const dist = steps.map(([from, label], i) => ({ label, v: [s.users.filter(u => u.b >= from && u.b < (steps[i + 1]?.[0] ?? Infinity)).length] }));
    const t = table('users', s.users, [
      { t: 'Юзер', k: u => u.name.toLowerCase(), r: (u, i) => html`${userLink(u)} ${u.tag && html`<span class="tag">${u.tag}</span>`}` },
      { t: 'Трафик', n: 1, k: u => u.b, r: u => html`${bytes(u.b)}${mini(u.b, u.lte, top)}` },
      { t: 'Доля', n: 1, k: u => u.b, r: u => pct(u.b, s.total) },
      { t: 'Обходы', n: 1, k: u => u.lte, r: u => u.lte ? html`${u.lteApprox && '≈ '}${bytes(u.lte)}` : html`<span class="dim">нет</span>` },
      { t: 'К прошлому', n: 1, k: u => u.b - u.prev, r: u => u.prev ? (u.b >= u.prev ? '+' : '−') + bytes(Math.abs(u.b - u.prev)) 
        : html`<span class="dim">${s.prev ? 'не качал' : 'нет данных'}</span>` },
      { t: 'Чаще всего нода', k: u => u.topNode, r: u => html`${u.topNode}${u.nodes > 1 && html` <span class="dim">и ещё ${u.nodes - 1}</span>`}` },
      { t: 'Чаще всего хост', k: u => u.topHost, r: u => u.topHost || html`<span class="dim">неизвестен</span>` },
      { t: 'Статус', k: u => u.status, r: u => status(u.status) },
      { t: 'Был онлайн', n: 1, k: u => u.online, r: u => ago(u.online) },
    ], { sort: 1 });
    return [s.window, html`${kpis([
      ['Качали', nf(n), `юзеров из ${nf(st.users)}`], ['Топ 1% забирает', part(.01), 'всего трафика'], ['Топ 10% забирает', part(.1), 'всего трафика'],
      ['Медиана', bytes(n ? s.users[n >> 1].b : 0), `среднее ${bytes(n ? s.total / n : 0)}`],
    ])}
    ${card('Топ юзеров', t, { side: userFilter })}
    <div class="cols">
      ${card('Сколько юзеров в каком объёме', columns(dist, { format: v => nf(v), names: ['Юзеров'], lw: 76, height: 200 }))}
      ${card('По сквадам', bars(s.squads.slice(0, 12).map(x => ({ name: `${x.name} · ${usersN(x.users)}`, b: x.b }))))}
      ${card('По тегам юзеров', bars(s.tags.slice(0, 12).map(x => ({ name: `${x.name} · ${usersN(x.users)}`, b: x.b }))))}
    </div>`];
  }],

  nodes: ['Ноды', true, async () => {
    const s = await getSum(), top = s.nodes[0]?.b || 1;
    const group = f => Object.values(s.nodes.reduce((a, x) => { const k = f(x) || 'не указан'; (a[k] ||= { name: k, b: 0, lte: 0 }).b += x.b; a[k].lte += x.lte; return a; }, {})).sort((a, b) => b.b - a.b);
    const speed = x => x.live?.system?.stats.interface;
    const t = table('nodes', s.nodes, [
      { t: 'Нода', k: x => x.name, r: x => html`${flag(x.cc)}<button class="link" data-open="nodes/${x.id}">${x.name}</button>` },
      { t: 'Состояние', k: x => +!!x.live?.isConnected, r: x => !x.live ? html`<span class="st">удалена</span>` : x.live.isDisabled ? html`<span class="st">выключена</span>` : x.live.isConnected ? html`<span class="st ok">на связи</span>` : html`<span class="st bad">нет связи</span>` },
      { t: 'Трафик', n: 1, k: x => x.b, r: x => html`${bytes(x.b)}${mini(x.b, x.lte, top)}` },
      { t: 'Обходы', n: 1, k: x => x.lte, r: x => x.lte ? bytes(x.lte) : html`<span class="dim">нет</span>` },
      { t: 'Юзеров', n: 1, k: x => x.users, r: x => nf(x.users) },
      { t: 'Онлайн', n: 1, k: x => x.live?.usersOnline || 0, r: x => nf(x.live?.usersOnline) },
      { t: 'Скорость ↓ / ↑', n: 1, k: x => (speed(x)?.rxBytesPerSec || 0) + (speed(x)?.txBytesPerSec || 0), r: x => speed(x) ? `${mbit(speed(x).rxBytesPerSec)} / ${mbit(speed(x).txBytesPerSec)}` : html`<span class="dim">нет данных</span>` },
      { t: 'Память', n: 1, k: x => x.live?.system ? x.live.system.stats.memoryUsed / x.live.system.info.memoryTotal : 0, r: x => x.live?.system ? pct(x.live.system.stats.memoryUsed, x.live.system.info.memoryTotal) : '' },
      { t: 'Нагрузка', n: 1, k: x => x.live?.system?.stats.loadAvg?.[0] || 0, r: x => x.live?.system ? html`${nf(x.live.system.stats.loadAvg?.[0], 2)} <span class="dim">на ${x.live.system.info.cpus} CPU</span>` : '' },
      { t: 'Главный юзер', k: x => x.topB, r: x => x.topId ? html`${userLink({ id: x.topId, name: x.topUser })} <span class="dim">${bytes(x.topB)}</span>` : '' },
    ], { sort: 2 });
    return [s.window, html`${card('Все ноды', t, { side: LEGEND })}
      <div class="cols">${card('По странам', bars(group(x => x.cc).map(x => ({ ...x, cc: x.name, name: land(x.name) }))))}${card('По провайдерам', bars(group(x => x.provider)))}</div>`];
  }],

  hosts: ['Хосты', true, async () => {
    const s = await getSum(), top = s.hosts[0]?.b || 1;
    const t = table('hosts', s.hosts, [
      { t: 'Хост', k: x => x.remark, r: x => html`${x.remark} ${x.tags.map(g => html`<span class="tag ${x.lte && 'lte'}">${g}</span> `)}<div class="dim small">${x.address}</div>` },
      { t: 'Трафик', n: 1, k: x => x.b, r: x => html`${x.approx && '≈ '}${bytes(x.b)}${mini(x.b, x.lte ? x.b : 0, top)}` },
      { t: 'Доля', n: 1, k: x => x.b, r: x => pct(x.b, s.total) },
      { t: 'Юзеров', n: 1, k: x => x.users, r: x => html`${x.approx && 'до '}${nf(x.users)}` },
      { t: 'Ноды', k: x => x.nodes.join(), r: x => x.nodes.length ? html`${x.nodes.slice(0, 3).join(', ')}${x.nodes.length > 3 && html` <span class="dim">и ещё ${x.nodes.length - 3}</span>`}` : html`<span class="dim">не найдены</span>` },
      { t: 'Состояние', k: x => +x.off, r: x => x.off ? html`<span class="st">выключен</span>` : x.hidden ? html`<span class="st warn">скрыт</span>` : html`<span class="st ok">включён</span>` },
    ], { sort: 1 });
    return [s.window, html`${note(html`Remnawave считает трафик по нодам, а не по хостам. Если юзеру на ноде доступен один хост, цифра точная. Если несколько, трафик делится по загрузке их инбаундов и помечен «≈». Точнее всего будет, если у каждого хоста в Remnawave указана нода и свой инбаунд.${s.noHost > 0 && ` Без известного хоста: ${bytes(s.noHost)}.`}`)}
      ${card('Все хосты', t, { side: LEGEND })}`];
  }],

  lte: ['Обходы LTE', true, async () => {
    const s = await getSum(), us = s.users.filter(u => u.lte > 0).sort((a, b) => b.lte - a.lte), only = us.filter(u => u.lte >= u.b * .999).length, a = s.lteExact ? '' : '≈ ';
    if (!st.lteHosts && !s.lte) return [s.window, note(html`Не нашёл ни одного хоста с тегом LTE. Поставь хостам обходов тег, в котором есть «LTE», и они появятся здесь после следующего опроса (раз в 2 минуты).`)];
    const t = table('lte', us, [
      { t: 'Юзер', k: u => u.name.toLowerCase(), r: userLink },
      { t: 'Через обходы', n: 1, k: u => u.lte, r: u => html`${u.lteApprox && '≈ '}${bytes(u.lte)}${mini(u.lte, u.lte, us[0]?.lte || 1)}` },
      { t: 'Весь трафик', n: 1, k: u => u.b, r: u => bytes(u.b) },
      { t: 'Доля обходов', n: 1, k: u => u.lte / u.b, r: u => pct(u.lte, u.b) },
      { t: 'Статус', k: u => u.status, r: u => status(u.status) },
      { t: 'Был онлайн', n: 1, k: u => u.online, r: u => ago(u.online) },
    ], { sort: 1 });
    return [s.window, html`${kpis([
      ['Через обходы', a + bytes(s.lte), delta(s.lte, s.ltePrev)], ['Доля от всего', pct(s.lte, s.total), `всего ${bytes(s.total)}`],
      ['Пользуются', nf(us.length), `юзеров, ${pct(us.length, s.users.length)} из качавших`], ['Сидят только на обходах', nf(only), 'юзеров'],
      ['В среднем на юзера', bytes(us.length ? s.lte / us.length : 0), ''],
    ])}
    ${card('Трафик обходов по времени', timeline(s.series.map(p => ({ ...p, b: p.lte, u: 0 })), s.window, { names: ['Обычный', 'Обходы'] }))}
    ${card('Кто сколько юзает обходы', t, { note: !s.lteExact && '«≈» значит, что на ноде у юзера есть и обход, и обычный хост, поэтому доля оценена по загрузке инбаундов.' })}
    <div class="cols">${card('Хосты обходов', bars(s.hosts.filter(h => h.lte).map(h => ({ name: h.remark, b: h.b, lte: h.b, approx: h.approx }))))}
      ${card('На каких нодах', bars(s.nodes.filter(n => n.lte > 0).sort((x, y) => y.lte - x.lte).map(n => ({ name: n.name, cc: n.cc, b: n.lte, lte: n.lte, open: 'nodes/' + n.id }))))}</div>`];
  }],

  time: ['Время', false, async () => {
    const p = await getPat(), hot = peak(p.hour), seenH = p.hour.map((v, h) => p.seen.some(d => d[h]) ? v : Infinity), cold = seenH.indexOf(Math.min(...seenH)), on = peak(p.online), wd = peak(p.weekday);
    const sumH = p.hour.reduce((a, b) => a + b, 0), slice = (a, b) => p.hour.slice(a, b).reduce((x, y) => x + y, 0);
    const hours = (a, o) => columns(a.map((v, h) => ({ label: String(h), long: hh(h), v: [].concat(v) })), { lw: 30, height: 200, ...o });
    return [null, html`${p.hours < 168 && note(html`Пока накоплено часов: ${p.hours}. Чтобы сравнивать дни недели по часам, нужна хотя бы неделя.`)}
      ${kpis([
        ['Больше всего качают', p.hour[hot] ? hh(hot) : 'копим данные', `в среднем ${bytes(p.hour[hot])} за час`], ['Тише всего', sumH ? hh(cold) : 'копим данные', `в среднем ${bytes(p.hour[cold])} за час`],
        ['Больше всего онлайн', p.online[on] ? hh(on) : 'копим данные', `в среднем ${nf(p.online[on])}`], ['Самый активный день', p.weekday[wd] ? DAYS[wd] : 'копим данные', `в среднем ${bytes(p.weekday[wd])}`],
      ])}
      ${card('Часы и дни недели', heat(p), { note: 'Средний трафик за час, по твоему времени. Считается с ' + dt(p.since) })}
      <div class="cols">
        ${card('Трафик по часам', hours(p.hour.map((v, h) => [v - p.hourLte[h], p.hourLte[h]])), { side: LEGEND })}
        ${card('Сколько юзеров качает в этот час', hours(p.users, { format: v => nf(v), names: ['Юзеров'] }))}
        ${card('Одновременно онлайн', hours(p.online, { format: v => nf(v), names: ['Онлайн'] }))}
        ${card('По дням недели', columns(p.weekday.map((v, i) => ({ label: DAYS[i], v: [v] })), { names: ['В среднем за день'], height: 200, lw: 30 }), { note: 'По суточной истории Remnawave, сутки UTC' })}
        ${card('Части дня', bars([['Ночь, 0–6', 0, 6], ['Утро, 6–12', 6, 12], ['День, 12–18', 12, 18], ['Вечер, 18–24', 18, 24]].map(([name, a, b]) => ({ name: `${name} · ${pct(slice(a, b), sumH)}`, b: slice(a, b) }))), { note: 'Сколько в среднем уходит за каждую часть суток' })}
      </div>`];
  }],

  alerts: ['Внимание', false, async () => {
    const r = await api('insights'), t = (id, list, cols, empty) => table(id, list, [{ t: 'Юзер', k: u => u.name.toLowerCase(), r: userLink }, ...cols], { sort: 1, empty, show: 10 });
    const c = (title, n, note, body) => card(`${title}${n ? ` · ${nf(n)}` : ''}`, body, { note });
    return [null, html`${kpis([...Object.entries(r.statuses).map(([k, v]) => ['Юзеры: ' + (STATUS[k]?.[1] || k), nf(v), pct(v, st.users) + ' от всех']), ['Ни разу не подключались', nf(r.counts.never), 'активны, но пустые']])}
      <div class="cols">
      ${c('Резкий рост', r.counts.spikes, 'Сегодня больше 2 ГБ и втрое выше своего среднего дня', t('a1', r.spikes, [
        { t: 'Сегодня', n: 1, k: u => u.a, r: u => bytes(u.a) }, { t: 'Обычно за день', n: 1, k: u => u.b, r: u => u.b ? bytes(u.b) : 'не качал' }], 'Всё спокойно'))}
      ${c('Почти упёрлись в лимит', r.counts.limits, 'Потрачено больше 80% лимита', t('a2', r.limits, [
        { t: 'Потрачено', n: 1, k: u => u.a / u.b, r: u => html`${pct(u.a, u.b)} <span class="dim">из ${bytes(u.b)}</span>` }, { t: 'Хватит на', n: 1, k: u => u.t, r: u => u.t < 0 ? html`<span class="dim">не качает</span>` : u.t === 0 ? 'меньше дня' : nf(u.t) + ' дн' }], 'Таких нет'))}
      ${c('Подписка кончается за 3 дня', r.counts.expiring, '', t('a3', r.expiring, [
        { t: 'За неделю', n: 1, k: u => u.a, r: u => bytes(u.a) }, { t: 'Кончается', n: 1, k: u => u.t, r: u => dt(u.t) }], 'Таких нет'))}
      ${c('Перестали пользоваться', r.counts.sleeping, 'Подписка активна, но неделю не заходили', t('a4', r.sleeping, [
        { t: 'Скачал за всё время', n: 1, k: u => u.a, r: u => bytes(u.a) }, { t: 'Был онлайн', n: 1, k: u => u.t, r: u => ago(u.t) }], 'Таких нет'))}
      ${c('Новые за неделю', r.counts.new, '', t('a5', r.new, [
        { t: 'Скачал', n: 1, k: u => u.a, r: u => bytes(u.a) }, { t: 'Создан', n: 1, k: u => u.t, r: u => dt(u.t) }], 'Новых нет'))}
      ${c('Рекордсмены за всё время', 0, '', t('a6', r.lifetime, [
        { t: 'Всего', n: 1, k: u => u.a, r: u => bytes(u.a) }, { t: 'Создан', n: 1, k: u => u.t, r: u => day(u.t) }]))}
      </div>`];
  }],

  system: ['Устройства и панель', false, async () => {
    const r = await api('system');
    // Another Remnawave version may answer differently: one odd section must not take down the page.
    const safe = (f, other) => { try { return f(); } catch { return other; } };
    const sec = (k, title, f, o) => r[k]?.error ? card(title, html`<p class="dim">${r[k].error}</p>`) : r[k] ? card(title, safe(() => f(r[k]), html`<p class="dim">Эта версия Remnawave отдаёт данные в другом формате</p>`), o) : '';
    const cnt = (l, n = 'name', v = 'count') => bars(l.map(x => ({ name: x[n] || 'неизвестно', b: x[v] })), { format: x => nf(x), empty: 'Данных нет' });
    const s = r.stats?.error ? null : r.stats, hw = r.hwid?.error ? null : r.hwid, apps = {};
    safe(() => hw?.byPlatform.forEach(p => p.byApp.forEach(a => apps[a.app] = (apps[a.app] || 0) + a.count)));
    const BW = { bandwidthLastTwoDays: 'Сегодня и вчера', bandwidthLastSevenDays: '7 дней', bandwidthLast30Days: '30 дней', bandwidthCalendarMonth: 'Месяц', bandwidthCurrentYear: 'Год' };
    return [null, html`${s && safe(() => kpis([
      ['Онлайн сейчас', nf(s.onlineStats.onlineNow), `за сутки ${nf(s.onlineStats.lastDay)}, за неделю ${nf(s.onlineStats.lastWeek)}`], ['Всего юзеров', nf(s.users.totalUsers), `ни разу не были: ${nf(s.onlineStats.neverOnline)}`],
      ['Трафик за всё время', bytes(s.nodes.totalBytesLifetime), ''], hw && ['Устройств', nf(hw.stats.totalHwidDevices), `в среднем ${nf(hw.stats.averageHwidDevicesPerUser, 1)} на юзера`],
      ['Память сервера', pct(s.memory.used, s.memory.total), `${s.cpu.cores} CPU, работает ${dur(s.uptime)}`], r.meta?.version && ['Remnawave', r.meta.version, ''],
    ]), '')}
    <div class="cols">
      ${sec('bandwidth', 'Трафик по данным Remnawave', b => html`<table><thead><tr><th>Период</th><th class="n">Сейчас</th><th class="n">Раньше</th><th class="n">Разница</th></tr></thead><tbody>${Object.entries(BW).filter(([k]) => b[k]).map(([k, n]) => html`<tr><td>${n}</td><td class="n">${b[k].current}</td><td class="n">${b[k].previous}</td><td class="n">${b[k].difference}</td></tr>`)}</tbody></table>`)}
      ${sec('digest', 'За последние 24 часа', d => html`<table><tbody><tr><td>Новых юзеров</td><td class="n">${nf(d.users.createdCount)}</td></tr><tr><td>Истекло подписок</td><td class="n">${nf(d.users.expiredCount)}</td></tr><tr><td>Трафик</td><td class="n">${bytes(d.traffic.totalBytes)}</td></tr><tr><td>Из него новые юзеры</td><td class="n">${bytes(d.traffic.byUsersCreatedInRangeBytes)}</td></tr><tr><td>Новых устройств</td><td class="n">${nf(d.hwidDevices.createdCount)}</td></tr></tbody></table>`)}
      ${sec('hwid', 'Платформы', h => cnt(h.byPlatform, 'platform'))}
      ${hw && card('Приложения на устройствах', cnt(Object.entries(apps).map(([name, count]) => ({ name, count })).sort((a, b) => b.count - a.count)))}
      ${sec('hwidTop', 'У кого больше всего устройств', h => bars(h.users.slice(0, 15).map(u => ({ name: u.username, b: u.devicesCount, open: 'users/' + u.id })), { format: x => nf(x), empty: 'Устройств нет' }))}
      ${sec('subs', 'Обновления подписок по часам', x => columns(x.hourlyRequestStats.map(h => ({ label: date(iso(h.dateTime), { hour: '2-digit', minute: '2-digit' }), long: dt(iso(h.dateTime)), v: [h.requestCount] })), { format: v => nf(v), names: ['Запросов'], height: 200 }))}
      ${sec('subs', 'Чем обновляют подписку', x => cnt(x.byParsedApp, 'app'))}
      ${sec('torrent', 'Торренты', x => html`<p class="dim" style="margin-bottom:12px">Срабатываний: ${nf(x.stats.totalReports)}, за сутки ${nf(x.stats.reportsLast24Hours)}, юзеров ${nf(x.stats.distinctUsers)}</p>${bars(x.topUsers.map(u => ({ name: u.username, b: u.total, open: 'users/' + u.userId })), { format: v => nf(v), empty: 'Никого не поймали' })}`)}
      ${sec('recap', 'Итого', x => html`<table><tbody><tr><td>Юзеров за месяц</td><td class="n">${nf(x.thisMonth.users)}</td></tr><tr><td>Трафик за месяц</td><td class="n">${size(x.thisMonth.traffic)}</td></tr><tr><td>Трафик всего</td><td class="n">${size(x.total.traffic)}</td></tr><tr><td>Нод, стран</td><td class="n">${nf(x.total.nodes)}, ${nf(x.total.distinctCountries)}</td></tr><tr><td>CPU и память нод</td><td class="n">${nf(x.total.nodesCpuCores)} ядер, ${size(x.total.nodesRam)}</td></tr><tr><td>Панель работает с</td><td class="n">${day(iso(x.initDate))}</td></tr></tbody></table>`)}
      ${sec('billing', 'Оплата серверов', x => html`<p class="dim" style="margin-bottom:12px">За месяц ${nf(x.stats.currentMonthPayments, 2)}, всего ${nf(x.stats.totalSpent, 2)}</p><table><tbody>${[...x.billingNodes].sort((a, b) => iso(a.nextBillingAt) - iso(b.nextBillingAt)).map(b => html`<tr><td>${b.name || b.node?.name}</td><td>${b.provider?.name}</td><td class="n">${day(iso(b.nextBillingAt))}</td></tr>`)}</tbody></table>`)}
      ${sec('http', 'Запросы к API Remnawave', x => bars([...x.routes].sort((a, b) => b.count - a.count).slice(0, 12).map(y => ({ name: `${y.method} ${y.route}`, b: y.count })), { format: v => nf(v) }))}
      ${sec('health', 'Процессы панели', x => html`<table><thead><tr><th>Процесс</th><th class="n">Память</th><th class="n">Задержка p99</th><th class="n">Работает</th></tr></thead><tbody>${x.runtimeMetrics.map(y => html`<tr><td>${y.instanceType}</td><td class="n">${bytes(y.rss)}</td><td class="n">${nf(y.eventLoopP99Ms, 1)} мс</td><td class="n">${dur(y.uptime)}</td></tr>`)}</tbody></table>`)}
    </div>`];
  }],

  settings: ['Настройки', false, async () => {
    const j = await api('jobs'), tgm = j.telegram, bk = j.backup;
    return [null, html`
    ${bk.error && note(`Не получилось: ${bk.error}`, true)}
    <div class="cols">
    ${card('Telegram', html`<p class="dim small" style="margin-bottom:14px">${tgm.on ? html`Подключена группа «${tgm.title}», ${tgm.topics ? `тем: ${tgm.topics}` : 'темы в ней выключены'}. ${tgm.last ? `Последняя отправка за ${tgm.last}.` : 'Первая отправка будет ночью.'}` : 'Каждую ночь бот присылает сводку дня, долгие сессии, дорогие сессии и бекап, каждое в свою тему.'}</p>
      <form class="form" id="tg">
      <label class="field">Токен бота<input class="in mono" name="token" type="password" autocomplete="off" placeholder="${tgm.on ? 'Сохранён, оставь пустым' : 'от @BotFather'}" ${tgm.on ? '' : new Safe('required')}></label>
      <label class="field">ID группы<input class="in mono" name="chat" autocomplete="off" placeholder="Пусто: найду сам" value="${tgm.chat}"></label>
      <div class="filters"><button class="primary">${tgm.on ? 'Сохранить' : 'Подключить'}</button>${tgm.on && html`<button type="button" id="tg-send">Отправить всё сейчас</button><button type="button" id="tg-off">Отключить</button>`}</div><p id="tg-msg" role="status"></p></form>
      ${!tgm.on && html`<ol class="steps"><li>Создай бота у @BotFather и скопируй токен.</li><li>Создай группу и включи в ней темы.</li><li>Добавь бота админом с правом «Управление темами» и напиши в группе /start.</li><li>Вставь токен сюда, темы создадутся сами.</li></ol>`}`)}
    ${card('Бекапы', html`<p class="dim small" style="margin-bottom:14px">Каждую ночь сохраняется вчерашний день, на сервере лежат последние 30 файлов. ${bk.files ? `Сейчас ${bk.files}, вместе ${bytes(bk.size)}, последний за ${bk.last}.` : 'Первый появится после следующего опроса.'}</p>
      <a class="btn" href="/api/backup" download>${ic('download')}Скачать полный бекап</a>
      <p class="dim small" style="margin-top:14px">Внутри вся статистика и список юзеров. Пароля, API-токена и токена бота в бекапе нет.</p>`)}
    </div>
    ${card('Дизайн', html`<div class="looks"><button data-look="amethyst" aria-pressed="${LOOK.style === 'amethyst'}"><div class="shot am"><div><i></i><i></i><i></i></div><i></i><i></i></div><span>Amethyst</span></button>
      <button data-look="remna" aria-pressed="${LOOK.style === 'remna'}"><div class="shot rw"><i></i><div><i></i><i></i><i></i></div><i></i></div><span>Remnawave</span></button></div>
      <div class="themes">${Object.entries(LOOK.themes).map(([k, n]) => html`<button data-theme-set="${k}" aria-pressed="${k === LOOK.theme}"><i data-theme="${k}"></i>${n}</button>`)}</div>`)}
    ${card('Подключение к Remnawave', html`<form class="form" id="conn">
      <label class="field">Адрес панели<input class="in mono" name="url" type="url" required placeholder="https://panel.example.com" value="${st.url}"></label>
      <label class="field">API-токен<input class="in mono" name="token" type="password" autocomplete="off" placeholder="${st.configured ? 'Сохранён, оставь пустым' : ''}" ${st.configured ? '' : new Safe('required')}></label>
      <label class="field">Доп. заголовок, если панель закрыта прокси<input class="in mono" name="header" autocomplete="off" placeholder="${st.header ? 'Сохранён, оставь пустым' : 'Cookie: имя=значение'}"></label>
      ${st.header && html`<label class="check"><input type="checkbox" name="clear">убрать доп. заголовок</label>`}
      ${st.configured && html`<label class="check"><input type="checkbox" name="wipe">это другая панель, стереть накопленную статистику</label>`}
      <div><button class="primary">Подключить</button></div><p id="conn-msg" role="status"></p></form>`)}
    ${card('Где взять токен', html`<ol class="steps"><li>Открой Remnawave, раздел «API-токены».</li><li>Создай токен. Если просит права, хватит чтения: ноды, хосты, юзеры, сквады, статистика, система, HWID.</li><li>Чтобы видеть IP юзера, добавь право на connections.</li></ol>`)}
    ${card('Сбор данных', html`<div class="facts"><div>Последний опрос: <span>${ago(st.lastPoll)}</span></div><div>Часы считаются с: <span>${dt(st.firstPoll)}</span></div><div>История: <span>${st.filled} из ${st.historyDays} дней</span></div><div>Хостов: <span>${st.hosts}, обходов ${st.lteHosts}</span></div></div>`)}
    <div><button id="logout">Выйти</button></div>`];
  }],
};
const mbit = b => nf(b * 8 / 1e6, b < 1e6 ? 1 : 0) + ' Мбит/с';
const size = v => /^\d+(\.\d+)?$/.test(v) ? bytes(v) : v;

// ---------- cards in the side dialog ----------
const dlg = $('#dlg');
const CLOSE = html`<button class="icon" data-close aria-label="Закрыть">${ic('close')}</button>`;
async function openCard(path) {
  const my = ++seq;
  if (!dlg.open) { dlg.innerHTML = html`<div class="modal-head"><h1>Загружаю…</h1>${CLOSE}</div>`; dlg.showModal(); }
  dlg.dataset.path = path;
  try {
    const [kind, id] = path.split('/'), c = await api(`${path}?r=${range}`), body = kind === 'users' ? await userCard(c, id) : kind === 'sessions' ? await sessCard(c) : await nodeCard(c, id);
    if (my !== seq || !dlg.open) return;
    dlg.innerHTML = body;
    dlg.scrollTop = 0;
    draw();
    if (kind === 'users') userExtra(id);
  } catch (e) { dlg.innerHTML = html`<div class="modal-head"><h1>Не получилось</h1>${CLOSE}</div><div class="modal-body">${note(e.message, true)}</div>`; }
}
const rangeName = () => RANGES.find(r => r[0] === range)[1].toLowerCase();

async function userCard(c, id) {
  const p = await getPat('&user=' + id), u = c.user, t = u.userTraffic, used = u.trafficLimitBytes ? t.usedTrafficBytes / u.trafficLimitBytes : 0;
  const days = c.days.filter(d => d.b).length, sum = c.days.reduce((a, d) => a + d.b, 0), hot = peak(p.hour);
  return html`<div class="modal-head"><h1>${u.username}</h1>${CLOSE}</div><div class="modal-body stack"><div><div class="facts"><div>${status(u.deleted ? 'DELETED' : u.status)}</div><div>ID <span>${u.id}</span></div>${u.telegramId && html`<div>Telegram <span>${u.telegramId}</span></div>`}${u.email && html`<div>${u.email}</div>`}${u.tag && html`<div>Тег <span>${u.tag}</span></div>`}
      ${u.activeInternalSquads?.length > 0 && html`<div>Сквады <span>${u.activeInternalSquads.map(s => s.name).join(', ')}</span></div>`}<div>Создан <span>${day(iso(u.createdAt))}</span></div><div>Подписка до <span>${day(iso(u.expireAt))}</span></div><div>Был онлайн <span>${ago(iso(t.onlineAt))}</span></div></div>
      ${u.description && html`<p class="dim small" style="margin-top:6px">${u.description}</p>`}</div>
    ${kpis([[`За ${rangeName()}`, bytes(c.b), c.rank ? `${nf(c.rank)} место из ${nf(c.of)}` : 'не качал'], ['Обходы (LTE)', (c.lteApprox ? '≈ ' : '') + bytes(c.lte), pct(c.lte, c.b) + ' его трафика'],
      ['В среднем за день', bytes(days ? sum / days : 0), `качал ${plural(days, 'день', 'дня', 'дней')} из 30`], ['Скорость сейчас', c.speed ? bigRate(c.speed) : 'не качает', 'за последние 2 минуты'], ['За всё время', bytes(t.lifetimeUsedTrafficBytes), ''], ['Любимый час', p.hour[hot] ? hh(hot) : 'копим данные', '']])}
    ${u.trafficLimitBytes > 0 && card('Лимит', html`${bytes(t.usedTrafficBytes)} из ${bytes(u.trafficLimitBytes)}, ${pct(used, 1)}<div class="meter"><b class="${used > .95 ? 'bad' : used > .8 && 'warn'}" style="width:${Math.min(100, used * 100)}%"></b></div>`)}
    <div class="cols">${card('Ноды', bars(c.nodes.map(n => ({ ...n, lte: n.lte ? n.b : 0, open: 'nodes/' + n.id }))))}
      ${card('Хосты', bars(c.hosts.map(h => ({ ...h, lte: h.lte ? h.b : 0 }))), { note: c.hosts.some(h => h.approx) && '«≈» — оценка: на ноде ему доступно несколько хостов' })}</div>
    ${card('Трафик за ' + rangeName(), timeline(c.series, c.window, { height: 180 }), { side: LEGEND })}
    ${card('Последние 30 дней', timeline(c.days, { step: 86400 }, { height: 180 }))}
    ${card('В какое время сидит', heat(p))}
    <div id="extra" class="stack"><p class="dim">Загружаю устройства…</p></div></div>`;
}

async function userExtra(id) {
  const out = await api(`users/${id}/extra`).catch(e => ({ devices: { error: e.message }, subs: { error: e.message } })), el = $('#extra');
  if (!el || dlg.dataset.path !== 'users/' + id) return;
  const sec = (title, d, f) => card(title, d.error ? html`<p class="dim">${d.error}</p>` : f(d));
  el.innerHTML = html`${card('IP-адреса сейчас', html`<div id="ips"><button data-ips="${id}">Спросить у нод</button></div>`)}
    ${sec('Устройства', out.devices, d => d.devices.length ? html`<div class="scroll"><table><thead><tr><th>Устройство</th><th>Приложение</th><th>IP</th><th class="n">Обновлялось</th></tr></thead><tbody>${d.devices.map(x => html`<tr><td>${x.deviceModel || 'неизвестно'} <span class="dim">${x.platform} ${x.osVersion}</span></td><td>${x.userAgent}</td><td>${x.requestIp}</td><td class="n">${dt(iso(x.updatedAt))}</td></tr>`)}</tbody></table></div>` : html`<p class="dim">Устройств нет</p>`)}
    ${sec('Последние обновления подписки', out.subs, d => d.records.length ? html`<div class="scroll"><table><tbody>${d.records.map(x => html`<tr><td>${dt(iso(x.requestAt))}</td><td>${x.requestIp}</td><td>${x.userAgent}</td></tr>`)}</tbody></table></div>` : html`<p class="dim">Подписку ещё не обновляли</p>`)}`;
}

async function nodeCard(c, id) {
  const p = await getPat('&node=' + id), n = c.node, l = n.live, i = l?.system?.info, s = l?.system?.stats;
  return html`<div class="modal-head"><h1>${flag(n.cc)}${n.name}</h1>${CLOSE}</div><div class="modal-body stack"><div class="facts">
      <div>${!l ? html`<span class="st">удалена</span>` : l.isConnected ? html`<span class="st ok">на связи</span>` : html`<span class="st bad">нет связи${l.lastStatusMessage && ': ' + l.lastStatusMessage}</span>`}</div>
      ${l && html`<div>Адрес <span>${l.address}</span></div>`}${n.provider && html`<div>Провайдер <span>${n.provider}</span></div>`}${l?.versions && html`<div>Xray <span>${l.versions.xray}</span></div>`}${l?.consumptionMultiplier > 0 && html`<div>Множитель <span>${l.consumptionMultiplier}</span></div>`}${s && html`<div>Аптайм <span>${dur(s.uptime)}</span></div>`}</div>
    ${kpis([[`За ${rangeName()}`, bytes(n.b), delta(n.b, n.prev)], ['Обходы (LTE)', bytes(n.lte), pct(n.lte, n.b)], ['Юзеров', nf(n.users), `онлайн сейчас ${nf(l?.usersOnline)}`],
      s?.interface && ['Скорость сейчас', mbit(s.interface.rxBytesPerSec + s.interface.txBytesPerSec), `↓ ${mbit(s.interface.rxBytesPerSec)}, ↑ ${mbit(s.interface.txBytesPerSec)}`],
      s && ['Нагрузка', nf(s.loadAvg?.[0], 2), `${i.cpus} CPU, память ${pct(s.memoryUsed, i.memoryTotal)}`]])}
    ${l?.trafficLimitBytes > 0 && card('Лимит ноды', html`${bytes(l.trafficUsedBytes)} из ${bytes(l.trafficLimitBytes)}, ${pct(l.trafficUsedBytes, l.trafficLimitBytes)}<div class="meter"><b style="width:${Math.min(100, l.trafficUsedBytes / l.trafficLimitBytes * 100)}%"></b></div>`)}
    ${card('Трафик за ' + rangeName(), timeline(c.series, c.window, { height: 180 }), { side: LEGEND })}
    <div class="cols">${card('Топ юзеров', bars(c.users.slice(0, 20).map(u => ({ name: u.name, b: u.b, open: 'users/' + u.id }))))}
      <div class="stack">${card('Инбаунды', bars(c.inbounds.sort((a, b) => b.b - a.b), { empty: 'Метрик нет' }), { note: 'Счётчики Remnawave с её последнего запуска' })}
      ${card('Куда уходит', bars(c.outbounds.sort((a, b) => b.b - a.b), { empty: 'Метрик нет' }))}
      ${card('Хосты на ноде', c.hosts.length ? html`<p>${c.hosts.map(h => html`<span class="tag ${h.lte && 'lte'}">${h.name}</span> `)}</p>` : html`<p class="dim">Нет</p>`)}</div></div>
    ${card('Когда нагружена', heat(p))}</div>`;
}

// ---------- shell ----------
const NAV = { overview: ['trending_up', 'Обзор'], now: ['speed', 'Сейчас'], users: ['badge', 'Юзеры'], nodes: ['dns', 'Ноды'], hosts: ['link', 'Хосты'], lte: ['network_ping', 'Обходы'], time: ['schedule', 'Время'], alerts: ['notifications', 'Внимание'], system: ['monitor_heart', 'Панель'], settings: ['settings', 'Настройки'], long: ['history', 'Долгая сессия'], cost: ['cost', 'Дорогая сессия'] };
const GROUPS = { 'Сводка': ['overview', 'now', 'time'], 'Трафик': ['users', 'nodes', 'hosts', 'lte'], 'Сессии': ['long', 'cost'], 'Сервис': ['alerts', 'system', 'settings'] };
const menu = v => { document.documentElement.classList.toggle('open', v); $('#burger').setAttribute('aria-expanded', v); };
const current = () => PAGES[location.hash.slice(1)] ? location.hash.slice(1) : 'overview';
function showLogin() { $('#app').hidden = true; $('#login').hidden = false; if (dlg.open) dlg.close(); $('#pw').focus(); }

function shell() {
  const cur = current(), ranged = PAGES[cur][1], list = ranged ? RANGES : cur === 'time' ? PDAYS : [], on = ranged ? range : pdays;
  $('#nav').innerHTML = html`${Object.entries(GROUPS).map(([t, list]) => html`<div class="nav-g"><div class="nav-t">${t}</div>${list.map(k => html`<a class="di" href="#${k}" ${k === cur ? new Safe('aria-current="page"') : ''}>${ic(NAV[k][0])}<span>${NAV[k][1]}</span></a>`)}</div>`)}`;
  $('#nav [aria-current]').scrollIntoView({ block: 'nearest', inline: 'center' });
  $('#title').innerHTML = html`${ic(NAV[cur][0])}<span>${PAGES[cur][0]}</span>`;
  $('#ranges').innerHTML = list.length ? html`<div class="segmented">${list.map(([k, v]) => html`<button data-range="${k}" aria-pressed="${k === on}">${v}</button>`)}</div>` : '';
  $('#ranges [aria-pressed=true]')?.scrollIntoView({ block: 'nearest', inline: 'center' });
  $('#state').innerHTML = st.configured ? html`${st.error ? html`<span class="st bad">нет связи с Remnawave</span>` : st.filled < st.historyDays ? html`<span class="st warn">история ${st.filled}/${st.historyDays}</span>` : html`<span class="st ok" title="Время последних данных из Remnawave">данные на ${date(st.lastPoll, { hour: '2-digit', minute: '2-digit' })}</span>`}<span class="long">онлайн ${nf(st.online)}</span>` : '';
}

// ---------- the live page: node speed every few seconds, users whenever a node has reported ----------
const live = { ver: 0, at: 0 };
async function liveTick() {
  if (document.hidden || $('#app').hidden || current() !== 'now') return;
  const r = await api('live').catch(() => null);
  if (!r || !$('#lv-tx')) return;
  $('#lv-tx').innerHTML = bigRate(r.tx);
  $('#lv-rx').textContent = `принимают ${rate(r.rx)}`;
  $('#lv-on').textContent = nf(r.online);
  if (!tip.hidden && document.querySelector('#lv-chart:hover, #lv-nodes:hover')) return; // do not pull the chart from under the cursor
  const rows = (r.pulse || []).map(p => { const c = date(p.t, { hour: '2-digit', minute: '2-digit', second: '2-digit' }); return { label: c, long: c, v: [p.tx] }; });
  const list = $('#lv-nodes'), box = $('#lv-chart'), side = list.closest('.card').offsetTop === box.closest('.card').offsetTop;
  list.innerHTML = bars(r.nodes.filter(n => n.tx).sort((a, b) => b.tx - a.tx).slice(0, 8).map(n => ({ ...n, b: n.tx, open: 'nodes/' + n.id })), { format: rate, empty: 'Ноды не сообщают скорость' });
  box.innerHTML = columns(rows, { format: rate, names: ['Отдают'], height: side ? Math.max(220, list.offsetHeight - 49) : 220, left: 92, lw: 90 });
  draw();
  if (r.ver !== live.ver && Date.now() - live.at > 15000 && !dlg.open) {
    live.ver = r.ver; live.at = Date.now();
    render(true);
  }
}
setInterval(liveTick, 5000);

async function render(quiet) {
  const my = ++seq, page = $('#page');
  if (!quiet) page.classList.add('loading');
  if (!page.innerHTML) page.innerHTML = html`<p class="dim">Загружаю…</p>`;
  try {
    st = await api('status');
    if (!st.configured && current() !== 'settings') { location.hash = 'settings'; return; }
    $('#login').hidden = true; $('#app').hidden = false;
    shell();
    const [w, body] = await PAGES[current()][2]();
    if (my !== seq) return;
    const uq = $('#uq'), keep = { q: uq?.value, lte: $('#ulte')?.checked, typing: uq && document.activeElement === uq && uq.selectionStart, x: $('#t-users')?.scrollLeft };
    $('#notice').innerHTML = html`${st.error && note(html`Опрос Remnawave не прошёл: ${st.error}`, true)}${st.warn && note(html`Не хватает части данных: ${st.warn}`)}${w && windowNote(w)}`;
    page.innerHTML = body;
    if (quiet && $('#uq')) { $('#uq').value = keep.q || ''; $('#ulte').checked = keep.lte; filterUsers(); $('#t-users').scrollLeft = keep.x; }
    if (quiet && typeof keep.typing === 'number') { $('#uq').focus({ preventScroll: true }); $('#uq').setSelectionRange(keep.typing, keep.typing); }
    draw();
    liveTick();
  } catch (e) {
    if (my === seq && !$('#app').hidden) page.innerHTML = note(html`${e.message}`, true);
  } finally { if (my === seq) page.classList.remove('loading'); }
}

function filterUsers() {
  const q = $('#uq').value.trim().toLowerCase(), lte = $('#ulte').checked;
  tables.users.filter = u => (!lte || u.lte > 0) && (!q || `${u.name} ${u.tag} ${u.squads} ${u.id}`.toLowerCase().includes(q));
  redraw('users');
}
function csv() {
  // A leading = + - @ would run as a formula in Excel, so such names get an apostrophe.
  const cell = v => `"${String(v ?? '').replace(/^[=+\-@\t]/, "'$&").replace(/"/g, '""')}"`;
  const head = ['id', 'username', 'status', 'tag', 'squads', ...(current() === 'now' ? ['bytes_per_sec', 'lte_bytes_per_sec', 'prev'] : ['bytes', 'lte_bytes', 'prev_bytes']), 'top_node', 'top_host', 'nodes'];
  const rows = tables.users.view.map(u => [u.id, u.name, u.status, u.tag, u.squads, Math.round(u.b), Math.round(u.lte), Math.round(u.prev), u.topNode, u.topHost, u.nodes].map(cell).join(';'));
  const a = document.createElement('a');
  a.href = URL.createObjectURL(new Blob(['\ufeff' + [head.join(';'), ...rows].join('\r\n')], { type: 'text/csv' }));
  a.download = `rtp-users-${current() === 'now' ? 'speed' : range}.csv`;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}

addEventListener('input', e => { if (e.target.id === 'uq' || e.target.id === 'ulte') filterUsers(); });
addEventListener('click', async e => {
  if (e.target === dlg) return dlg.close();
  const b = e.target.closest('button');
  if (!e.target.closest('.dock')) menu(b?.id === 'burger' && !document.documentElement.classList.contains('open'));
  if (!b) return;
  const d = b.dataset;
  if (b.id === 'swap' || d.look) { LOOK.set('style', d.look || (LOOK.style === 'remna' ? 'amethyst' : 'remna')); tip.hidden = true; return render(true); }
  if (d.themeSet) { LOOK.set('theme', d.themeSet); return render(true); }
  if (d.range) {
    if (PAGES[current()][1]) localStorage.range = range = d.range; else localStorage.pdays = pdays = d.range;
    render();
  } else if (d.sort) {
    const [id, i] = d.sort.split(':'), t = tables[id];
    t.dir = t.sort === +i ? -t.dir : typeof t.cols[i].k(t.rows[0] || {}) === 'string' ? 1 : -1;
    t.sort = +i;
    redraw(id);
    $(`[data-sort="${d.sort}"]`).focus();
  } else if (d.more) { tables[d.more].show += 200; redraw(d.more); }
  else if (d.open) openCard(d.open);
  else if ('close' in d) dlg.close();
  else if (d.ips) {
    const el = $('#ips');
    el.innerHTML = html`<p class="dim">Опрашиваю ноды, до 15 секунд…</p>`;
    try {
      const nodes = (await api(`users/${d.ips}/ips`, {}))?.nodes?.filter(n => n.ips.length) || [];
      el.innerHTML = nodes.length ? html`<table><tbody>${nodes.flatMap(n => n.ips.map(i => html`<tr><td>${flag(n.countryCode)}${n.nodeName}</td><td>${i.ip}</td><td class="n">${dt(iso(i.lastSeen))}</td></tr>`))}</tbody></table>` : html`<p class="dim">Сейчас не подключён</p>`;
    } catch (x) { el.innerHTML = html`<p class="err">${x.message}</p><p style="margin-top:8px"><button data-ips="${d.ips}">Ещё раз</button></p>`; }
  } else if (b.id === 'csv') csv();
  else if (b.id === 'tg-send' || b.id === 'tg-off') {
    if (b.id === 'tg-off' && !confirm('Отключить Telegram? Токен бота удалится с сервера.')) return;
    const msg = $('#tg-msg');
    try {
      msg.className = 'dim'; msg.textContent = (b.id === 'tg-send' ? await api('telegram/send', {}) : await api('telegram', { Off: true })).note;
      if (b.id === 'tg-off') render(true);
    } catch (x) { msg.className = 'err'; msg.textContent = x.message; }
  } else if (b.id === 'logout') { await api('logout', {}); showLogin(); }
});
addEventListener('submit', async e => {
  e.preventDefault();
  const f = e.target, btn = f.querySelector('button');
  btn.disabled = true;
  if (f.id === 'login') {
    $('#login-err').textContent = '';
    try { await api('login', { Password: $('#pw').value }); $('#pw').value = ''; await render(); } catch (x) { $('#login-err').textContent = x.message; }
  } else if (f.id === 'tg') {
    const msg = $('#tg-msg');
    msg.className = 'dim'; msg.textContent = 'Проверяю бота и создаю темы…';
    try {
      const { note: text } = await api('telegram', { Token: f.token.value, Chat: f.chat.value });
      await render(true);
      $('#tg-msg').textContent = text;
    } catch (x) { msg.className = 'err'; msg.textContent = x.message; }
  } else if (f.id === 'conn') {
    const msg = $('#conn-msg');
    msg.className = 'dim'; msg.textContent = 'Подключаюсь и делаю первый опрос…';
    try {
      await api('settings', { URL: f.url.value, Token: f.token.value, Header: f.header.value, ClearHeader: !!f.clear?.checked, Wipe: !!f.wipe?.checked });
      location.hash = 'overview';
    } catch (x) { msg.className = 'err'; msg.textContent = x.message; }
  }
  btn.disabled = false;
});
addEventListener('keydown', e => { if (e.key === 'Escape') menu(false); });
addEventListener('hashchange', () => { menu(false); if (dlg.open) dlg.close(); delete tables.users; delete tables.sess; render(); scrollTo(0, 0); });
setInterval(async () => { // redraw only when the collector has something new
  if (document.hidden || $('#app').hidden || dlg.open || current() === 'settings') return;
  const s = await api('status').catch(() => null);
  if (s && (s.lastPoll !== st.lastPoll || s.filled !== st.filled || s.error !== st.error)) render(true);
}, 30000);
render();
