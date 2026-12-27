// SPDX-License-Identifier: AGPL-3.0-only

// The made-up Stripe's program for browsers: what the page for paying uses of the real one,
// with a frame that has one plain field. It refuses what the real one refuses.
(() => {
  const base = new URL(document.currentScript.src).origin;
  const version = "2026-12-16.endive";

  /** Asks something of a frame, and waits for its answer. */
  function ask(frame, what) {
    return new Promise((resolve) => {
      const id = crypto.randomUUID();
      const hear = (event) => {
        if (event.origin !== base || event.data?.id !== id) return;
        removeEventListener("message", hear);
        resolve(event.data.answer);
      };
      addEventListener("message", hear);
      frame.contentWindow.postMessage({ id, what }, base);
    });
  }

  function open(path, title) {
    const frame = document.createElement("iframe");
    frame.src = base + path;
    frame.title = title;
    frame.style.cssText = "border:0;width:100%;height:5.5rem;display:block";
    return frame;
  }

  window.Stripe = (key) => {
    if (!key.startsWith("pk_")) throw new Error("This is no publishable key.");
    async function call(method, path, params) {
      const body = new URLSearchParams(params);
      const get = method === "GET";
      const res = await fetch(`${base}${path}${get ? `?${body}` : ""}`, {
        method,
        headers: { Authorization: `Bearer ${key}`, "Stripe-Version": version },
        body: get ? undefined : body,
      });
      const answer = await res.json();
      return res.ok ? { done: answer } : { error: answer.error };
    }

    function elements(options) {
      for (const o of Object.keys(options)) {
        if (!["mode", "amount", "currency", "setupFutureUsage", "locale", "appearance"].includes(o))
          throw new Error(`elements() does not know ${o}.`);
      }
      if (!["payment", "setup"].includes(options.mode) || !options.currency)
        throw new Error("elements() needs a mode and a currency.");
      if (options.mode === "payment" && !Number.isInteger(options.amount))
        throw new Error("The amount has to be a whole number.");
      for (const [name, v] of Object.entries(options.appearance?.variables ?? {})) {
        if (/var\(|rgba\(/.test(v) || v === "") throw new Error(`${name} cannot be ${v || "empty"}.`);
      }
      const frame = open(`/made-up/fields?key=${encodeURIComponent(key)}`, "Secure payment input frame");
      let submitted = false;
      return {
        options,
        create(kind) {
          if (kind !== "payment") throw new Error(`There is no ${kind} here.`);
          return {
            mount: (where) => where.append(frame),
            unmount: () => frame.remove(),
            on: (event, then) => event === "ready" && frame.addEventListener("load", () => then({})),
          };
        },
        update(change) {
          Object.assign(options, change);
        },
        async submit() {
          const answer = await ask(frame, "submit");
          submitted = !answer.error;
          return answer;
        },
        method() {
          if (!submitted) throw new Error("elements.submit() comes before confirming.");
          return ask(frame, "method");
        },
      };
    }

    async function confirm(kind, { elements: e, clientSecret, confirmParams, redirect }) {
      if (!confirmParams?.return_url?.startsWith("http")) throw new Error("It needs a return_url.");
      const path = `/v1/${kind}s/${clientSecret.split("_secret_")[0]}`;
      const now = await call("GET", path, { client_secret: clientSecret });
      if (now.error) return now;
      const options = e?.options ?? { ...now.done, currency: now.done.currency };
      if (
        options.mode === "payment" &&
        (now.done.amount !== options.amount || now.done.currency !== options.currency)
      ) {
        return { error: { type: "invalid_request_error", message: "The amounts are not the same." } };
      }
      if (
        options.mode === "payment" &&
        (now.done.setup_future_usage ?? null) !== (options.setupFutureUsage ?? null)
      ) {
        return { error: { type: "invalid_request_error", message: "setup_future_usage is not the same." } };
      }
      const method = e ? await e.method() : { id: confirmParams.payment_method };
      if (method.error) return method;
      if (!method.id) throw new Error("It needs elements, or a payment_method.");
      const params = { client_secret: clientSecret, payment_method: method.id, return_url: confirmParams.return_url };
      let r = await call("POST", `${path}/confirm`, params);
      if (r.done?.next_action) {
        const frame = open("/made-up/bank", "The bank");
        frame.style.cssText = "border:0;position:fixed;inset:0;width:100%;height:100%;background:#0008";
        document.body.append(frame);
        await new Promise((resolve) => frame.addEventListener("load", resolve));
        const { yes } = await ask(frame, "confirm");
        frame.remove();
        r = await call("POST", `/made-up${path}/seen`, { client_secret: clientSecret, yes });
      }
      if (r.error) return r;
      if (redirect !== "if_required") {
        location.assign(`${confirmParams.return_url}?redirect_status=succeeded`);
        return new Promise(() => {});
      }
      return { [kind === "payment_intent" ? "paymentIntent" : "setupIntent"]: r.done };
    }

    return {
      elements,
      confirmPayment: (options) => confirm("payment_intent", options),
      confirmSetup: (options) => confirm("setup_intent", options),
    };
  };
})();
