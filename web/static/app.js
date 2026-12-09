function chartColors() {
  const style = getComputedStyle(document.documentElement);
  return {
    palette: Array.from({ length: 6 }, (_, i) => style.getPropertyValue(`--color-chart-${i + 1}`).trim()),
    muted: style.getPropertyValue('--muted').trim(),
    border: style.getPropertyValue('--border').trim(),
  };
}

// Live chart instances; stale ones (htmx-swapped away) are pruned on resize.
const charts = [];

// Chart data arrives as <script type="application/json" data-chart="id">
// blocks rendered into the page or swapped in by htmx. CSP forbids inline
// scripts, so instead of calling renderChart() directly, the templates
// embed the JSON and this scans for blocks and renders them once each.
function renderDataCharts() {
  for (const block of document.querySelectorAll('script[data-chart]')) {
    if (block.dataset.rendered) continue;
    block.dataset.rendered = 'true';
    let d;
    try {
      d = JSON.parse(block.textContent);
    } catch (e) {
      console.error('chart data parse failed:', block.dataset.chart, e);
      continue;
    }
    try {
      renderChart(block.dataset.chart, d);
    } catch (e) {
      console.error('chart render failed:', block.dataset.chart, e);
    }
  }
}

document.addEventListener('DOMContentLoaded', renderDataCharts);
document.addEventListener('htmx:after:settle', renderDataCharts);

// Keep token choices inside the selected group. Capture runs before htmx's
// form change handler, so a stale token is cleared before requesting data.
function syncTokenFilter(form) {
  const tokens = form.querySelector('select[name="token"]');
  if (!tokens) return;
  const group = form.querySelector('select[name="group"]')?.value || '';
  const ungrouped = form.querySelector('input[name="ungrouped"]')?.checked || false;
  for (const option of tokens.options) {
    const eligible = option.value === '' || (
      option.hasAttribute('data-filter-unauthenticated') ? !group && !ungrouped :
      (!group || option.dataset.filterGroup === group) && (!ungrouped || option.dataset.filterGroup === '')
    );
    option.hidden = !eligible;
    option.disabled = !eligible;
  }
  if (tokens.selectedOptions[0]?.disabled) tokens.value = '';
  tokens.syncCustomSelect?.();
}

function syncFilterLinks(form) {
  const data = new FormData(form);
  for (const link of form.querySelectorAll('.presets a, .chip')) {
    const url = new URL(link.getAttribute('href'), window.location.href);
    const preset = link.closest('.presets');
    const own = preset ? ['range', 'rank_by'] : ['rank_by'];
    // period_mode is left out so the saved mode, not a stale param, applies.
    const drop = preset ? ['range', 'bucket', 'from', 'to', 'period_mode'] : ['conversation', 'period_mode'];
    const params = new URLSearchParams();
    for (const key of own) {
      if (url.searchParams.has(key)) params.set(key, url.searchParams.get(key));
    }
    for (const [key, value] of data) {
      if (value && !drop.includes(key) && !own.includes(key)) params.append(key, value);
    }
    const query = params.toString();
    link.href = url.pathname + (query ? '?' + query : '');
  }
}

document.addEventListener('DOMContentLoaded', () => {
  const form = document.getElementById('filter-bar');
  if (!form) return;
  syncTokenFilter(form);
  syncFilterLinks(form);
});
document.addEventListener('change', e => {
  const form = e.target.closest('#filter-bar');
  if (form) syncFilterLinks(form);
});
document.addEventListener('change', e => {
  const form = e.target.closest('#filter-bar');
  if (!form || !e.target.matches('[name="group"], [name="ungrouped"]')) return;
  const group = form.querySelector('select[name="group"]');
  const ungrouped = form.querySelector('input[name="ungrouped"]');
  if (e.target === group && group.value && ungrouped) ungrouped.checked = false;
  if (e.target === ungrouped && ungrouped.checked && group) group.value = '';
  syncTokenFilter(form);
}, true);

// The period mode is saved, so the dashboard reopens in the last chosen mode.
// A period_mode in the address bar would override it on reload, so it is
// dropped once the user picks a mode.
document.addEventListener('change', e => {
  if (!e.target.matches('#filter-bar [name="period_mode"]')) return;
  window.dashboardSettings.save('periods', { mode: e.target.value });
  const url = new URL(location.href);
  if (!url.searchParams.has('period_mode')) return;
  url.searchParams.delete('period_mode');
  history.replaceState(history.state, '', url);
});
document.addEventListener('settingschange', e => {
  if (e.detail.section !== 'periods') return;
  const { mode } = window.dashboardSettings.settings.periods;
  const input = document.querySelector(`#filter-bar [name="period_mode"][value="${mode}"]`);
  if (!input || input.checked) return;
  input.checked = true;
  input.dispatchEvent(new Event('change', { bubbles: true }));
});

