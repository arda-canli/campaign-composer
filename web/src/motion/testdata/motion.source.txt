/*!
 * Composer · Daylight Press · motion.js (global DP), v1.0, 2026-11-25
 *
 * Motion components for the final mockups. Dependency-free; GSAP is optional.
 * Load after GSAP if a page uses it, and before any page script:
 *   <script src="https://cdnjs.cloudflare.com/ajax/libs/gsap/3.12.5/gsap.min.js"></script>   (optional)
 *   <script src="motion.js"></script>
 *
 * The motion rule: system actions are mechanical (punch, flap, print, feed, jam: steps,
 * hard cuts, small overshoots); human actions are smooth (signature, stamp landing).
 *
 * Every component:
 *   - leaves the element in its final, readable state when it ends or is cancelled;
 *   - honours reduced motion (the OS setting, or data-dp-reduced on <html>) by jumping
 *     straight to that final state;
 *   - can be replayed: calling it again on the same element cancels the running one.
 * Promises never reject. They resolve to true when the animation completed and to
 * false when it was cancelled or superseded.
 *
 * API (details in the JSDoc above each function):
 *   DP.reduced()                                  -> boolean
 *   DP.flap(el, value, {pad, duration, steps, from, comma, cut})        -> Promise<boolean>
 *   DP.punch(chipEl, {delay, instant})            -> Promise<boolean>
 *   DP.unpunch(chipEl, {remove, instant})         -> Promise<boolean>  (false for system chips)
 *   DP.tape(el, {onProgress(chars, lines), lineDuration, delay})        -> Promise<boolean>
 *   DP.slip(listEl, steps|null, {timeScale, gap, min, max, delay, onStep(i, phase, step)}) -> Promise<boolean>
 *   DP.signature(pathOrSvg, {duration, delay})    -> Promise<boolean>
 *   DP.stamp(stampEl, {sheet, duration, delay})   -> Promise<boolean>
 *   DP.circle(el, {duration, delay, instant})     -> Promise<boolean>
 *   DP.conveyor(trackEl, {total, ratePerSec, pauseAt, pauseFor, retryTickets, onTick, onEvent,
 *               perTicket, pitch, speed, channel, initial, jamText})
 *       -> { run(): Promise<boolean>, stop(), finish(), onTicketClick(fn), destroy(), state(), sent() }
 *   DP.constellation(canvas, {total, lit, sms, email, samples, seed, drift, focus, onHover, onClick})
 *       -> { setLit(count, {sms, email}, {instant}), onHover(fn), onClick(fn), highlight(id),
 *            stats(), redraw(), destroy() }
 *   DP.counterGSM(text) -> {chars, encoding, units, parts, nonGsm, ext, single, perPart}
 *   Helpers: DP.tabs(tablist), DP.drawer(dialog), DP.toast(text, opts), DP.upgrade(root),
 *            DP.format(n), DP.ease
 */
