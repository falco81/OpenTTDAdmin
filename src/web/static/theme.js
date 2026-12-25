'use strict';
// Dark is the default; the choice of the visitor is kept in this browser.
document.documentElement.dataset.theme = 'dark';
try { document.documentElement.dataset.theme = localStorage.getItem('theme') || 'dark'; } catch (e) { /* storage is optional */ }