// The Trends fragment changes independently of its range links. Keep the
// chosen leaderboard metric in those links when the selector changes in place.
document.addEventListener('change', e => {
  if (!e.target.matches('#leaderboard-controls select[name="rank_by"]')) return;
  for (const link of document.querySelectorAll('#filter-bar .presets a, #filter-bar .chip')) {
    const url = new URL(link.getAttribute('href'), window.location.href);
    if (e.target.value === 'tokens') url.searchParams.delete('rank_by');
    else url.searchParams.set('rank_by', e.target.value);
    link.href = url.pathname + url.search + url.hash;
  }
});

// CSS starts heatmaps at the right edge, without a visible scroll after paint.
function initializeHeatmapNavigation(root = document) {
  const heatmaps = [];
  if (root instanceof Element && root.matches('[data-scroll-end]')) heatmaps.push(root);
  if (root.querySelectorAll) heatmaps.push(...root.querySelectorAll('[data-scroll-end]'));
  requestAnimationFrame(() => {
    for (const el of heatmaps) {
      updateHeatmapNavigation(el);
    }
  });
}

document.addEventListener('DOMContentLoaded', () => initializeHeatmapNavigation());
document.addEventListener('htmx:before:settle', e => initializeHeatmapNavigation(e.target));

function updateHeatmapNavigation(scroller) {
  const calendar = scroller.closest('.heatmap-calendar');
  if (!calendar) return;
  calendar.classList.toggle('is-fit', scroller.scrollWidth <= scroller.clientWidth + 1);
  // RTL scroll containers use zero at the right edge and negative offsets leftward.
  calendar.querySelector('[data-heatmap-direction="-1"]').disabled = scroller.scrollWidth - scroller.clientWidth + scroller.scrollLeft <= 1;
  calendar.querySelector('[data-heatmap-direction="1"]').disabled = scroller.scrollLeft >= -1;
}
document.addEventListener('click', e => {
  const button = e.target.closest('[data-heatmap-direction]');
  if (!button) return;
  const scroller = button.closest('.heatmap-calendar').querySelector('.heatmap-scroll');
  scroller.scrollBy({
    left: Number(button.dataset.heatmapDirection) * scroller.clientWidth * 0.75,
    behavior: window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'instant' : 'smooth',
  });
});
document.addEventListener('scroll', e => {
  if (e.target instanceof Element && e.target.matches('.heatmap-scroll')) updateHeatmapNavigation(e.target);
}, true);
window.addEventListener('resize', () => {
  document.querySelectorAll('.heatmap-scroll').forEach(updateHeatmapNavigation);
});

// Delegated events also cover heatmaps replaced by live updates.
let activeHeatmapCell = null;
let heatmapTooltip = null;
function hideHeatmapTooltip() {
  activeHeatmapCell?.classList.remove('is-active');
  activeHeatmapCell = null;
  heatmapTooltip?.remove();
  heatmapTooltip = null;
}
function showHeatmapTooltip(cell) {
  hideHeatmapTooltip();
  activeHeatmapCell = cell;
  cell.classList.add('is-active');
  heatmapTooltip = document.createElement('div');
  heatmapTooltip.className = 'heatmap-tooltip';
  // The button's accessible label already includes both values.
  heatmapTooltip.setAttribute('aria-hidden', 'true');
  const date = document.createElement('div');
  date.textContent = cell.dataset.date + ' · UTC';
  const tokens = document.createElement('strong');
  tokens.textContent = cell.dataset.tokens + ' tokens';
  heatmapTooltip.append(date, tokens);
  document.body.append(heatmapTooltip);
  const rect = cell.getBoundingClientRect();
  const tip = heatmapTooltip.getBoundingClientRect();
  const left = Math.max(12, Math.min(rect.left + rect.width / 2 - tip.width / 2, window.innerWidth - tip.width - 12));
  const top = rect.top >= tip.height + 20 ? rect.top - tip.height - 10 : rect.bottom + 10;
  heatmapTooltip.style.left = `${left}px`;
  heatmapTooltip.style.top = `${Math.max(12, Math.min(top, window.innerHeight - tip.height - 12))}px`;
}
document.addEventListener('pointerover', e => {
  const cell = e.target.closest('button.heatmap-cell');
  if (cell && e.pointerType === 'mouse') showHeatmapTooltip(cell);
});
document.addEventListener('pointerout', e => {
  if (e.pointerType === 'mouse' && e.target === activeHeatmapCell) hideHeatmapTooltip();
});
document.addEventListener('focusin', e => {
  if (e.target.matches('button.heatmap-cell')) showHeatmapTooltip(e.target);
});
document.addEventListener('focusout', e => {
  if (e.target === activeHeatmapCell) hideHeatmapTooltip();
});
document.addEventListener('click', e => {
  const cell = e.target.closest('button.heatmap-cell');
  if (cell) showHeatmapTooltip(cell);
  else hideHeatmapTooltip();
});
document.addEventListener('keydown', e => {
  if (e.key === 'Escape') hideHeatmapTooltip();
});
document.addEventListener('scroll', hideHeatmapTooltip, true);
window.addEventListener('resize', hideHeatmapTooltip);
document.addEventListener('htmx:beforeSwap', hideHeatmapTooltip);

