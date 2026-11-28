/* Composer · v2.js (UX2 mocks). Three behaviours, no dependencies:
 *  1. The "Technical details" switch: opens every "How we know" (details.v2-ev) and every
 *     .v2-techonly block, on every page, and remembers the choice (localStorage).
 *  2. Toggle groups: [data-v2-toggle] holds buttons with data-target="#id"; the pressed
 *     button's target shows, the others hide (language tabs, preview-as, send-now/schedule).
 *  3. Radios with data-v2-reveal="#id" show that element while checked.
 * Everything is readable with JS off: the switch then does nothing and details open by hand. */
(function () {
  'use strict';
  var KEY = 'composer.techDetails';
  var root = document.documentElement;

  function read() { try { return window.localStorage.getItem(KEY) === 'on'; } catch (e) { return false; } }
  function write(on) { try { window.localStorage.setItem(KEY, on ? 'on' : 'off'); } catch (e) { /* file:// or private mode */ } }

  function apply(on, fromUser) {
    root.classList.toggle('v2-tech-on', on);
    document.querySelectorAll('.v2-techswitch').forEach(function (b) {
      b.setAttribute('aria-pressed', on ? 'true' : 'false');
    });
    // Opening is global; closing only happens on a user switch-off, so a hand-opened card stays open on load.
    document.querySelectorAll('details.v2-ev').forEach(function (d) {
      if (on) d.open = true; else if (fromUser) d.open = false;
    });
  }

  function initSwitch() {
    // ?tech=1 / ?tech=0 sets the preference from a link (handy for sharing the reviewer's view).
    var m = /[?&]tech=([01])/.exec(window.location.search);
    if (m) write(m[1] === '1');
    apply(read() || (m !== null && m[1] === '1'), false);
    document.querySelectorAll('.v2-techswitch').forEach(function (b) {
      b.addEventListener('click', function () {
        var on = b.getAttribute('aria-pressed') !== 'true';
        write(on);
        apply(on, true);
      });
    });
  }

  function initToggles() {
    document.querySelectorAll('[data-v2-toggle]').forEach(function (group) {
      var buttons = Array.prototype.slice.call(group.querySelectorAll('button[data-target]'));
      function show(btn) {
        buttons.forEach(function (b) {
          var on = b === btn;
          b.setAttribute('aria-pressed', on ? 'true' : 'false');
          document.querySelectorAll(b.getAttribute('data-target')).forEach(function (t) { t.hidden = !on; });
        });
      }
      buttons.forEach(function (b) { b.addEventListener('click', function () { show(b); }); });
      var initial = buttons.filter(function (b) { return b.getAttribute('aria-pressed') === 'true'; })[0] || buttons[0];
      if (initial) show(initial);
    });
  }

  function initReveals() {
    var radios = Array.prototype.slice.call(document.querySelectorAll('input[type="radio"][data-v2-name]'));
    function sync() {
      radios.forEach(function (r) {
        var sel = r.getAttribute('data-v2-reveal');
        if (sel) document.querySelectorAll(sel).forEach(function (t) { t.hidden = !r.checked; });
        var label = r.getAttribute('data-v2-label');
        var target = r.getAttribute('data-v2-label-target');
        if (r.checked && label && target) document.querySelectorAll(target).forEach(function (t) { t.textContent = label; });
      });
    }
    radios.forEach(function (r) { r.addEventListener('change', sync); });
    sync();
  }

  function init() { initSwitch(); initToggles(); initReveals(); }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init); else init();
}());
