// SPDX-License-Identifier: AGPL-3.0-only
// Takes a closed site's key from after the address's #, gives it to the
// edge for a cookie, then goes to the page that the panel asked for.
(async () => {
  const say = (text) => {
    document.getElementById("text").textContent = text;
  };
  const params = new URLSearchParams(location.hash.slice(1));
  // Out of the address bar and the browser's history.
  history.replaceState(null, "", location.pathname);
  // A page of this site only.
  let to = new URL("/", location.origin);
  try {
    const asked = new URL(params.get("to") || "/", location.origin);
    if (asked.origin === location.origin) to = asked;
  } catch {}
  const key = params.get("key");
  if (!key) {
    say("Open the site from the panel: it gives this page the key that it needs.");
    return;
  }
  let taken;
  try {
    taken = await fetch(location.pathname, { method: "POST", body: key });
  } catch {
    say("The server does not answer. Open the site from the panel again.");
    return;
  }
  if (!taken.ok) {
    say("This key does not open the site. Open it from the panel again.");
    return;
  }
  // From here on, loading the page again opens the site itself.
  history.replaceState(null, "", to);
  const link = document.getElementById("link");
  link.href = to;
  // A new app answers once the server has downloaded and started it. For half
  // an hour, ask every 2 seconds.
  for (let n = 0; n < 900; n++) {
    let status = 0;
    try {
      // A redirect is an answer too, and reads as status 0.
      status = (await fetch(to, { redirect: "manual", cache: "no-store" })).status;
    } catch {
      status = 502;
    }
    if (![502, 503, 504].includes(status)) {
      location.reload();
      return;
    }
    say("The site is starting. This page opens it as soon as it answers.");
    link.hidden = false;
    await new Promise((done) => setTimeout(done, 2000));
  }
  say("The site has not answered for half an hour. The panel shows its state.");
})();