function setNavOpen(open) {
  const nav = document.getElementById('site-nav');
  if (!nav) return;
  const wasOpen = nav.classList.contains('open');
  nav.classList.toggle('open', open);
  document.querySelector('main').inert = open;
  document.querySelector('.app-footer').inert = open;
  if (open) {
    lockPageScroll();
    nav.querySelector('.nav-close').focus();
  } else if (wasOpen) {
    unlockPageScroll();
    document.querySelector('.menu-toggle')?.focus();
  }
  const overlay = document.querySelector('.nav-overlay');
  if (overlay) overlay.classList.toggle('open', open);
  const toggle = document.querySelector('.menu-toggle');
  if (toggle) toggle.setAttribute('aria-expanded', String(open));
}

// Detail popovers: htmx swaps fragment content into an empty <dialog>; open
// it once content has settled. Closing (button, backdrop, Esc) is native.
function openSwappedDialog(target) {
  if (!(target instanceof HTMLDialogElement)) return;
  if (target.childElementCount && !target.open) {
    lockPageScroll();
    target.showModal();
  }
}

let lockedScrollY = 0;
function lockPageScroll() {
  if (document.body.classList.contains('dialog-open')) return;
  lockedScrollY = window.scrollY;
  document.body.style.setProperty('--dialog-scroll-top', `-${lockedScrollY}px`);
  document.documentElement.classList.add('dialog-open');
  document.body.classList.add('dialog-open');
}

function unlockPageScroll() {
  if (!document.body.classList.contains('dialog-open') || document.querySelector('dialog[open]')) return;
  document.documentElement.classList.remove('dialog-open');
  document.body.classList.remove('dialog-open');
  document.body.style.removeProperty('--dialog-scroll-top');
  window.scrollTo(0, lockedScrollY);
}

document.addEventListener('close', e => {
  if (e.target instanceof HTMLDialogElement) unlockPageScroll();
}, true);

document.addEventListener('click', e => {
  const toggle = e.target.closest('.menu-toggle');
  if (toggle) {
    setNavOpen(toggle.getAttribute('aria-expanded') !== 'true');
    return;
  }
  if (e.target.classList && e.target.classList.contains('nav-overlay')) {
    setNavOpen(false);
    return;
  }
  if (e.target.closest('#site-nav a')) setNavOpen(false);
  if (e.target.closest('.nav-close')) setNavOpen(false);
  const closer = e.target.closest('[data-close-dialog]');
  if (closer) closer.closest('dialog')?.close();
  // Clicks land on the <dialog> element itself when the backdrop is hit,
  // but also when its own padding band is clicked. Treat a click as a
  // backdrop close only if it falls outside the content's bounding box.
  if (e.target instanceof HTMLDialogElement && e.target.classList.contains('detail-dialog')) {
    const r = (e.target.firstElementChild || e.target).getBoundingClientRect();
    const inContent = e.clientX >= r.left && e.clientX <= r.right &&
      e.clientY >= r.top && e.clientY <= r.bottom;
    if (!inContent) e.target.close();
  }
});

document.addEventListener('keydown', e => {
  if (e.key === 'Escape') setNavOpen(false);
  const nav = document.querySelector('#site-nav.open');
  if (e.key === 'Tab' && nav) {
    const controls = [...nav.querySelectorAll('a, button')].filter(el => el.getClientRects().length);
    const first = controls[0], last = controls[controls.length - 1];
    if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
  }
});

document.addEventListener('htmx:after:settle', e => openSwappedDialog(e.target));

window.matchMedia('(min-width: 769px)').addEventListener('change', event => {
  if (event.matches) setNavOpen(false);
});

