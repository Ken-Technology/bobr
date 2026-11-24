// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Runs before the app, so the first paint has the right theme. ?theme=light|dark wins,
// then localStorage['bobr-theme'], then dark. The CSP allows no inline script, so this is a file.
(function () {
  var q = new URLSearchParams(location.search).get('theme');
  var s = null;
  try {
    s = localStorage.getItem('bobr-theme');
  } catch (e) {}
  var t = q === 'light' || q === 'dark' ? q : s === 'light' || s === 'dark' ? s : 'dark';
  document.documentElement.className = t;
})();
