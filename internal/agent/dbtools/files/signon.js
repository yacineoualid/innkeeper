// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0023); changes here are overwritten.
//
// Hands the ticket after the URL's # to this page's own server, and takes
// it out of the address bar and the history first.
(function () {
  "use strict";
  var ticket = window.location.hash.slice(1);
  window.history.replaceState(null, "", window.location.pathname);
  if (!/^[A-Za-z0-9_-]{43}$/.test(ticket)) {
    document.getElementById("message").textContent = "Open this tool from Innkeeper's panel.";
    return;
  }
  var form = document.createElement("form");
  form.method = "post";
  form.action = window.location.pathname;
  var input = document.createElement("input");
  input.type = "hidden";
  input.name = "ticket";
  input.value = ticket;
  form.appendChild(input);
  document.body.appendChild(form);
  form.submit();
})();