function renderChart(id, d) {
  const el = document.getElementById(id);
  if (!el || !window.uPlot || !d || !d.labels || !d.labels.length) return;
  const colors = chartColors();
  const xs = d.labels.map(ms => ms / 1000);
  const rows = [xs].concat(d.series.map(s => s.values));
  const isPct = d.series.some(s => s.fmt === 'pct');
  const isCost = d.series.some(s => s.fmt === 'cost');
  const series = [{ label: 'Date' }].concat(d.series.map((s, i) => ({
    label: s.name,
    stroke: colors.palette[i % colors.palette.length],
    width: 2,
    spanGaps: s.spanGaps === true,
    points: { show: d.labels.length < 40 || s.values.filter(v => v != null).length === 1 },
    value: (u, v) => v == null ? '' : (s.fmt === 'pct' ? v.toFixed(1) + '%' : s.fmt === 'cost' ? formatCost(v) : v.toLocaleString()),
  })));
  // Keep the time axis meaningful: pad it to at least one bucket span, so
  // single-bucket ranges (e.g. one day of data on week/month buckets) still
  // show a scale that matches the selected granularity.
  const span = d.span || 0;
  const scales = { y: {} };
  if (span) {
    scales.x = {
      range: (u, min, max) => {
        if (max - min >= span) return [min, max];
        const mid = (min + max) / 2;
        return [mid - span / 2, mid + span / 2];
      },
    };
  }
  if (isPct) scales.y = { range: [0, 100] };
  const opts = {
    width: el.clientWidth || 900,
    height: 280,
    scales,
    axes: [
      {
        stroke: colors.muted,
        grid: { stroke: colors.border },
        ticks: { stroke: colors.border },
      },
      {
        stroke: colors.muted,
        grid: { stroke: colors.border },
        ticks: { stroke: colors.border },
        values: (u, vs) => vs.map(v => v == null ? '' : String(isPct ? v + '%' : isCost ? formatCostAxis(v) : abbrev(v))),
        size: fitAxisSize,
      },
    ],
    legend: { show: d.series.length > 1, live: false },
    series,
  };
  el.textContent = '';
  const u = new uPlot(opts, rows, el);
  for (let i = charts.length - 1; i >= 0; i--) {
    if (!charts[i].el.isConnected) charts.splice(i, 1);
  }
  charts.push({ u, el, id, data: d });
}

// Canvas charts need a redraw when appearance changes, including system mode.
document.addEventListener('appearancechange', () => {
  const previous = charts.splice(0);
  for (const chart of previous) {
    chart.u.destroy();
    if (chart.el.isConnected) renderChart(chart.id, chart.data);
  }
});

let resizeRAF = 0;
window.addEventListener('resize', () => {
  cancelAnimationFrame(resizeRAF);
  resizeRAF = requestAnimationFrame(() => {
    for (let i = charts.length - 1; i >= 0; i--) {
      const { u, el } = charts[i];
      if (!el.isConnected) {
        charts.splice(i, 1);
        continue;
      }
      const w = el.clientWidth;
      if (w && w !== u.width) u.setSize({ width: w, height: u.height });
    }
  });
});

function formatCost(v) {
  return '$' + v.toFixed(Math.abs(v) < 10 ? 4 : 2);
}

function formatCostAxis(v) {
  if (Math.abs(v) >= 1000) return '$' + abbrev(v);
  return '$' + Number(v.toFixed(Math.abs(v) < 10 ? 3 : 2));
}

// uPlot's default axis width clips labels such as "500.0k"; fit the widest one.
// Measure every label: in proportional fonts "2.5M" is wider than "1.0M".
function fitAxisSize(u, values, axisIdx, cycleNum) {
  const axis = u.axes[axisIdx];
  if (cycleNum > 1) return axis._size;
  u.ctx.font = axis.font[0];
  const widest = (values || []).reduce((acc, v) => Math.max(acc, u.ctx.measureText(v).width), 0);
  return Math.ceil(axis.ticks.size + axis.gap + widest / devicePixelRatio);
}

function abbrev(v) {
  if (Math.abs(v) >= 1e9) return (v / 1e9).toFixed(1) + 'B';
  if (Math.abs(v) >= 1e6) return (v / 1e6).toFixed(1) + 'M';
  if (Math.abs(v) >= 1e3) return (v / 1e3).toFixed(1) + 'k';
  return v;
}

document.addEventListener('click', e => {
  const el = e.target.closest('[data-copy]');
  if (!el) return;
  navigator.clipboard.writeText(el.dataset.copy);
});

// Setup page: the receiver form rewrites the endpoint in every snippet and
// shows the bearer-token lines. The endpoint defaults to the dashboard's own
// host on the default OTLP/HTTP port; only a URL the user typed is saved, so
// the default keeps following the host.

function setupDefaultEndpoint() {
  const { protocol, hostname } = window.location;
  if (!hostname || (protocol !== 'http:' && protocol !== 'https:')) return 'http://127.0.0.1:4318';
  return `${protocol}//${hostname}:4318`;
}

