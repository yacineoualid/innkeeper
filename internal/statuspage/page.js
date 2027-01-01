// SPDX-License-Identifier: AGPL-3.0-only
(function () {
  "use strict";
  var root = document.documentElement;
  // How old the last word may be, and how often this looks.
  var most = 4 * 60 * 1000, often = 60 * 1000;
  // The last time that somebody wrote, since when nothing came of asking, and whether this is the first
  // look.
  var last = 0, unanswered = 0, first = true;

  function say(time, at) {
    time.textContent = at.toLocaleString(root.lang, { dateStyle: "medium", timeStyle: "short" });
  }
  function show(language) {
    root.lang = root.dataset.show = language;
    document.querySelectorAll("time[datetime]").forEach(function (t) {
      say(t, new Date(t.dateTime));
    });
    if (last) looked(last);
    document.querySelectorAll("nav a").forEach(function (a) {
      if (a.lang === language) a.setAttribute("aria-current", "true");
      else a.removeAttribute("aria-current");
    });
  }
  function wanted() {
    var all = [location.hash.slice(1)].concat(navigator.languages || []);
    for (var i = 0; i < all.length; i++) {
      var code = String(all[i]).toLowerCase().split("-")[0];
      if (code === "en" || code === "de") return code;
    }
    return root.dataset.show;
  }
  function silent(since) {
    var box = document.getElementById("silent"), time = document.getElementById("last");
    if (!since) {
      box.hidden = true;
      delete root.dataset.silent;
      return;
    }
    time.dateTime = new Date(since).toISOString();
    say(time, new Date(since));
    root.dataset.silent = "";
    box.hidden = false;
    note(since);
  }
  function looked(at) {
    var time = document.getElementById("lookedat");
    time.dateTime = new Date(at).toISOString();
    time.textContent = new Date(at).toLocaleTimeString(root.lang, { timeStyle: "short" });
    document.getElementById("looked").hidden = false;
  }
  // What whoever looks after the server says without it, in a file that they put beside this one. One from
  // before is about something else.
  function note(since) {
    fetch("note.txt", { cache: "no-store" })
      .then(function (r) {
        var at = Date.parse(r.headers.get("Last-Modified"));
        var is = r.ok && at >= since && !/html/.test(r.headers.get("Content-Type"));
        return (is ? r.text() : Promise.resolve("")).then(function (text) {
          text = text.trim().slice(0, 5000);
          document.getElementById("note").hidden = !text;
          if (!text) return;
          var time = document.getElementById("noted");
          time.dateTime = new Date(at).toISOString();
          say(time, new Date(at));
          document.getElementById("said").textContent = text;
        });
      })
      .catch(function () {}); // it is asked for again in a minute
  }
  function look() {
    fetch("state.json", { cache: "no-store" })
      .then(function (r) {
        if (!r.ok) throw new Error(String(r.status));
        // The clock of whoever gave us the file: that of whoever reads can be wrong.
        var clock = Date.parse(r.headers.get("Date")) || Date.now();
        return r.json().then(function (s) {
          last = Date.parse(s.at);
          looked(last);
          unanswered = 0;
          silent(clock - last > most ? last : 0);
          // Not at once: if some cache still has the old page, it comes again.
          if (s.page !== version && !first) location.reload();
          first = false;
        });
      })
      .catch(function () {
        unanswered = unanswered || Date.now();
        if (Date.now() - unanswered >= most) silent(last || unanswered);
      });
  }

  var version = document.querySelector("main").dataset.version;
  addEventListener("hashchange", function () {
    show(wanted());
  });
  show(wanted());
  look();
  setInterval(look, often);
})();