(function (root, factory) {
  'use strict';
  var DP = factory(root);
  if (typeof module === 'object' && module && module.exports) module.exports = DP;
  if (root && typeof root === 'object') root.DP = DP;
}(typeof window !== 'undefined' ? window : (typeof globalThis !== 'undefined' ? globalThis : this), function (root) {
  'use strict';

  var doc = root.document || null;
  var SVGNS = 'http://www.w3.org/2000/svg';
  var DP = { version: '1.0.0' };
  function noop() {}

  /* ---------- Frames, eases, jobs ---------- */

  function now() { return root.performance && root.performance.now ? root.performance.now() : Date.now(); }
  // requestAnimationFrame everywhere; the timeout path exists only for non-browser hosts (node tests).
  function frame(cb) { return root.requestAnimationFrame ? root.requestAnimationFrame(cb) : setTimeout(function () { cb(now()); }, 16); }
  function cancelFrame(id) { if (root.cancelAnimationFrame) root.cancelAnimationFrame(id); else clearTimeout(id); }

  /**
   * Easing functions, p in [0, 1]. Mechanical: steps(n), back(s). Human: human (sine in-out).
   * Also registered with GSAP when it is present: 'dp.human', 'dp.punch', 'dp.stamp'.
   * @type {{linear:Function, in:Function, out:Function, inOut:Function, quad:Function, human:Function, back:Function, steps:Function}}
   */
  var ease = {
    linear: function (p) { return p; },
    in: function (p) { return p * p * p; },
    out: function (p) { return 1 - Math.pow(1 - p, 3); },
    inOut: function (p) { return p < 0.5 ? 4 * p * p * p : 1 - Math.pow(-2 * p + 2, 3) / 2; },
    quad: function (p) { return p < 0.5 ? 2 * p * p : 1 - Math.pow(-2 * p + 2, 2) / 2; },
    human: function (p) { return -(Math.cos(Math.PI * p) - 1) / 2; },
    back: function (s) { s = s == null ? 1.7 : s; return function (p) { var q = p - 1; return 1 + (s + 1) * q * q * q + s * q * q; }; },
    steps: function (n) { return function (p) { return p >= 1 ? 1 : Math.floor(p * n) / n; }; }
  };
  DP.ease = ease;
  if (root.gsap && typeof root.gsap.registerEase === 'function') {
    try {
      root.gsap.registerEase('dp.human', ease.human);
      root.gsap.registerEase('dp.punch', ease.back(3));
      root.gsap.registerEase('dp.stamp', ease.back(1.8));
    } catch (e) { /* GSAP is optional */ }
  }

  // A job is one running animation on one element. Claiming a slot cancels whatever ran there,
  // which is what makes every "Replay" button safe to press twice.
  var registry = typeof WeakMap === 'function' ? new WeakMap() : null;
  function makeJob() {
    var j = { alive: true, raf: 0, cleanup: [], pending: null };
    j.cancel = function () {
      if (!j.alive) return;
      j.alive = false;
      if (j.raf) cancelFrame(j.raf);
      for (var i = 0; i < j.cleanup.length; i++) { try { j.cleanup[i](); } catch (e) { /* keep cancelling */ } }
      j.cleanup = [];
      if (j.pending) { var r = j.pending; j.pending = null; r(false); }
    };
    return j;
  }
  function claim(el, key) {
    var j = makeJob();
    if (!registry || !el) return j;
    var slots = registry.get(el);
    if (!slots) { slots = {}; registry.set(el, slots); }
    if (slots[key]) slots[key].cancel();
    slots[key] = j;
    return j;
  }
  // A finished job must not run its cleanups when a later call claims the slot.
  function done(j) { j.alive = false; j.cleanup = []; j.pending = null; return true; }

  // One tween on the frame clock. onFrame(p) gets p in [0, 1]; the last call is always p = 1.
  function tween(j, seconds, onFrame) {
    return new Promise(function (resolve) {
      if (!j.alive) { resolve(false); return; }
      if (!(seconds > 0)) { onFrame(1); resolve(true); return; }
      var start = null, ms = seconds * 1000;
      j.pending = resolve;
      function step(t) {
        if (!j.alive) return;
        if (start === null) start = t;
        var p = Math.min(1, (t - start) / ms);
        onFrame(p);
        if (p < 1) { j.raf = frame(step); return; }
        j.raf = 0; j.pending = null; resolve(true);
      }
      j.raf = frame(step);
    });
  }
  function wait(j, seconds) { return tween(j, seconds, noop); }

  /* ---------- Small helpers ---------- */

  function mk(tag, cls, text) {
    var n = doc.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }
  function clamp(v, a, b) { return v < a ? a : v > b ? b : v; }
  function pad(n, w) { var s = String(n); while (s.length < w) s = '0' + s; return s; }
  function group(s) { return s.replace(/\B(?=(\d{3})+(?!\d))/g, ','); }
  function nfc(s) { s = String(s == null ? '' : s); return s.normalize ? s.normalize('NFC') : s; }
  function codePoints(s) { return Array.from(nfc(s)).length; }
  function cssNum(el, prop, fallback) {
    var v = parseFloat(root.getComputedStyle(el).getPropertyValue(prop));
    return isFinite(v) ? v : fallback;
  }
  function each(list, fn) { Array.prototype.forEach.call(list || [], fn); }
  function fn(f) { return typeof f === 'function' ? f : noop; }
  // Web Animations for tiny mechanical accents (flicks, slams). Skipped under reduced motion.
  function accent(el, frames, options) {
    if (!el || !el.animate || DP.reduced()) return null;
    try { return el.animate(frames, options); } catch (e) { return null; }
  }

  /**
   * Formats a number with en-US grouping: 1284 -> "1,284".
   * @param {number} n
   * @returns {string}
   */
  DP.format = function (n) { n = Math.round(+n || 0); return (n < 0 ? '-' : '') + group(String(Math.abs(n))); };

  /**
   * Whether motion should be reduced: the OS setting, or data-dp-reduced on <html>
   * (used by galleries to preview the reduced-motion final states).
   * @returns {boolean}
   */
  DP.reduced = function () {
    if (doc && doc.documentElement && doc.documentElement.hasAttribute('data-dp-reduced')) return true;
    try { return !!(root.matchMedia && root.matchMedia('(prefers-reduced-motion: reduce)').matches); } catch (e) { return false; }
  };

  /* ---------- Split-flap ---------- */

  var CELL = /[0-9A-Za-z]/;
  function flapParts(el) {
    var cells = null, sr = null;
    for (var i = 0; i < el.children.length; i++) {
      var c = el.children[i];
      if (c.classList.contains('dp-flap__cells')) cells = c;
      else if (c.classList.contains('dp-sr')) sr = c;
    }
    if (!cells) {
      el.textContent = '';
      cells = mk('span', 'dp-flap__cells');
      cells.setAttribute('aria-hidden', 'true');
      sr = mk('span', 'dp-sr');
      el.appendChild(cells);
      el.appendChild(sr);
    }
    return { cells: cells, sr: sr };
  }
  // At most one flick per tile every 220 ms: a counter fed every frame (100 sends a second)
  // stays readable instead of being permanently folded.
  function flick(cell) {
    var t = now();
    if (cell._dpFlick && t - cell._dpFlick < 220) return;
    cell._dpFlick = t;
    accent(cell, [{ transform: 'perspective(3em) rotateX(-70deg)', filter: 'brightness(.9)' }, { transform: 'none', filter: 'none' }],
      { duration: 100, easing: 'steps(2, end)' });
  }
  function flapPaint(el, str, cut) {
    var parts = flapParts(el), cells = parts.cells;
    var chars = Array.from(str);
    var shape = chars.map(function (c) { return CELL.test(c) ? '#' : c; }).join('');
    if (cells.getAttribute('data-shape') !== shape) {
      cells.textContent = '';
      chars.forEach(function (c) {
        var isCell = CELL.test(c);
        cells.appendChild(mk(isCell ? 'b' : 'i', isCell ? 'dp-flap__d' : 'dp-flap__sep', c));
      });
      cells.setAttribute('data-shape', shape);
    } else {
      for (var i = 0; i < chars.length; i++) {
        var node = cells.children[i];
        if (node.textContent !== chars[i]) { node.textContent = chars[i]; if (cut) flick(node); }
      }
    }
    if (parts.sr) parts.sr.textContent = str;
  }
  function flapText(v, w, comma) { var s = pad(Math.max(0, Math.round(v)), w); return comma ? group(s) : s; }
  function flapValue(el) {
    var v = el.getAttribute('data-value');
    if (v !== null && v !== '' && isFinite(+v)) return +v;
    if (el.querySelector('.dp-flap__cells')) return null;
    var digits = (el.textContent || '').replace(/[^0-9]/g, '');
    return digits ? +digits : null;
  }

  /**
   * Split-flap counter. Numbers get comma grouping and one tile per digit; each change is a
   * hard cut with a short mechanical flick on the tiles that changed. Strings (clocks such as
   * "14:02:11") get one tile per letter or digit and a hard cut per change.
   * The element keeps the value in data-value and a visually hidden copy for screen readers.
   * @param {HTMLElement} el Any inline element; it gets the class dp-flap.
   * @param {number|string} value Target. Numbers are rounded and clamped at 0.
   * @param {Object} [opts]
   * @param {number} [opts.pad] Minimum digits, zero-padded (default data-pad or 0). pad 4 shows 968 as 0,968.
   * @param {number} [opts.duration] Seconds to count from the current value (numbers only). 0 = cut now.
   * @param {number} [opts.steps] Discrete stops while counting (default 20 per second): mechanical, not smooth.
   * @param {number} [opts.from] Start value; default is the current value.
   * @param {boolean} [opts.comma=true] Group thousands with commas.
   * @param {boolean} [opts.cut=true] Flick the changed tiles.
   * @returns {Promise<boolean>}
   */
  DP.flap = function (el, value, opts) {
    if (!el || !doc) return Promise.resolve(false);
    opts = opts || {};
    var j = claim(el, 'flap');
    el.classList.add('dp-flap');
    var w = opts.pad != null ? +opts.pad : +(el.getAttribute('data-pad') || 0);
    var comma = opts.comma !== false;
    var numeric = typeof value === 'number' && isFinite(value);
    function paint(v, cut) {
      flapPaint(el, numeric ? flapText(v, w, comma) : String(v), cut);
      el.setAttribute('data-value', numeric ? String(Math.max(0, Math.round(v))) : String(v));
    }
    var from = opts.from != null ? +opts.from : flapValue(el);
    var seconds = DP.reduced() ? 0 : +(opts.duration || 0);
    if (!numeric || !(seconds > 0)) {
      paint(value, opts.cut !== false);
      done(j);
      return Promise.resolve(true);
    }
    if (from === null || !isFinite(from)) from = 0;
    var stepper = ease.steps(opts.steps || Math.max(4, Math.round(seconds * 20)));
    var last = null;
    return tween(j, seconds, function (p) {
      var v = Math.round(from + (value - from) * stepper(p));
      if (v !== last) { last = v; paint(v, true); }
    }).then(function (ok) { if (ok) done(j); return ok; });
  };

  /* ---------- Die-cut chips ---------- */

  function chipDie(chip) { var p = chip.parentElement; return p && p.classList.contains('dp-die') ? p : null; }
  function chipLift(chip) { return chipDie(chip) ? { x: -4, y: -5, r: cssNum(chip, '--dp-chip-r', 0) } : { x: 0, y: 0, r: 0 }; }
  function chipText(chip) { var t = chip.querySelector('.dp-chip__text'); return (t ? t.textContent : chip.textContent).trim(); }
  function chipLabel(chip, inPlay) {
    var x = chip.querySelector('.dp-chip__x');
    if (x) x.setAttribute('aria-label', (inPlay ? 'Remove rule: ' : 'Add rule back: ') + chipText(chip));
  }
  function place(el, x, y, r, s) {
    el.style.transform = 'translate(' + x.toFixed(2) + 'px,' + y.toFixed(2) + 'px) rotate(' + r.toFixed(2) + 'deg) scale(' + s.toFixed(3) + ')';
  }

  /**
   * Die-cut punch: the chip is pressed flat into its dashed die, then pops out to its lifted,
   * slightly rotated rest pose with a small overshoot (back.out(3), 0.2 s). Removes is-out.
   * With a delay, the chip shows as a flat dashed cut-out until its turn, so a row of chips can
   * punch one by one. Updates the remove button's aria-label to "Remove rule: ...".
   * @param {HTMLElement} chipEl A .dp-chip, normally inside a .dp-die (sets the lift and --dp-chip-r tilt).
   * @param {Object} [opts]
   * @param {number} [opts.delay=0] Seconds before the punch.
   * @param {boolean} [opts.instant=false] Jump to the punched state.
   * @returns {Promise<boolean>}
   */
  DP.punch = function (chipEl, opts) {
    var chip = chipEl;
    if (!chip) return Promise.resolve(false);
    opts = opts || {};
    var j = claim(chip, 'chip');
    var delay = +opts.delay || 0;
    function rest() { chip.style.transform = ''; chip.classList.remove('is-punching'); chip.classList.remove('is-out'); chipLabel(chip, true); }
    if (DP.reduced() || opts.instant) { rest(); done(j); return Promise.resolve(true); }
    var lift = chipLift(chip), die = chipDie(chip), pop = ease.back(3);
    j.cleanup.push(rest);
    if (delay > 0) { chip.style.transform = ''; chip.classList.add('is-out'); }
    return wait(j, delay).then(function (ok) {
      if (!ok) return false;
      chip.classList.remove('is-out');
      chip.classList.add('is-punching');
      chipLabel(chip, true);
      place(chip, 0, 0, 0, 0.9);
      if (die) accent(die, [{ backgroundColor: 'rgba(242, 90, 29, .22)' }, { backgroundColor: 'rgba(242, 90, 29, 0)' }], { duration: 260, easing: 'steps(3, end)' });
      return tween(j, 0.2, function (p) {
        var e = pop(p);
        place(chip, lift.x * e, lift.y * e, lift.r * e, 0.9 + 0.1 * e);
      });
    }).then(function (ok) { if (ok) { rest(); done(j); } return ok; });
  };

  function collapseDie(j, chip) {
    var die = chip.closest('.dp-die') || chip;
    var width = die.offsetWidth;
    die.style.overflow = 'hidden';
    return tween(j, 0.22, function (p) {
      var e = ease.inOut(p);
      die.style.maxWidth = (width * (1 - e)).toFixed(1) + 'px';
      die.style.opacity = String(1 - e);
    }).then(function (ok) { if (ok) { die.remove(); done(j); } return ok; });
  }

  /**
   * Removal: the chip lifts a hair, then drops back flat into its die in four hard steps and
   * stays there as a dashed, struck-through cut-out (is-out; the x turns into a +), so it can
   * be punched back in with DP.punch. A system chip (.dp-chip--sys, the consent rule) refuses
   * with a short mechanical shake and resolves false.
   * @param {HTMLElement} chipEl The .dp-chip.
   * @param {Object} [opts]
   * @param {boolean} [opts.remove=false] Also collapse the die and remove it from the DOM.
   * @param {boolean} [opts.instant=false] Skip the animation.
   * @returns {Promise<boolean>} false for a system chip or when cancelled.
   */
  DP.unpunch = function (chipEl, opts) {
    var chip = chipEl;
    if (!chip) return Promise.resolve(false);
    opts = opts || {};
    var j = claim(chip, 'chip');
    var lift = chipLift(chip);
    if (chip.classList.contains('dp-chip--sys')) {
      if (DP.reduced()) { done(j); return Promise.resolve(false); }
      j.cleanup.push(function () { chip.style.transform = ''; });
      return tween(j, 0.3, function (p) {
        var k = Math.floor(p * 6), dx = p >= 1 ? 0 : (k % 2 ? -3 : 3) * (1 - p);
        place(chip, lift.x + dx, lift.y, lift.r, 1);
      }).then(function () { chip.style.transform = ''; done(j); return false; });
    }
    function flat() { chip.style.transform = ''; chip.classList.remove('is-punching'); chip.classList.add('is-out'); chipLabel(chip, false); }
    if (DP.reduced() || opts.instant) {
      flat();
      if (opts.remove) { var d = chip.closest('.dp-die'); (d || chip).remove(); }
      done(j);
      return Promise.resolve(true);
    }
    j.cleanup.push(function () { chip.style.transform = ''; chip.classList.remove('is-punching'); });
    var drop = ease.steps(4);
    return tween(j, 0.09, function (p) {
      var e = ease.out(p);
      place(chip, lift.x - 2 * e, lift.y - 4 * e, lift.r * (1 + 0.5 * e), 1 + 0.03 * e);
    }).then(function (ok) {
      if (!ok) return false;
      chip.classList.add('is-punching');
      return tween(j, 0.16, function (p) {
        var e = 1 - drop(p);
        place(chip, (lift.x - 2) * e, (lift.y - 4) * e, lift.r * 1.5 * e, 0.98 + 0.05 * e);
      });
    }).then(function (ok) {
      if (!ok) return false;
      flat();
      if (!opts.remove) { done(j); return true; }
      return collapseDie(j, chip);
    });
  };

  /* ---------- Receipt tape ---------- */

  var NOCOUNT = /\bdp-receipt__(head|lab|cut)\b/;
  function lineText(line) {
    var out = '';
    (function walk(node) {
      for (var c = node.firstChild; c; c = c.nextSibling) {
        if (c.nodeType === 3) out += c.nodeValue;
        else if (c.nodeType === 1) {
          if (c.hasAttribute('data-value')) out += c.getAttribute('data-value');
          else walk(c);
        }
      }
    })(line);
    return out.trim();
  }
  function lineCount(line) {
    if (line.hasAttribute('data-dp-nocount') || line.getAttribute('aria-hidden') === 'true' || NOCOUNT.test(line.className)) return 0;
    return codePoints(lineText(line));
  }
  function splitText(paper) {
    var lines = paper.textContent.replace(/^\n+|\n+$/g, '').split('\n');
    paper.textContent = '';
    lines.forEach(function (t) { paper.appendChild(mk('span', 'dp-receipt__row', t.trim())); });
  }

  /**
   * Receipt-tape print of the element's existing content, one line per step, feeding up out
   * of the slot below it (clip + translate, so layout never jumps). The torn top edge shows
   * first; the bottom edge and cut line arrive last. Adds is-printing to a sibling .dp-slot.
   *
   * Lines are the paper's child elements. A paper with no child elements is split on newlines.
   * Counting: each counted line adds its code points (NFC), plus 1 for the soft wrap between
   * counted lines. An element with data-value counts as that value, so
   * <span class="dp-var" data-value="Elif">{{first_name}}</span> counts 4, not 14.
   * Lines with data-dp-nocount, aria-hidden="true", or the head / lab / cut classes count 0.
   * @param {HTMLElement} el A .dp-receipt__paper, or an element that contains one.
   * @param {Object} [opts]
   * @param {function(number, number)} [opts.onProgress] Called with (charsShown, linesShown) per line; drive a DP.flap with it.
   * @param {number} [opts.lineDuration=0.12] Seconds per line.
   * @param {number} [opts.delay=0] Seconds before the first line.
   * @returns {Promise<boolean>}
   */
  DP.tape = function (el, opts) {
    if (!el || !doc) return Promise.resolve(false);
    opts = opts || {};
    var paper = el.classList.contains('dp-receipt__paper') ? el : (el.querySelector('.dp-receipt__paper') || el);
    var j = claim(paper, 'tape');
    var report = fn(opts.onProgress);
    var unit = paper.closest('.dp-receipt-unit');
    var slot = unit ? unit.querySelector('.dp-slot') : null;
    function clear() {
      paper.style.clipPath = ''; paper.style.webkitClipPath = ''; paper.style.transform = '';
      if (slot) slot.classList.remove('is-printing');
    }
    clear();
    if (!paper.children.length && paper.textContent.trim()) splitText(paper);
    var lines = Array.prototype.slice.call(paper.children);
    var cum = [], acc = 0, counted = 0;
    lines.forEach(function (ln, i) {
      var c = lineCount(ln);
      if (c > 0) { acc += c + (counted ? 1 : 0); counted++; }
      cum[i] = acc;
    });
    var total = acc;
    if (root.getComputedStyle(paper).position === 'static') paper.style.position = 'relative';
    var H = paper.offsetHeight;
    if (DP.reduced() || !H || !lines.length) { report(total, lines.length); done(j); return Promise.resolve(true); }
    j.cleanup.push(clear);
    var top0 = lines[0].offsetTop;
    var bottoms = lines.map(function (ln) { return ln.offsetTop + ln.offsetHeight; });
    var per = opts.lineDuration != null ? Math.max(0, +opts.lineDuration) : 0.12;
    function show(k) {
      var visible = k >= lines.length ? H : (k === 0 ? top0 : bottoms[k - 1]);
      var hide = Math.max(0, H - visible);
      var clip = 'inset(0 0 ' + hide.toFixed(1) + 'px 0)';
      paper.style.clipPath = clip;
      paper.style.webkitClipPath = clip;
      paper.style.transform = hide ? 'translateY(' + hide.toFixed(1) + 'px)' : '';
      report(k ? cum[Math.min(k, lines.length) - 1] : 0, k);
    }
    show(0);
    if (slot) slot.classList.add('is-printing');
    var k = 0;
    return wait(j, +opts.delay || 0).then(function next(ok) {
      if (!ok) return false;
      k++;
      show(k);
      accent(lines[k - 1], [{ opacity: 0.35 }, { opacity: 1 }], { duration: Math.max(60, per * 900), easing: 'steps(2, end)' });
      if (k >= lines.length) { clear(); report(total, lines.length); done(j); return true; }
      return wait(j, per).then(next);
    });
  };

  /* ---------- Routing slip ---------- */

  function fmtMs(ms) { return ms < 1000 ? Math.round(ms) + ' ms' : (ms / 1000).toFixed(1) + ' s'; }
  function slipRow(step) {
    var li = mk('li', 'dp-slip__row');
    li.setAttribute('data-state', step.state || 'done');
    if (step.ms != null) li.setAttribute('data-ms', String(step.ms));
    var hole = mk('span', 'dp-slip__hole'); hole.setAttribute('aria-hidden', 'true');
    var body = mk('span', 'dp-slip__body');
    if (step.tool) body.appendChild(mk('code', 'dp-slip__tool', step.tool));
    body.appendChild(mk('span', 'dp-slip__label', step.label || step.tool || ''));
    var time = mk('span', 'dp-slip__time', step.ms != null ? fmtMs(+step.ms) : '');
    var stamp = mk('span', 'dp-slip__stamp', step.stamp || (step.state === 'error' ? 'failed' : 'done'));
    stamp.setAttribute('aria-hidden', 'true');
    li.appendChild(hole); li.appendChild(body); li.appendChild(time); li.appendChild(stamp);
    return li;
  }

  /**
   * Routing slip: Claude's tool calls fill one by one. Each row goes pending -> running (its
   * timer counts up to the step's real duration) -> done (the hole is punched and a small
   * "done" stamp lands in two hard steps). Display times are the real ones; playback time is
   * scaled with timeScale and clamped to [min, max] so a 6.1 s step does not stall a demo.
   * @param {HTMLElement} listEl The <ol class="dp-slip__rows">.
   * @param {Array<{tool:string, label:string, ms:number, stamp?:string, state?:('done'|'error')}>|null} steps
   *   Rows to render (replaces the list's content). Pass null to replay the rows already in the
   *   list; they are read from .dp-slip__row with data-ms, and their current time text is kept.
   * @param {Object} [opts]
   * @param {number} [opts.timeScale=1] Playback seconds per real second.
   * @param {number} [opts.min=0.25] Shortest step on screen, seconds.
   * @param {number} [opts.max=2.4] Longest step on screen, seconds.
   * @param {number} [opts.gap=0.14] Pause between rows, seconds.
   * @param {number} [opts.delay=0] Seconds before the first row.
   * @param {boolean} [opts.instant=false] Show the final state now.
   * @param {function(number, string, Object)} [opts.onStep] (index, 'start'|'done', step). Under reduced
   *   motion or instant, only 'done' fires, for every row, so pages still reach their final state.
   * @returns {Promise<boolean>}
   */
  DP.slip = function (listEl, steps, opts) {
    if (!listEl || !doc) return Promise.resolve(false);
    opts = opts || {};
    var j = claim(listEl, 'slip');
    var given = Array.isArray(steps);
    if (given) { listEl.textContent = ''; steps.forEach(function (s) { listEl.appendChild(slipRow(s)); }); }
    var rows = Array.prototype.filter.call(listEl.children, function (c) { return c.classList.contains('dp-slip__row'); });
    var model = rows.map(function (li, i) {
      var s = given ? steps[i] : {};
      var time = li.querySelector('.dp-slip__time');
      var ms = s.ms != null ? +s.ms : +(li.getAttribute('data-ms') || 0);
      var finalState = s.state || (given ? 'done' : (li.getAttribute('data-final') || li.getAttribute('data-state') || 'done'));
      if (!given && !li.hasAttribute('data-final')) li.setAttribute('data-final', finalState);
      var finalTime = given ? (s.ms != null ? fmtMs(ms) : '') : (li.getAttribute('data-time') || (time ? time.textContent : ''));
      if (!given && time && !li.hasAttribute('data-time')) li.setAttribute('data-time', finalTime);
      return { li: li, ms: ms, time: time, stamp: li.querySelector('.dp-slip__stamp'), final: finalState, finalTime: finalTime, step: given ? s : { ms: ms } };
    });
    var onStep = fn(opts.onStep);
    function settle(m) { m.li.setAttribute('data-state', m.final); if (m.time) m.time.textContent = m.finalTime; }
    j.cleanup.push(function () { model.forEach(settle); listEl.removeAttribute('aria-busy'); });
    if (DP.reduced() || opts.instant) {
      model.forEach(function (m, i) { settle(m); onStep(i, 'done', m.step); });
      done(j);
      return Promise.resolve(true);
    }
    model.forEach(function (m) { m.li.setAttribute('data-state', 'pending'); if (m.time) m.time.textContent = ''; });
    listEl.setAttribute('aria-busy', 'true');
    var scale = opts.timeScale != null ? +opts.timeScale : 1;
    var lo = opts.min != null ? +opts.min : 0.25, hi = opts.max != null ? +opts.max : 2.4;
    var gap = opts.gap != null ? +opts.gap : 0.14;
    var i = 0;
    return wait(j, +opts.delay || 0).then(function next(ok) {
      if (!ok) return false;
      if (i >= model.length) { listEl.removeAttribute('aria-busy'); done(j); return true; }
      var m = model[i], idx = i;
      m.li.setAttribute('data-state', 'running');
      onStep(idx, 'start', m.step);
      return tween(j, clamp(m.ms / 1000 * scale, lo, hi), function (p) {
        if (m.time) m.time.textContent = fmtMs(m.ms * p);
      }).then(function (ok2) {
        if (!ok2) return false;
        settle(m);
        accent(m.stamp, [{ scale: '1.7', opacity: 0 }, { scale: '1', opacity: 0.9 }], { duration: 140, easing: 'steps(2, end)' });
        onStep(idx, 'done', m.step);
        i++;
        return wait(j, gap).then(next);
      });
    });
  };

  /* ---------- Signature and stamp ---------- */

  function pathsOf(el) {
    if (!el) return [];
    if (el.tagName && el.tagName.toLowerCase() === 'path') return [el];
    return Array.prototype.slice.call(el.querySelectorAll('path'));
  }

  /**
   * Smooth signature: draws the stroke(s) like a pen (sine in-out), the human counterpart to the
   * mechanical system motion. The path is fully drawn at rest; this hides and redraws it.
   * Several paths draw one after another, timed by length.
   * @param {SVGPathElement|SVGSVGElement} svgPathEl A <path>, or an <svg> whose paths form the signature.
   * @param {Object} [opts]
   * @param {number} [opts.duration=1.2] Seconds for the whole signature.
   * @param {number} [opts.delay=0]
   * @returns {Promise<boolean>}
   */
  DP.signature = function (svgPathEl, opts) {
    var paths = pathsOf(svgPathEl);
    if (!paths.length) return Promise.resolve(false);
    opts = opts || {};
    var j = claim(svgPathEl, 'sig');
    var lens = paths.map(function (p) { try { return p.getTotalLength(); } catch (e) { return 0; } });
    var sum = lens.reduce(function (a, b) { return a + b; }, 0);
    function clear() { paths.forEach(function (p) { p.style.strokeDasharray = ''; p.style.strokeDashoffset = ''; }); }
    clear();
    if (DP.reduced() || !sum) { done(j); return Promise.resolve(true); }
    j.cleanup.push(clear);
    paths.forEach(function (p, i) { p.style.strokeDasharray = lens[i] + ' ' + (lens[i] + 2); p.style.strokeDashoffset = String(lens[i]); });
    var seconds = opts.duration != null ? +opts.duration : 1.2;
    return wait(j, +opts.delay || 0).then(function (ok) {
      if (!ok) return false;
      return tween(j, seconds, function (p) {
        var drawn = ease.human(p) * sum;
        for (var i = 0; i < paths.length; i++) {
          var take = clamp(drawn, 0, lens[i]);
          paths[i].style.strokeDashoffset = String(lens[i] - take);
          drawn -= lens[i];
        }
      });
    }).then(function (ok) { if (ok) { clear(); done(j); } return !!ok; });
  };

  /**
   * Rubber stamp: lands big and tilted, settles to its resting angle (--dp-stamp-r, default -8deg)
   * with an overshoot, then the sheet under it takes the hit (a short jolt). Removes is-pending
   * and the hidden attribute. The landing is smooth (a person is stamping); the jolt is physical.
   * @param {HTMLElement} stampEl The .dp-stamp.
   * @param {Object} [opts]
   * @param {HTMLElement|null} [opts.sheet] Element that shakes; default the closest .dp-signoff; null for none.
   * @param {number} [opts.duration=0.26] Seconds for the landing.
   * @param {number} [opts.delay=0]
   * @returns {Promise<boolean>}
   */
  DP.stamp = function (stampEl, opts) {
    if (!stampEl) return Promise.resolve(false);
    opts = opts || {};
    var j = claim(stampEl, 'stamp');
    var sheet = opts.sheet === null ? null : (opts.sheet || stampEl.closest('.dp-signoff'));
    var rest = cssNum(stampEl, '--dp-stamp-r', -8);
    function clear() { stampEl.style.transform = ''; stampEl.style.opacity = ''; if (sheet) sheet.style.transform = ''; }
    clear();
    stampEl.hidden = false;
    stampEl.classList.remove('is-pending');
    if (DP.reduced()) { done(j); return Promise.resolve(true); }
    j.cleanup.push(clear);
    stampEl.style.opacity = '0';
    var pop = ease.back(1.8);
    var jolt = [[0, 0], [1.5, 5], [-1.2, -1.6], [0.6, 0.8], [0, 0]];
    return wait(j, +opts.delay || 0).then(function (ok) {
      if (!ok) return false;
      return tween(j, opts.duration != null ? +opts.duration : 0.26, function (p) {
        var e = pop(p);
        stampEl.style.transform = 'rotate(' + (rest - 10 * (1 - e)).toFixed(2) + 'deg) scale(' + (2.3 - 1.3 * e).toFixed(3) + ')';
        stampEl.style.opacity = String(Math.min(1, p * 3));
      });
    }).then(function (ok) {
      if (!ok) return false;
      stampEl.style.transform = ''; stampEl.style.opacity = '';
      if (!sheet) { done(j); return true; }
      return tween(j, 0.22, function (p) {
        var f = p * (jolt.length - 1), i = Math.min(jolt.length - 2, Math.floor(f)), u = f - i;
        var x = jolt[i][0] + (jolt[i + 1][0] - jolt[i][0]) * u, y = jolt[i][1] + (jolt[i + 1][1] - jolt[i][1]) * u;
        sheet.style.transform = 'translate(' + x.toFixed(2) + 'px,' + y.toFixed(2) + 'px)';
      }).then(function (ok2) { if (ok2) { sheet.style.transform = ''; done(j); } return ok2; });
    });
  };

  /* ---------- Circled number ---------- */

  // A loose hand-drawn loop that overshoots its start, in a 100 x 60 box (stretched to fit).
  var RING_D = 'M74 9C56 -1 14 4 7 27C0 51 46 60 78 49C97 42 99 19 66 8';
  var RING_PTS = (function () {
    var segs = [[74, 9, 56, -1, 14, 4, 7, 27], [7, 27, 0, 51, 46, 60, 78, 49], [78, 49, 97, 42, 99, 19, 66, 8]];
    var pts = [];
    segs.forEach(function (s, si) {
      for (var k = si ? 1 : 0; k <= 30; k++) {
        var t = k / 30, u = 1 - t;
        pts.push([
          (u * u * u * s[0] + 3 * u * u * t * s[2] + 3 * u * t * t * s[4] + t * t * t * s[6]).toFixed(2),
          (u * u * u * s[1] + 3 * u * u * t * s[3] + 3 * u * t * t * s[5] + t * t * t * s[7]).toFixed(2)
        ]);
      }
    });
    return pts;
  })();

  /**
   * Hand-drawn circle around a number ("Duplicates 0"). Injects an SVG ring into the element
   * (class dp-circle is added) and draws it in one stroke. The ring colour is
   * --dp-circle-color (default Signal). Elements with data-dp-circle get the ring at load.
   * Drawn by growing the path, so it works with non-scaling strokes in every browser.
   * @param {HTMLElement} el The element holding the number.
   * @param {Object} [opts]
   * @param {number} [opts.duration=0.55]
   * @param {number} [opts.delay=0]
   * @param {boolean} [opts.instant=false] Draw it complete now.
   * @returns {Promise<boolean>}
   */
  DP.circle = function (el, opts) {
    if (!el || !doc) return Promise.resolve(false);
    opts = opts || {};
    var j = claim(el, 'circle');
    el.classList.add('dp-circle');
    var svg = el.querySelector(':scope > .dp-circle__ring');
    if (!svg) {
      svg = doc.createElementNS(SVGNS, 'svg');
      svg.setAttribute('class', 'dp-circle__ring');
      svg.setAttribute('viewBox', '0 0 100 60');
      svg.setAttribute('preserveAspectRatio', 'none');
      svg.setAttribute('aria-hidden', 'true');
      svg.setAttribute('focusable', 'false');
      svg.appendChild(doc.createElementNS(SVGNS, 'path'));
      el.appendChild(svg);
    }
    var path = svg.querySelector('path');
    function full() { path.setAttribute('d', RING_D); }
    if (DP.reduced() || opts.instant) { full(); done(j); return Promise.resolve(true); }
    j.cleanup.push(full);
    path.setAttribute('d', 'M74 9');
    var n = RING_PTS.length;
    return wait(j, +opts.delay || 0).then(function (ok) {
      if (!ok) return false;
      return tween(j, opts.duration != null ? +opts.duration : 0.55, function (p) {
        var k = Math.max(2, Math.round(ease.quad(p) * n));
        var d = 'M' + RING_PTS[0].join(' ');
        for (var i = 1; i < k; i++) d += 'L' + RING_PTS[i].join(' ');
        path.setAttribute('d', d);
      });
    }).then(function (ok) { if (ok) { full(); done(j); } return ok; });
  };

  /* ---------- Ticket conveyor ---------- */

  /**
   * Real-time ticket conveyor for one channel. Each ticket is a sample send that feeds out of
   * the slot past the rate gate. The belt indexes mechanically (moves for 55% of each beat,
   * dwells for the rest). At pauseAt the channel jams: the belt stops, the gate turns red, a
   * "PAUSED · Retry-After 1s" tag slams onto the track and the track shakes; after pauseFor it
   * resumes where it stopped. Tickets are a fixed pool of recycled <button> nodes (about
   * track width / pitch + 3), so the DOM never grows. Observers run only while running.
   *
   * Markup: a .dp-conveyor with .dp-conveyor__slot, the track (this element) and a meter.
   * DP sets data-paused on the .dp-conveyor during the jam.
   * @param {HTMLElement} trackEl The .dp-conveyor__track.
   * @param {Object} opts
   * @param {number} opts.total Messages on this channel (e.g. 1102).
   * @param {number} [opts.ratePerSec=100] Messages per second (S1).
   * @param {number|null} [opts.pauseAt] Seconds after start when a 429 pauses the channel; omit for no jam.
   * @param {number} [opts.pauseFor=1] Seconds the channel waits (Retry-After).
   * @param {Array<number|{seq:number,label:string}>} [opts.retryTickets] Ticket numbers drawn as retries
   *   (alarm tint), optionally with their label (default "503 ↻ retry").
   * @param {function(number, {t:number, paused:boolean, total:number})} [opts.onTick] Called whenever the sent count changes.
   * @param {function(string, Object)} [opts.onEvent] 'start' | 'pause' | 'resume' | 'done', with {t, sent}.
   * @param {number} [opts.perTicket=ratePerSec/8] Messages per drawn ticket (8 tickets a second at 100/s).
   * @param {number} [opts.pitch=92] Pixels between tickets.
   * @param {number} [opts.speed=1] Playback rate (1 = real time).
   * @param {string} [opts.channel] 'sms' | 'email' (default data-channel on .dp-conveyor, else 'sms').
   * @param {('final'|'empty')} [opts.initial='final'] What the track shows before run(): the finished run, or nothing.
   * @param {string} [opts.jamText] Default "PAUSED · Retry-After <pauseFor>s".
   * @param {string} [opts.resumeText='RESUMED']
   * @returns {{run:function():Promise<boolean>, stop:function(), finish:function(), onTicketClick:function(function(Object, Event)), destroy:function(), state:function():string, sent:function():number}}
   *   onTicketClick handlers get {seq, index, id, channel, retry, held, el}. Under reduced motion run() finishes at once.
   */
  DP.conveyor = function (trackEl, opts) {
    var track = trackEl;
    opts = opts || {};
    var total = Math.max(0, Math.floor(+opts.total || 0));
    var rate = +opts.ratePerSec > 0 ? +opts.ratePerSec : 100;
    var per = +opts.perTicket > 0 ? +opts.perTicket : rate / 8;
    var pitch = +opts.pitch > 0 ? +opts.pitch : 92;
    var speed = +opts.speed > 0 ? +opts.speed : 1;
    var pauseAt = opts.pauseAt == null ? null : Math.max(0, +opts.pauseAt);
    var pauseFor = opts.pauseFor == null ? 1 : Math.max(0, +opts.pauseFor);
    var box = track.closest('.dp-conveyor') || track;
    var channel = opts.channel || box.getAttribute('data-channel') || 'sms';
    var onTick = fn(opts.onTick), onEvent = fn(opts.onEvent);
    var jamText = opts.jamText || ('PAUSED · Retry-After ' + pauseFor + 's');
    var resumeText = opts.resumeText || 'RESUMED';
    var retries = {};
    (opts.retryTickets || []).forEach(function (r) {
      if (typeof r === 'number') retries[r] = '503 ↻ retry';
      else if (r && r.seq != null) retries[r.seq] = r.label || '503 ↻ retry';
    });
    var maxSeq = Math.ceil(total / per);
    var sendSecs = total / rate;
    var hasJam = pauseAt != null && pauseFor > 0 && pauseAt < sendSecs;
    var duration = sendSecs + (hasJam ? pauseFor : 0);
    function active(t) { return !hasJam || t < pauseAt ? t : t < pauseAt + pauseFor ? pauseAt : t - pauseFor; }
    function sentAt(t) { return Math.min(total, rate * Math.max(0, active(t))); }
    function pausedAt(t) { return hasJam && t >= pauseAt && t < pauseAt + pauseFor; }
    function position(sentF) { var b = sentF / per, f = Math.floor(b), u = (b - f) / 0.55; return f + (u >= 1 ? 1 : ease.quad(u)); }

    track.classList.add('dp-conveyor__track');
    var old = track.querySelector('.dp-conveyor__belt');
    if (old) old.remove();
    var belt = mk('div', 'dp-conveyor__belt');
    belt.setAttribute('aria-hidden', 'true');
    track.appendChild(belt);
    if (!track.querySelector('.dp-conveyor__gate')) {
      var gate = mk('span', 'dp-conveyor__gate');
      gate.setAttribute('aria-hidden', 'true');
      gate.appendChild(mk('span', null, DP.format(rate) + '/s'));
      track.appendChild(gate);
    }
    var jam = track.querySelector('.dp-conveyor__jam');
    if (!jam) { jam = mk('p', 'dp-conveyor__jam'); jam.setAttribute('role', 'status'); track.appendChild(jam); }
    jam.hidden = true;

    var pool = [], width = 0, handlers = [];
    var state = 'idle', raf = 0, t0 = null, t = 0, lastSent = -1, lastPaused = false, visible = true;
    var io = null, ro = null, resolveRun = null;

    function measure() { width = track.clientWidth || width || 600; }
    function ensurePool() {
      var need = Math.min(64, Math.ceil(width / pitch) + 3);
      while (pool.length < need) {
        var b = mk('button', 'dp-ticket dp-ticket--' + channel);
        b.type = 'button';
        b.tabIndex = handlers.length ? 0 : -1;
        b.appendChild(mk('b')); b.appendChild(mk('i'));
        b.style.visibility = 'hidden';
        b._seq = -1;
        belt.appendChild(b);
        pool.push(b);
      }
    }
    function label(node, s, held) {
      var idx = Math.min(total, Math.max(1, Math.round(s * per)));
      var id = '#' + pad(idx, 4);
      node._seq = s; node._held = held; node._index = idx;
      node.firstChild.textContent = id;
      node.lastChild.textContent = held ? '429 · hold' : (retries[s] || channel);
      node.className = 'dp-ticket dp-ticket--' + channel + (retries[s] ? ' dp-ticket--retry' : '') + (held ? ' dp-ticket--held' : '');
      node.setAttribute('aria-label', 'Message ' + id + ', ' + channel + (retries[s] ? ', retried' : '') + (handlers.length ? '. Open in the inspector' : ''));
    }
    function paint(P, paused) {
      ensurePool();
      var N = pool.length, top = Math.floor(P), k;
      for (k = 0; k < N; k++) pool[k]._keep = false;
      for (var j = -1; j < N - 1; j++) {
        var s = top - j;
        if (s < 1 || s > maxSeq) continue;
        var x = (P - s) * pitch;
        if (x > width || x <= -pitch) continue;
        var node = pool[((s % N) + N) % N];
        var held = paused && j === -1;
        node._keep = true;
        if (node._seq !== s || node._held !== held) label(node, s, held);
        node.style.transform = 'translate3d(' + x.toFixed(1) + 'px,0,0)';
        if (node.style.visibility) node.style.visibility = '';
      }
      for (k = 0; k < N; k++) if (!pool[k]._keep && pool[k].style.visibility !== 'hidden') pool[k].style.visibility = 'hidden';
    }
    function render(time, final) {
      var sentF = final ? total : sentAt(time);
      var paused = !final && pausedAt(time);
      if (visible) paint(final ? maxSeq : position(sentF), paused);
      var sent = final ? total : Math.floor(sentF);
      if (sent !== lastSent) { lastSent = sent; onTick(sent, { t: time, paused: paused, total: total }); }
      if (paused !== lastPaused) {
        lastPaused = paused;
        if (paused) {
          box.setAttribute('data-paused', '');
          jam.textContent = jamText;
          jam.classList.remove('is-resumed');
          jam.hidden = false;
          accent(jam, [{ scale: '1.7', rotate: '-9deg' }, { scale: '1', rotate: '0deg' }], { duration: 160, easing: 'cubic-bezier(.34, 1.56, .64, 1)' });
          accent(track, [{ translate: '0 0' }, { translate: '5px 0' }, { translate: '-4px 0' }, { translate: '2px 0' }, { translate: '0 0' }], { duration: 200, easing: 'steps(4, end)' });
          onEvent('pause', { t: time, sent: sent });
        } else {
          box.removeAttribute('data-paused');
          if (!final) onEvent('resume', { t: time, sent: sent });
        }
      }
      if (!paused) {
        var resumed = !final && hasJam && time >= pauseAt + pauseFor && time < pauseAt + pauseFor + 0.7;
        if (resumed) {
          if (jam.hidden || !jam.classList.contains('is-resumed')) { jam.textContent = resumeText; jam.classList.add('is-resumed'); jam.hidden = false; }
        } else if (!jam.hidden) jam.hidden = true;
      }
    }
    function connect() {
      if (root.IntersectionObserver && !io) {
        io = new root.IntersectionObserver(function (entries) { visible = entries[entries.length - 1].isIntersecting; });
        io.observe(track);
      }
      if (root.ResizeObserver && !ro) {
        ro = new root.ResizeObserver(function () { measure(); });
        ro.observe(track);
      }
    }
    function disconnect() {
      if (io) { io.disconnect(); io = null; }
      if (ro) { ro.disconnect(); ro = null; }
      visible = true;
    }
    function settle(ok) { if (resolveRun) { var r = resolveRun; resolveRun = null; r(ok); } }
    function loop(ts) {
      raf = 0;
      if (state !== 'running') return;
      if (t0 === null) t0 = ts;
      t = (ts - t0) / 1000 * speed;
      if (t >= duration) { complete(); return; }
      render(t, false);
      raf = frame(loop);
    }
    function complete() {
      if (raf) { cancelFrame(raf); raf = 0; }
      var wasRunning = state === 'running';
      state = 'done';
      disconnect();
      measure();
      render(duration, true);
      if (wasRunning) onEvent('done', { t: duration, sent: total });
      settle(true);
    }
    function onClick(e) {
      var b = e.target && e.target.closest ? e.target.closest('.dp-ticket') : null;
      if (!b || !belt.contains(b) || !(b._seq > 0)) return;
      var info = { seq: b._seq, index: b._index, id: '#' + pad(b._index, 4), channel: channel, retry: !!retries[b._seq], held: !!b._held, el: b };
      handlers.forEach(function (h) { h(info, e); });
    }
    belt.addEventListener('click', onClick);

    var ctl = {
      /** Start from zero in real time. Resolves true when all are sent, false if stopped. */
      run: function () {
        ctl.stop();
        if (DP.reduced()) { state = 'running'; complete(); return Promise.resolve(true); }
        state = 'running'; t = 0; t0 = null; lastSent = -1; lastPaused = false;
        box.removeAttribute('data-paused'); jam.hidden = true;
        measure(); connect();
        render(0, false);
        onEvent('start', { t: 0, sent: 0 });
        return new Promise(function (resolve) { resolveRun = resolve; raf = frame(loop); });
      },
      /** Halt where it is; disconnects observers; the pending run() resolves false. */
      stop: function () {
        if (raf) { cancelFrame(raf); raf = 0; }
        if (state === 'running') state = 'stopped';
        disconnect();
        settle(false);
        return ctl;
      },
      /** Jump to the end state (all sent) and fire onTick(total) and 'done' if it was running. */
      finish: function () { complete(); return ctl; },
      /** Make tickets clickable (focusable buttons) and call fn(info, event) on click. */
      onTicketClick: function (handler) {
        if (typeof handler === 'function') handlers.push(handler);
        belt.removeAttribute('aria-hidden');
        belt.setAttribute('role', 'group');
        belt.setAttribute('aria-label', channel + ' sends, newest on the left');
        pool.forEach(function (b) { b.tabIndex = 0; if (b._seq > 0) label(b, b._seq, b._held); });
        return ctl;
      },
      /** Stop and remove the belt and listeners. */
      destroy: function () {
        ctl.stop();
        belt.removeEventListener('click', onClick);
        belt.remove();
        pool = []; handlers = [];
        state = 'destroyed';
      },
      state: function () { return state; },
      sent: function () { return Math.max(0, lastSent); }
    };

    measure();
    if (opts.initial === 'empty') render(0, false);
    else render(duration, true);
    return ctl;
  };

  /* ---------- Audience constellation ---------- */

  function mulberry(seed) {
    return function () {
      seed = (seed + 0x6D2B79F5) | 0;
      var t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
      t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }
  // Point sprites. The ink edge lifts Signal orange above 3:1 on the daylight ground.
  function sprite(fill, edge, ring) {
    var c = doc.createElement('canvas');
    c.width = c.height = 64;
    var g = c.getContext('2d');
    // Ringed (both channels): core 16, white gap to 20.5, cobalt ring to 26, so the ring adds weight, not size.
    var r = ring ? 16 : 26;
    if (ring) {
      g.beginPath(); g.arc(32, 32, 26, 0, Math.PI * 2); g.fillStyle = ring; g.fill();
      g.beginPath(); g.arc(32, 32, 20.5, 0, Math.PI * 2); g.fillStyle = '#FFFFFF'; g.fill();
    }
    g.beginPath(); g.arc(32, 32, r, 0, Math.PI * 2); g.fillStyle = fill; g.fill();
    g.lineWidth = ring ? 3 : 4; g.strokeStyle = edge; g.stroke();
    var hl = g.createRadialGradient(27, 25, 0, 27, 25, r);
    hl.addColorStop(0, 'rgba(255,255,255,.38)'); hl.addColorStop(1, 'rgba(255,255,255,0)');
    g.beginPath(); g.arc(32, 32, r, 0, Math.PI * 2); g.fillStyle = hl; g.fill();
    return c;
  }
  var CHANNELS = ['none', 'sms', 'email', 'both', 'none'];

  /**
   * The audience constellation: every customer is a point on a daylight plane (a tilted disc
   * that sways slowly, with haze over the far rows). Lit points rise off the plane and take
   * their channel colour: SMS orange, email cobalt, both = orange with a cobalt ring, lit
   * without consent = slate. The lit set is spatially clustered around a focus, so widening a
   * rule visibly spreads the audience across the plane. setLit() re-filters with a smooth
   * ripple outward from the focus. A customer's channel is stable across re-counts.
   * DPR is capped at 2; drawing pauses off-screen and in hidden tabs; under reduced motion it
   * draws static frames only. The canvas is decorative: keep it aria-hidden and show the
   * count, legend and sample table as text.
   * @param {HTMLCanvasElement} canvas Sized by CSS (e.g. .dp-constellation__canvas).
   * @param {Object} [opts]
   * @param {number} [opts.total=5000] Customers (points).
   * @param {number} [opts.lit=1284] Initial lit count (drawn without transition).
   * @param {number} [opts.sms=1102] Initial SMS-consented count among lit.
   * @param {number} [opts.email=968] Initial email-consented count among lit.
   * @param {number} [opts.samples=5] Size of the sample list; callbacks get sample = id % samples.
   * @param {number} [opts.seed=20261125] Layout seed (same seed, same picture).
   * @param {boolean} [opts.drift=true] Slow sway of the plane (off under reduced motion).
   * @param {number[]} [opts.focus=[.18,.34]] Audience centre on the unit disc [x, z]; positive z is toward the viewer.
   * @param {function(Object|null)} [opts.onHover] Gets {id, sample, channel, x, y} (x/y in CSS px within the canvas) or null.
   * @param {function(Object)} [opts.onClick] Same object, on click of a lit point.
   * @returns {{setLit:function(number, {sms:number, email:number}=, {instant:boolean}=), onHover:function(function), onClick:function(function), highlight:function(?number), stats:function():Object, redraw:function(), destroy:function()}}
   */
  DP.constellation = function (canvas, opts) {
    opts = opts || {};
    var N = Math.max(1, Math.floor(+opts.total || 5000));
    var samples = Math.max(1, Math.floor(+opts.samples || 5));
    var focus = opts.focus || [0.18, 0.34];
    var drift = opts.drift !== false;
    var rnd = mulberry(+opts.seed || 20261125);
    var ctx = canvas.getContext('2d');
    var X = new Float32Array(N), Z = new Float32Array(N), U = new Float32Array(N), DIST = new Float32Array(N), key = new Float32Array(N);
    var i;
    for (i = 0; i < N; i++) {
      var a = i * 2.39996323 + (rnd() - 0.5) * 0.35, r = Math.sqrt((i + 0.5) / N) * (0.96 + rnd() * 0.06);
      X[i] = Math.cos(a) * r; Z[i] = Math.sin(a) * r;
      var dx = X[i] - focus[0], dz = Z[i] - focus[1];
      DIST[i] = Math.sqrt(dx * dx + dz * dz);
      key[i] = DIST[i] * 0.7 + rnd() * 0.62;
      U[i] = rnd();
    }
    var order = [];
    for (i = 0; i < N; i++) order.push(i);
    order.sort(function (p, q) { return key[p] - key[q]; });

    var A0 = new Float32Array(N), A1 = new Float32Array(N), C0 = new Uint8Array(N), C1 = new Uint8Array(N), DL = new Float32Array(N);
    var GX = new Float32Array(N), GY = new Float32Array(N), KN = new Float32Array(N), PX = new Float32Array(N), PY = new Float32Array(N), LIT = new Float32Array(N);
    var DUR = 0.8, tStart = 0, animating = false, maxDelay = 0;
    var stats = {};
    var W = 0, H = 0, G = {}, sprites = null;
    var raf = 0, visible = true, destroyed = false, hover = -1, hoverFns = [], clickFns = [];
    var spin = 0, lastTs = null, angle0 = opts.angle != null ? +opts.angle : -0.5;
    if (opts.onHover) hoverFns.push(opts.onHover);
    if (opts.onClick) clickFns.push(opts.onClick);

    function progress(id, tn) {
      if (!animating) return 1;
      var v = (tn - tStart) / 1000 - DL[id];
      return v <= 0 ? 0 : v >= DUR ? 1 : ease.inOut(v / DUR);
    }
    function assign(count, split, instant) {
      count = clamp(Math.round(+count || 0), 0, N);
      split = split || {};
      var ratioS = stats.lit ? stats.sms / stats.lit : 1102 / 1284, ratioE = stats.lit ? stats.email / stats.lit : 968 / 1284;
      var sms = clamp(Math.round(split.sms != null ? +split.sms : count * ratioS), 0, count);
      var email = clamp(Math.round(split.email != null ? +split.email : count * ratioE), 0, count);
      var both = Math.max(0, sms + email - count), smsOnly = sms - both, emailOnly = email - both;
      stats = { lit: count, sms: sms, email: email, both: both, smsOnly: smsOnly, emailOnly: emailOnly, none: count - both - smsOnly - emailOnly, total: N };
      // Channel follows the customer: within the lit set, order by a fixed per-customer key.
      var lit = order.slice(0, count).sort(function (p, q) { return U[p] - U[q]; });
      var tA = new Float32Array(N), tC = new Uint8Array(N);
      lit.forEach(function (id, k) {
        tA[id] = 1;
        tC[id] = k < both ? 3 : k < both + smsOnly ? 1 : k < both + smsOnly + emailOnly ? 2 : 4;
      });
      var tn = now();
      maxDelay = 0;
      for (var id = 0; id < N; id++) {
        if (instant) { A0[id] = A1[id] = tA[id]; C0[id] = C1[id] = tC[id]; continue; }
        var e = progress(id, tn);
        A0[id] = A0[id] + (A1[id] - A0[id]) * e;
        C0[id] = e < 0.5 ? C0[id] : C1[id];
        A1[id] = tA[id]; C1[id] = tC[id];
        DL[id] = DIST[id] * 0.45 + U[id] * 0.08;
        if (DL[id] > maxDelay) maxDelay = DL[id];
      }
      animating = !instant;
      tStart = tn;
    }
    function resize() {
      var w = canvas.clientWidth, h = canvas.clientHeight;
      if (!w || !h) return false;
      var dpr = Math.min(2, root.devicePixelRatio || 1);
      W = w; H = h;
      canvas.width = Math.round(w * dpr); canvas.height = Math.round(h * dpr);
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      var top = H * 0.17, bottom = H * 0.84, dn = 1.75, df = 3.75;
      G.D0 = 2.75;
      G.K = (bottom - top) / (1 / dn - 1 / df);
      G.HY = top - G.K / df;
      G.SX = Math.min(W * 0.4, (bottom - top) * 1.9);
      G.cx = W / 2;
      G.lift = Math.max(6, H * 0.036);
      G.small = W < 520 ? 0.82 : 1;
      G.top = top;
      if (!sprites) sprites = [null, sprite('#F25A1D', '#B43C08'), sprite('#2A5BD7', '#2148B8'), sprite('#F25A1D', '#B43C08', '#2A5BD7'), sprite('#46606A', '#0F2530')];
      return true;
    }
    function rim(c, s, radius) {
      ctx.beginPath();
      for (var k = 0; k <= 72; k++) {
        var th = k / 72 * Math.PI * 2, x = Math.cos(th) * radius, z = Math.sin(th) * radius;
        var xr = x * c - z * s, zr = x * s + z * c, d = G.D0 - zr, kk = G.D0 / d;
        var px = G.cx + xr * G.SX * kk, py = G.HY + G.K / d;
        if (k) ctx.lineTo(px, py); else ctx.moveTo(px, py);
      }
    }
    function litR(id) { return (1.9 + 1.5 * KN[id]) * G.small; }
    function dot(img, x, y, rr, alpha, ringed) {
      if (alpha <= 0.01 || !img) return;
      // Singles: radius rr. Ringed: core 0.8 rr, ring out to 1.3 rr.
      var size = ringed ? rr * 3.2 : rr * 64 / 26;
      ctx.globalAlpha = alpha > 1 ? 1 : alpha;
      ctx.drawImage(img, x - size / 2, y - size / 2, size, size);
    }
    function draw(tn) {
      if (!W || !H) return;
      // A slow sway rather than a full turn, so the audience stays in the foreground.
      var th = angle0 + Math.sin(spin * 0.16) * 0.32, c = Math.cos(th), s = Math.sin(th);
      ctx.globalAlpha = 1;
      ctx.clearRect(0, 0, W, H);
      // The plane: a faint rim and one inner ring, so the points read as standing on a surface.
      ctx.lineWidth = 1;
      ctx.strokeStyle = 'rgba(15,37,48,.12)';
      rim(c, s, 1.05); ctx.fillStyle = 'rgba(255,255,255,.35)'; ctx.fill(); ctx.stroke();
      ctx.strokeStyle = 'rgba(15,37,48,.06)';
      rim(c, s, 0.55); ctx.stroke();
      var paths = [new Path2D(), new Path2D(), new Path2D()];
      for (var id = 0; id < N; id++) {
        var xr = X[id] * c - Z[id] * s, zr = X[id] * s + Z[id] * c, d = G.D0 - zr, k = G.D0 / d;
        var kn = (k - 0.733) / 0.838;
        GX[id] = G.cx + xr * G.SX * k; GY[id] = G.HY + G.K / d; KN[id] = kn;
        var gs = (0.9 + 0.9 * kn) * G.small;
        paths[kn < 0.33 ? 0 : kn < 0.66 ? 1 : 2].rect(GX[id] - gs / 2, GY[id] - gs / 2, gs, gs);
      }
      ctx.fillStyle = '#3E5A66';
      var al = [0.16, 0.27, 0.4];
      for (var q = 0; q < 3; q++) { ctx.globalAlpha = al[q]; ctx.fill(paths[q]); }
      // Aerial perspective: mist over the far rows, drawn under the lit points so they stay crisp.
      ctx.globalAlpha = 1;
      var mist = ctx.createLinearGradient(0, G.top - H * 0.08, 0, G.top + H * 0.2);
      mist.addColorStop(0, 'rgba(236,243,246,.9)'); mist.addColorStop(1, 'rgba(236,243,246,0)');
      ctx.fillStyle = mist;
      ctx.fillRect(0, 0, W, G.top + H * 0.2);
      var still = true;
      for (id = 0; id < N; id++) {
        if (A0[id] === 0 && A1[id] === 0) { LIT[id] = 0; continue; }
        var e = progress(id, tn);
        if (e < 1) still = false;
        var lit = A0[id] + (A1[id] - A0[id]) * e;
        var kk = 0.733 + KN[id] * 0.838;
        var x = GX[id], y = GY[id] - lit * G.lift * kk;
        var rr = litR(id), depth = 0.72 + 0.28 * KN[id];
        if (C0[id] === C1[id] || e >= 1 || e <= 0) {
          var cc = e >= 0.5 ? C1[id] : C0[id], aa = e >= 0.5 ? A1[id] : A0[id];
          if (C0[id] === C1[id]) aa = lit;
          dot(sprites[cc], x, y, rr, aa * depth, cc === 3);
        } else {
          dot(sprites[C0[id]], x, y, rr, A0[id] * (1 - e) * depth, C0[id] === 3);
          dot(sprites[C1[id]], x, y, rr, A1[id] * e * depth, C1[id] === 3);
        }
        PX[id] = x; PY[id] = y; LIT[id] = lit;
      }
      if (animating && still && (tn - tStart) / 1000 > maxDelay + DUR) animating = false;
      if (hover >= 0 && LIT[hover] > 0.5) {
        ctx.globalAlpha = 1;
        ctx.lineWidth = 1.5;
        ctx.strokeStyle = '#0F2530';
        ctx.beginPath();
        ctx.arc(PX[hover], PY[hover], litR(hover) * 1.3 + 4, 0, Math.PI * 2);
        ctx.stroke();
        ctx.globalAlpha = 0.35;
        ctx.beginPath(); ctx.moveTo(PX[hover], PY[hover] + 6); ctx.lineTo(GX[hover], GY[hover]); ctx.stroke();
      }
      ctx.globalAlpha = 1;
    }
    function spinning() { return drift && !DP.reduced(); }
    function wantsLoop() { return !destroyed && visible && !(doc && doc.hidden) && (animating || spinning()); }
    function tick(ts) {
      raf = 0;
      if (destroyed) return;
      if (spinning() && lastTs !== null) spin += Math.min(0.05, (ts - lastTs) / 1000);
      lastTs = ts;
      draw(now());
      if (wantsLoop()) raf = frame(tick);
      else lastTs = null;
    }
    function kick() { if (!raf && !destroyed && W) raf = frame(tick); }

    function infoFor(id) {
      return id < 0 ? null : { id: id, sample: id % samples, channel: CHANNELS[C1[id]] || 'none', x: PX[id], y: PY[id] };
    }
    function pick(ev) {
      var rect = canvas.getBoundingClientRect();
      if (!rect.width) return -1;
      var x = (ev.clientX - rect.left) * (W / rect.width), y = (ev.clientY - rect.top) * (H / rect.height);
      var best = -1, bd = 196;
      for (var id = 0; id < N; id++) {
        if (LIT[id] < 0.5) continue;
        var ddx = PX[id] - x, ddy = PY[id] - y, d2 = ddx * ddx + ddy * ddy;
        if (d2 < bd) { bd = d2; best = id; }
      }
      return best;
    }
    function setHover(id) {
      if (id === hover) return;
      hover = id;
      var info = infoFor(id);
      hoverFns.forEach(function (h) { h(info); });
      kick();
    }
    function onMove(ev) { setHover(pick(ev)); }
    function onLeave() { setHover(-1); }
    function onClick(ev) { var id = pick(ev); if (id < 0) return; var info = infoFor(id); clickFns.forEach(function (h) { h(info); }); }
    function onVis() { if (doc.hidden) { if (raf) { cancelFrame(raf); raf = 0; } lastTs = null; } else kick(); }
    canvas.addEventListener('pointermove', onMove);
    canvas.addEventListener('pointerleave', onLeave);
    canvas.addEventListener('click', onClick);
    if (doc) doc.addEventListener('visibilitychange', onVis);
    var io = null, ro = null, mq = null;
    if (root.IntersectionObserver) {
      io = new root.IntersectionObserver(function (entries) {
        visible = entries[entries.length - 1].isIntersecting;
        if (visible) kick(); else if (raf) { cancelFrame(raf); raf = 0; lastTs = null; }
      });
      io.observe(canvas);
    }
    if (root.ResizeObserver) {
      ro = new root.ResizeObserver(function () { if (resize()) { draw(now()); kick(); } });
      ro.observe(canvas);
    } else if (root.addEventListener) root.addEventListener('resize', onResize);
    function onResize() { if (resize()) { draw(now()); kick(); } }
    try {
      mq = root.matchMedia ? root.matchMedia('(prefers-reduced-motion: reduce)') : null;
      if (mq && mq.addEventListener) mq.addEventListener('change', kick);
    } catch (e) { mq = null; }

    assign(opts.lit != null ? opts.lit : 1284, { sms: opts.sms != null ? opts.sms : 1102, email: opts.email != null ? opts.email : 968 }, true);
    if (resize()) draw(now());
    kick();

    var api = {
      /** Re-filter: count lit, with the channel split. Smooth ripple from the focus; instant under reduced motion. */
      setLit: function (count, split, o) {
        assign(count, split, DP.reduced() || (o && o.instant));
        if (DP.reduced() || (o && o.instant)) draw(now());
        kick();
        return api;
      },
      onHover: function (h) { if (typeof h === 'function') hoverFns.push(h); return api; },
      onClick: function (h) { if (typeof h === 'function') clickFns.push(h); return api; },
      /** Ring one customer by id (e.g. when a sample-table row is hovered); null clears. */
      highlight: function (id) { hover = id == null ? -1 : clamp(id | 0, -1, N - 1); kick(); return api; },
      /** {lit, sms, email, both, smsOnly, emailOnly, none, total} as last set. */
      stats: function () { var o = {}; for (var k in stats) o[k] = stats[k]; return o; },
      /** Re-measure and redraw (call after toggling reduced motion or un-hiding the canvas). */
      redraw: function () { if (resize()) draw(now()); kick(); return api; },
      /** Stop drawing and remove every listener and observer. */
      destroy: function () {
        destroyed = true;
        if (raf) { cancelFrame(raf); raf = 0; }
        if (io) io.disconnect();
        if (ro) ro.disconnect(); else if (root.removeEventListener) root.removeEventListener('resize', onResize);
        if (mq && mq.removeEventListener) mq.removeEventListener('change', kick);
        canvas.removeEventListener('pointermove', onMove);
        canvas.removeEventListener('pointerleave', onLeave);
        canvas.removeEventListener('click', onClick);
        if (doc) doc.removeEventListener('visibilitychange', onVis);
      }
    };
    return api;
  };

  /* ---------- SMS counter ---------- */

  // GSM 03.38 default alphabet (127 characters; ESC excluded) and the extension table.
  // Note: Ç is in the basic table, ç is not; ğ Ğ ı İ ş Ş are not GSM at all.
  var GSM_BASIC = '@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !"#¤%&\'()*+,-./0123456789:;<=>?' +
    '¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà';
  var GSM_EXT = '\f^{}\\[~]|€';
  var BASIC = {}, EXT = {};
  Array.from(GSM_BASIC).forEach(function (c) { BASIC[c] = true; });
  Array.from(GSM_EXT).forEach(function (c) { EXT[c] = true; });

  /**
   * Real SMS analysis of the text as it will be sent (render variables first).
   * Characters are code points after NFC. GSM-7 when every character is in the GSM 03.38 basic
   * table or its extension table (extension characters cost 2 septets); otherwise UCS-2, counted
   * in UTF-16 code units. One part holds 160 septets (GSM-7) or 70 units (UCS-2); a multipart
   * message holds 153 or 67 per part, and an escape pair or surrogate pair is never split.
   * Empty text has 0 parts.
   * @param {string} text
   * @returns {{chars:number, encoding:('GSM-7'|'UCS-2'), units:number, parts:number, nonGsm:string[], ext:string[], single:number, perPart:number}}
   *   nonGsm: the distinct characters that forced UCS-2, in order of first use. ext: extension characters used.
   */
  DP.counterGSM = function (text) {
    var s = nfc(text);
    var cps = Array.from(s);
    var nonGsm = [], ext = [], seenN = {}, seenE = {}, septets = 0;
    cps.forEach(function (c) {
      if (BASIC[c]) septets += 1;
      else if (EXT[c]) { septets += 2; if (!seenE[c]) { seenE[c] = true; ext.push(c); } }
      else if (!seenN[c]) { seenN[c] = true; nonGsm.push(c); }
    });
    var gsm = nonGsm.length === 0;
    var units = gsm ? septets : s.length;
    var single = gsm ? 160 : 70, perPart = gsm ? 153 : 67;
    var parts = 0;
    if (units > 0 && units <= single) parts = 1;
    else if (units > single) {
      parts = 1;
      var used = 0;
      cps.forEach(function (c) {
        var w = gsm ? (EXT[c] ? 2 : 1) : c.length;
        if (used + w > perPart) { parts++; used = 0; }
        used += w;
      });
    }
    return { chars: cps.length, encoding: gsm ? 'GSM-7' : 'UCS-2', units: units, parts: parts, nonGsm: nonGsm, ext: ext, single: single, perPart: perPart };
  };

  /* ---------- Helpers: tabs, drawer, toast, upgrade ---------- */

  /**
   * Wires an ARIA tablist: click and arrow keys (Left/Right/Home/End) select a tab, set
   * aria-selected and roving tabindex, and show the panel named by aria-controls (others get
   * hidden). Fires a 'dp:tabchange' CustomEvent on the tablist with {index, tab}.
   * Tablists with data-dp-tabs are wired at load.
   * @param {HTMLElement} tablist Element with role="tablist" holding role="tab" buttons.
   * @returns {{select:function(number)}}
   */
  DP.tabs = function (tablist) {
    if (!tablist) return { select: noop };
    if (tablist._dpTabs) return tablist._dpTabs;
    var tabs = Array.prototype.slice.call(tablist.querySelectorAll('[role="tab"]'));
    function panel(tab) { var id = tab.getAttribute('aria-controls'); return id && doc ? doc.getElementById(id) : null; }
    function select(i, focus) {
      i = clamp(i, 0, tabs.length - 1);
      tabs.forEach(function (tab, k) {
        var on = k === i;
        tab.setAttribute('aria-selected', on ? 'true' : 'false');
        tab.tabIndex = on ? 0 : -1;
        var p = panel(tab);
        if (p) p.hidden = !on;
      });
      if (focus) tabs[i].focus();
      if (root.CustomEvent) tablist.dispatchEvent(new root.CustomEvent('dp:tabchange', { detail: { index: i, tab: tabs[i] } }));
    }
    tabs.forEach(function (tab, k) {
      tab.addEventListener('click', function () { select(k, false); });
      tab.addEventListener('keydown', function (e) {
        var to = e.key === 'ArrowRight' ? k + 1 : e.key === 'ArrowLeft' ? k - 1 : e.key === 'Home' ? 0 : e.key === 'End' ? tabs.length - 1 : null;
        if (to === null) return;
        e.preventDefault();
        select((to + tabs.length) % tabs.length, true);
      });
    });
    var start = 0;
    tabs.forEach(function (tab, k) { if (tab.getAttribute('aria-selected') === 'true') start = k; });
    if (tabs.length) select(start, false);
    tablist._dpTabs = { select: function (i) { select(i, false); } };
    return tablist._dpTabs;
  };

  /**
   * Drawer controller for a <dialog class="dp-drawer">. open() uses showModal (focus trap, Esc,
   * inert page) and slides in smoothly; close() slides out, then closes and returns focus to
   * whatever opened it. Backdrop clicks and any [data-dp-close] inside close it.
   * @param {HTMLDialogElement} dialog
   * @returns {{open:function(), close:function(), el:HTMLDialogElement}}
   */
  DP.drawer = function (dialog) {
    if (!dialog) return { open: noop, close: noop, el: null };
    if (dialog._dpDrawer) return dialog._dpDrawer;
    var opener = null, timer = 0;
    function open() {
      if (dialog.open) return;
      opener = doc.activeElement;
      clearTimeout(timer);
      if (typeof dialog.showModal === 'function') dialog.showModal(); else dialog.setAttribute('open', '');
      frame(function () { frame(function () { dialog.classList.add('is-open'); }); });
    }
    function finishClose() {
      clearTimeout(timer);
      if (!dialog.open) return;
      if (typeof dialog.close === 'function') dialog.close(); else { dialog.removeAttribute('open'); restore(); }
    }
    function restore() { if (opener && opener.focus && doc.contains(opener)) opener.focus(); opener = null; }
    function close() {
      if (!dialog.open) return;
      dialog.classList.remove('is-open');
      // Let the slide-out finish; the timer is cleared on reopen or when the close lands.
      timer = setTimeout(finishClose, DP.reduced() ? 0 : 240);
    }
    dialog.addEventListener('click', function (e) {
      if (e.target.closest && e.target.closest('[data-dp-close]')) { close(); return; }
      if (e.target !== dialog) return;
      var r = dialog.getBoundingClientRect();
      if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) close();
    });
    dialog.addEventListener('cancel', function (e) { e.preventDefault(); close(); });
    dialog.addEventListener('close', function () { clearTimeout(timer); dialog.classList.remove('is-open'); restore(); });
    dialog._dpDrawer = { open: open, close: close, el: dialog };
    return dialog._dpDrawer;
  };

  /**
   * Shows a toast in a polite live region (bottom right; full width on phones).
   * @param {string} message
   * @param {Object} [opts]
   * @param {('info'|'warning'|'error'|'mock'|'ok')} [opts.tone='info']
   * @param {string} [opts.title] Bold lead-in.
   * @param {number} [opts.timeout=5000] Milliseconds; 0 keeps it until dismissed.
   * @returns {{el:HTMLElement, dismiss:function()}}
   */
  DP.toast = function (message, opts) {
    if (!doc) return { el: null, dismiss: noop };
    opts = opts || {};
    var tone = opts.tone || 'info';
    var region = doc.querySelector('.dp-toasts');
    if (!region) {
      region = mk('div', 'dp-toasts');
      region.setAttribute('role', 'status');
      region.setAttribute('aria-live', 'polite');
      doc.body.appendChild(region);
    }
    var icons = { info: 'info', warning: 'alert', error: 'alert', mock: 'spark', ok: 'check' };
    var el = mk('div', 'dp-toast dp-toast--' + tone);
    var ico = mk('i', 'dp-ico dp-ico--' + (icons[tone] || 'info')); ico.setAttribute('aria-hidden', 'true');
    var body = mk('div', 'dp-toast__text');
    if (opts.title) { body.appendChild(mk('b', null, opts.title)); body.appendChild(doc.createTextNode(' ')); }
    body.appendChild(doc.createTextNode(message));
    var x = mk('button', 'dp-btn dp-btn--ghost dp-btn--icon dp-btn--sm dp-toast__close');
    x.type = 'button'; x.setAttribute('aria-label', 'Dismiss');
    var xi = mk('i', 'dp-ico dp-ico--x dp-ico--sm'); xi.setAttribute('aria-hidden', 'true'); x.appendChild(xi);
    el.appendChild(ico); el.appendChild(body); el.appendChild(x);
    region.appendChild(el);
    var timeout = opts.timeout == null ? 5000 : +opts.timeout;
    var timer = timeout > 0 ? setTimeout(dismiss, timeout) : 0;
    var gone = false;
    function dismiss() {
      if (gone) return;
      gone = true;
      clearTimeout(timer);
      el.classList.add('is-leaving');
      setTimeout(function () { el.remove(); }, DP.reduced() ? 0 : 220);
    }
    x.addEventListener('click', dismiss);
    return { el: el, dismiss: dismiss };
  };

  /**
   * Upgrades declarative markup in a subtree; runs once on DOMContentLoaded for the document.
   * [data-dp-flap] -> split-flap tiles from its text (data-pad respected);
   * [data-dp-circle] -> ring drawn; [role=tablist][data-dp-tabs] -> DP.tabs.
   * Call it again for content you insert later.
   * @param {ParentNode} [scope=document]
   */
  DP.upgrade = function (scope) {
    scope = scope || doc;
    if (!scope || !scope.querySelectorAll) return;
    each(scope.querySelectorAll('[data-dp-flap]'), function (el) {
      if (el.querySelector('.dp-flap__cells')) return;
      var raw = (el.textContent || '').trim(), digits = raw.replace(/,/g, '');
      DP.flap(el, /^\d+$/.test(digits) ? +digits : raw, { cut: false });
    });
    each(scope.querySelectorAll('[data-dp-circle]'), function (el) { DP.circle(el, { instant: true }); });
    each(scope.querySelectorAll('[role="tablist"][data-dp-tabs]'), function (el) { DP.tabs(el); });
  };
  if (doc) {
    if (doc.readyState === 'loading') doc.addEventListener('DOMContentLoaded', function () { DP.upgrade(); });
    else DP.upgrade();
  }

  return DP;
}));