function applySetupReceiver(form) {
  const endpoint = form.endpoint.value.trim().replace(/\/+$/, '') || setupDefaultEndpoint();
  // Percent-encode string delimiters so copied JSON, TOML, Lua, and
  // single-quoted shell stay data.
  const quotedEndpoint = endpoint.replace(/["'\\\u0000-\u0020\u007f]/g, encodeURIComponent);
  for (const el of document.querySelectorAll('[data-endpoint]')) el.textContent = quotedEndpoint;
  for (const el of document.querySelectorAll('[data-auth]')) el.hidden = !form.auth.checked;
}

function initSetupReceiver() {
  const form = document.getElementById('setup-receiver');
  if (!form) return;
  const fallback = setupDefaultEndpoint();
  form.endpoint.placeholder = fallback;
  // Unsaved edits win over changes saved in another tab until they are saved.
  let editing = false;
  const load = () => {
    const saved = window.dashboardSettings.settings.setup;
    form.endpoint.value = saved.endpoint || fallback;
    form.auth.checked = saved.auth;
    applySetupReceiver(form);
  };
  const save = () => {
    editing = false;
    const endpoint = form.endpoint.value.trim();
    window.dashboardSettings.save('setup', { endpoint: endpoint === fallback ? '' : endpoint, auth: form.auth.checked });
  };
  load();
  form.addEventListener('input', () => { editing = true; applySetupReceiver(form); });
  form.addEventListener('change', save);
  form.addEventListener('submit', e => { e.preventDefault(); save(); });
  // `change` does not fire when the page is left mid-edit.
  window.addEventListener('pagehide', save);
  form.querySelector('[data-setup-reset]').addEventListener('click', () => {
    form.endpoint.value = fallback;
    form.auth.checked = false;
    applySetupReceiver(form);
    save();
  });
  document.addEventListener('settingschange', event => {
    if (event.detail.section === 'setup' && !editing) load();
  });
}

document.addEventListener('DOMContentLoaded', initSetupReceiver);

document.addEventListener('click', e => {
  const button = e.target.closest('[data-copy-snippet]');
  if (!button) return;
  // innerText skips the hidden token lines, matching what is on screen.
  const pre = button.parentElement.querySelector('pre');
  navigator.clipboard.writeText(pre.innerText).then(() => {
    button.textContent = 'Copied';
    setTimeout(() => { button.textContent = 'Copy'; }, 1500);
  });
});

document.addEventListener('click', e => {
  const toggle = e.target.closest('[data-token-group-toggle]');
  if (!toggle) return;
  const rows = document.getElementById(toggle.getAttribute('aria-controls'));
  const expanded = toggle.getAttribute('aria-expanded') !== 'true';
  toggle.setAttribute('aria-expanded', String(expanded));
  rows.hidden = !expanded;
});

document.addEventListener('click', e => {
  const opener = e.target.closest('[data-token-dialog]');
  if (opener) {
    const dialog = document.getElementById(opener.dataset.tokenDialog);
    dialog.querySelector('form').reset();
    dialog.showModal();
  }
  if (e.target instanceof HTMLDialogElement && e.target.classList.contains('token-dialog')) {
    const rect = e.target.getBoundingClientRect();
    if (e.clientX < rect.left || e.clientX > rect.right || e.clientY < rect.top || e.clientY > rect.bottom) e.target.close();
  }
});

function initTokenGroups() {
  const groups = Array.from(document.querySelectorAll('#token-groups option'), option => option.value);
  if (!groups.length || !('showPopover' in HTMLElement.prototype)) return;
  document.querySelectorAll('[data-token-group]').forEach((input, index) => {
    const list = document.createElement('div');
    list.id = `token-group-options-${index}`;
    list.className = 'token-group-options';
    list.setAttribute('popover', 'manual');
    list.setAttribute('role', 'listbox');
    list.setAttribute('aria-label', 'Existing groups');
    input.parentElement.append(list);
    input.setAttribute('role', 'combobox');
    input.setAttribute('aria-autocomplete', 'list');
    input.setAttribute('aria-controls', list.id);
    input.setAttribute('aria-expanded', 'false');
    let selected = -1;
    let matches = [];
    const close = () => {
      if (list.matches(':popover-open')) list.hidePopover();
      input.setAttribute('aria-expanded', 'false');
      input.removeAttribute('aria-activedescendant');
      selected = -1;
    };
    const position = () => positionDropdown(input, list);
    const open = (filter = false) => {
      matches = groups.filter(group => !filter || group.toLocaleLowerCase().includes(input.value.toLocaleLowerCase()));
      selected = -1;
      input.removeAttribute('aria-activedescendant');
      list.replaceChildren(...matches.map((group, i) => {
        const option = document.createElement('div');
        option.id = `${list.id}-${i}`;
        option.className = 'token-group-option';
        option.setAttribute('role', 'option');
        option.setAttribute('aria-selected', 'false');
        option.textContent = group;
        option.addEventListener('pointerdown', e => e.preventDefault());
        option.addEventListener('click', () => choose(i));
        return option;
      }));
      if (!matches.length) return close();
      if (!list.matches(':popover-open')) list.showPopover();
      input.setAttribute('aria-expanded', 'true');
      position();
    };
    const choose = i => {
      input.value = matches[i];
      close();
      input.dispatchEvent(new Event('change', { bubbles: true }));
      input.focus({ preventScroll: true });
    };
    input.addEventListener('click', () => open());
    input.addEventListener('input', () => open(true));
    input.addEventListener('blur', close);
    input.addEventListener('keydown', e => {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault();
        if (!list.matches(':popover-open')) open();
        if (!matches.length) return;
        selected = selected < 0 ? (e.key === 'ArrowDown' ? 0 : matches.length - 1) : (selected + (e.key === 'ArrowDown' ? 1 : -1) + matches.length) % matches.length;
        Array.from(list.children).forEach((option, i) => option.setAttribute('aria-selected', String(i === selected)));
        input.setAttribute('aria-activedescendant', list.children[selected].id);
        list.children[selected].scrollIntoView({ block: 'nearest' });
      } else if (e.key === 'Enter' && list.matches(':popover-open') && selected >= 0) {
        e.preventDefault();
        choose(selected);
      } else if (e.key === 'Escape' && list.matches(':popover-open')) {
        e.preventDefault();
        e.stopPropagation();
        close();
      } else if (e.key === 'Tab') close();
    });
    document.addEventListener('pointerdown', e => {
      if (e.target !== input && !list.contains(e.target)) close();
    });
    input.closest('dialog')?.addEventListener('close', close);
    window.addEventListener('resize', close);
    document.addEventListener('scroll', e => { if (e.target !== list) close(); }, true);
  });
}
document.addEventListener('DOMContentLoaded', initTokenGroups);

// Shared geometry for the token-group combobox and all custom select menus.
function positionDropdown(control, list) {
  const rect = control.getBoundingClientRect();
  const below = window.innerHeight - rect.bottom - 12;
  const above = rect.top - 12;
  const useAbove = below < 160 && above > below;
  const width = Math.min(Math.max(rect.width, 180), window.innerWidth - 24);
  list.style.width = `${width}px`;
  list.style.maxHeight = `${Math.max(0, Math.min(256, useAbove ? above : below))}px`;
  list.style.left = `${Math.max(12, Math.min(rect.left, window.innerWidth - width - 12))}px`;
  list.style.top = `${useAbove ? rect.top - list.getBoundingClientRect().height - 4 : rect.bottom + 4}px`;
}

const customSelects = new Map();
let openSelect = null;
let selectSequence = 0;
function initCustomSelects() {
  for (const [select, state] of customSelects) {
    if (!select.isConnected) { state.close(); state.observer.disconnect(); customSelects.delete(select); }
  }
  document.querySelectorAll('select').forEach(select => {
    if (customSelects.has(select)) return;
    const wrapper = document.createElement('div');
    wrapper.className = 'custom-select';
    select.before(wrapper);
    wrapper.append(select);
    const trigger = document.createElement('button');
    trigger.type = 'button';
    trigger.className = 'custom-select-trigger';
    trigger.setAttribute('role', 'combobox');
    trigger.setAttribute('aria-haspopup', 'listbox');
    trigger.setAttribute('aria-expanded', 'false');
    trigger.setAttribute('aria-label', select.getAttribute('aria-label') || select.name);
    const label = document.createElement('span');
    label.className = 'custom-select-label';
    const chevron = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    chevron.setAttribute('width', '16'); chevron.setAttribute('height', '16'); chevron.setAttribute('viewBox', '0 0 24 24'); chevron.setAttribute('fill', 'none'); chevron.setAttribute('stroke', 'currentColor'); chevron.setAttribute('stroke-width', '1.7'); chevron.setAttribute('aria-hidden', 'true');
    const chevronPath = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    chevronPath.setAttribute('d', 'm6 9 6 6 6-6'); chevron.append(chevronPath);
    trigger.append(label, chevron);
    const list = document.createElement('div');
    list.id = `select-options-${++selectSequence}`;
    list.className = 'token-group-options custom-select-options';
    list.setAttribute('popover', 'manual');
    list.setAttribute('role', 'listbox');
    list.setAttribute('aria-label', trigger.getAttribute('aria-label'));
    trigger.setAttribute('aria-controls', list.id);
    label.id = `${list.id}-value`;
    trigger.setAttribute('aria-describedby', label.id);
    wrapper.append(trigger, list);
    // Keep the original form control for HTMX serialization and eligibility.
    // It is hidden and never opens the browser's native picker.
    select.hidden = true;
    select.classList.add('custom-select-source');
    let choices = [], active = -1, search = '', searchTimer;
    const state = { wrapper, list, close, sync, observer: new MutationObserver(sync) };
    function close() {
      if (list.matches(':popover-open')) list.hidePopover();
      trigger.setAttribute('aria-expanded', 'false');
      trigger.removeAttribute('aria-activedescendant');
      if (openSelect === state) openSelect = null;
      clearTimeout(searchTimer); search = '';
    }
    function highlight(index) {
      active = index;
      [...list.children].forEach((option, i) => option.classList.toggle('is-highlighted', i === index));
      if (list.children[index]) {
        trigger.setAttribute('aria-activedescendant', list.children[index].id);
        list.children[index].scrollIntoView({ block: 'nearest' });
      }
    }
    function sync() {
      label.textContent = select.selectedOptions[0]?.textContent || 'Choose an option';
      trigger.disabled = select.disabled;
      if (openSelect === state) renderOptions();
    }
    function renderOptions() {
      choices = [...select.options].filter(option => !option.hidden && !option.disabled);
      list.replaceChildren(...choices.map((source, index) => {
        const option = document.createElement('div');
        option.id = `${list.id}-${index}`;
        option.className = 'token-group-option custom-select-option';
        option.setAttribute('role', 'option');
        option.setAttribute('aria-selected', String(source.selected));
        option.textContent = source.textContent;
        option.addEventListener('pointerdown', event => event.preventDefault());
        option.addEventListener('pointermove', () => highlight(index));
        option.addEventListener('click', () => choose(index));
        return option;
      }));
      active = choices.findIndex(option => option.selected);
    }
    function open() {
      if (trigger.disabled) return;
      openSelect?.close();
      renderOptions();
      if (!choices.length) return;
      list.showPopover();
      openSelect = state;
      trigger.setAttribute('aria-expanded', 'true');
      positionDropdown(trigger, list);
      if (active >= 0) highlight(active);
    }
    function choose(index) {
      if (!choices[index]) return;
      select.value = choices[index].value;
      close();
      sync();
      trigger.focus({ preventScroll: true });
      select.dispatchEvent(new Event('change', { bubbles: true }));
    }
    trigger.addEventListener('click', () => openSelect === state ? close() : open());
    trigger.addEventListener('keydown', event => {
      const isOpen = openSelect === state;
      if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) {
        event.preventDefault();
        if (!isOpen) open();
        if (!choices.length) return;
        if (event.key === 'Home') highlight(0);
        else if (event.key === 'End') highlight(choices.length - 1);
        else highlight((active + (event.key === 'ArrowDown' ? 1 : -1) + choices.length) % choices.length);
      } else if (event.key === 'Enter' || event.key === ' ') {
        event.preventDefault();
        if (isOpen) choose(active); else open();
      } else if (event.key === 'Escape' && isOpen) {
        event.preventDefault(); event.stopPropagation(); close();
      } else if (event.key === 'Tab') close();
      else if (event.key.length === 1 && !event.ctrlKey && !event.metaKey && !event.altKey) {
        event.preventDefault();
        if (!isOpen) open();
        clearTimeout(searchTimer);
        search += event.key.toLocaleLowerCase();
        let index = choices.findIndex(option => option.textContent.toLocaleLowerCase().startsWith(search));
        if (index < 0) { search = event.key.toLocaleLowerCase(); index = choices.findIndex(option => option.textContent.toLocaleLowerCase().startsWith(search)); }
        if (index >= 0) highlight(index);
        searchTimer = setTimeout(() => { search = ''; }, 700);
      }
    });
    trigger.addEventListener('blur', close);
    select.addEventListener('change', sync);
    select.syncCustomSelect = sync;
    state.observer.observe(select, { subtree: true, childList: true, attributes: true });
    customSelects.set(select, state);
    sync();
  });
}
document.addEventListener('DOMContentLoaded', initCustomSelects);
document.addEventListener('htmx:after:settle', initCustomSelects);
document.addEventListener('htmx:beforeSwap', () => openSelect?.close());
document.addEventListener('pointerdown', event => {
  if (openSelect && !openSelect.wrapper.contains(event.target)) openSelect.close();
});
document.addEventListener('scroll', event => {
  if (openSelect && !openSelect.list.contains(event.target)) openSelect.close();
}, true);
window.addEventListener('resize', () => openSelect?.close());

