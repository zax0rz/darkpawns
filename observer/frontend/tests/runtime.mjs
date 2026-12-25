export const Call = {
  ByName(Method, ...Args) {
    const ac = new AbortController();
    const req = fetch("/rpc", {
      method: "POST",
      body: JSON.stringify({ Method, Args }),
      headers: { "Content-Type": "application/json" },
      signal: ac.signal,
    }).then(async (r) => {
      if (!r.ok) throw new Error((await r.text()).trim());
      return r.json();
    });
    return Object.assign(req, { cancel: () => ac.abort() });
  },
};
// A test plays the native side by dispatching the same events.
export const Events = {
  On(name, fn) {
    const hear = (e) => fn({ name, data: e.detail });
    window.addEventListener("wails:" + name, hear);
    return () => window.removeEventListener("wails:" + name, hear);
  },
};
export const Window = {
  SetTitle: async (title) => {
    document.title = title;
  },
};