(() => {
  const { settings } = window.dashboardSettings;
  function apply() {
    const { order, hidden } = settings.breakdowns;
    const sections = document.getElementById('breakdowns');
    const controls = document.querySelector('.breakdown-preferences');
    order.forEach((id, index) => {
      const section = sections?.querySelector(`[data-breakdown="${id}"]`);
      if (section) {
        section.hidden = hidden.includes(id);
        if (sections.children[index] !== section) sections.insertBefore(section, sections.children[index] || null);
      }
      const row = controls?.querySelector(`[data-breakdown-preference="${id}"]`);
      if (row) {
        row.querySelector('input').checked = !hidden.includes(id);
        row.querySelector('[data-breakdown-move="up"]').disabled = index === 0;
        row.querySelector('[data-breakdown-move="down"]').disabled = index === order.length - 1;
        // Leave rows in place unless their order changed, preserving checkbox focus.
        if (controls.children[index] !== row) controls.insertBefore(row, controls.children[index] || null);
      }
    });
  }
  function save(change) {
    const next = structuredClone(settings.breakdowns);
    change(next);
    window.dashboardSettings.save('breakdowns', next);
    apply();
  }
  document.addEventListener('change', event => {
    const id = event.target.dataset.breakdownVisible;
    if (!settings.breakdowns.order.includes(id)) return;
    save(next => {
      next.hidden = next.hidden.filter(value => value !== id);
      if (!event.target.checked) next.hidden.push(id);
    });
  });
  document.addEventListener('click', event => {
    const button = event.target.closest('[data-breakdown-move]');
    if (!button) return;
    const id = button.closest('[data-breakdown-preference]').dataset.breakdownPreference;
    const index = settings.breakdowns.order.indexOf(id);
    const target = index + (button.dataset.breakdownMove === 'up' ? -1 : 1);
    if (index < 0 || target < 0 || target >= settings.breakdowns.order.length) return;
    save(next => { [next.order[index], next.order[target]] = [next.order[target], next.order[index]]; });
    button.focus();
  });
  document.addEventListener('settingschange', event => {
    if (event.detail.section === 'breakdowns') apply();
  });
  // A live refresh can render before an in-flight save lands.
  document.addEventListener('htmx:after:settle', apply);
})();

// The backup time is saved with the browser's time zone, so it stays at the
// same local time across daylight saving changes.
function initBackupSchedule() {
  const input = document.querySelector('[data-backup-time]');
  if (!input) return;
  const { settings } = window.dashboardSettings;
  const zoneLabel = document.querySelector('[data-backup-zone]');
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  function render() {
    const { time, timezone } = settings.backup;
    if (document.activeElement !== input) input.value = time;
    zoneLabel.textContent = timezone ? ` (${timezone})` : '';
  }
  input.addEventListener('change', () => {
    if (input.value) window.dashboardSettings.save('backup', { time: input.value, timezone: zone });
    render();
  });
  input.addEventListener('blur', render);
  document.addEventListener('settingschange', event => {
    if (event.detail.section === 'backup') render();
  });
}
document.addEventListener('DOMContentLoaded', initBackupSchedule);

// prevent list collapse on live refresh
(() => {
  let expanded = false;
  function apply() {
    const toggle = document.querySelector('[data-backup-list-toggle]');
    if (!toggle) return;
    if (!toggle.dataset.more) toggle.dataset.more = toggle.textContent;
    toggle.setAttribute('aria-expanded', String(expanded));
    toggle.textContent = expanded ? 'Show fewer' : toggle.dataset.more;
    document.getElementById(toggle.getAttribute('aria-controls')).hidden = !expanded;
  }
  document.addEventListener('click', e => {
    if (!e.target.closest('[data-backup-list-toggle]')) return;
    expanded = !expanded;
    apply();
  });
  document.addEventListener('htmx:after:settle', apply);
})();

// Preserve desktop access to every filter; mobile starts with ranges only.
document.addEventListener('DOMContentLoaded', () => {
  const mobile = window.matchMedia('(max-width: 768px)');
  const sync = () => document.querySelectorAll('.filter-disclosure').forEach(el => { el.open = !mobile.matches; });
  sync();
  mobile.addEventListener('change', sync);
});

let pendingNavLink = null;
function startNavigation(link) {
  document.documentElement.classList.add('is-navigating');
  const group = link?.closest('#site-nav, .filterbar .presets');
  const previous = group?.querySelector('a.active');
  if (!group || previous === link) return;
  previous?.classList.remove('active');
  link.classList.add('active');
  pendingNavLink = { link, previous };
}
function stopNavigation() {
  document.documentElement.classList.remove('is-navigating');
  if (!pendingNavLink) return;
  pendingNavLink.link.classList.remove('active');
  pendingNavLink.previous?.classList.add('active');
  pendingNavLink = null;
}
document.addEventListener('click', e => {
  if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  const link = e.target.closest('a[href]');
  if (!link || link.target || link.hasAttribute('download') || link.hasAttribute('hx-get')) return;
  if (link.origin !== location.origin) return;
  if (link.hash && link.pathname === location.pathname && link.search === location.search) return;
  startNavigation(link);
});
document.addEventListener('submit', e => {
  if (!e.defaultPrevented) startNavigation();
});
document.addEventListener('keydown', e => {
  if (e.key === 'Escape') stopNavigation();
});
window.addEventListener('pageshow', e => {
  if (e.persisted) stopNavigation();
});
