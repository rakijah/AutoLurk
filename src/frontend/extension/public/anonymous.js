// Runs in the Twitch page and keeps streams from counting for the account, depending on the toggles in the popup.

(() => {
  const GQL = /^https:\/\/gql\.twitch\.tv\/gql\b/;
  const LOGGED_OUT_HEADERS = /^(accept|accept-language|client-id|content-type)$/i;
  const SENT = { data: { sendSpadeEvents: { statusCode: 204 } } };

  const toggles = new Promise((resolve) => {
    document.addEventListener('autolurk-toggles', (e) => resolve(JSON.parse(e.detail)), { once: true });
  });
  document.dispatchEvent(new CustomEvent('autolurk-ready'));

  const pageFetch = window.fetch;

  // Twitch counts drops by the login of the video.
  // The site also loads it in advance for listed channels, without isLive.
  const isLiveVideo = (op) =>
    /PlaybackAccessToken/.test(op?.operationName ?? '') && !!op.variables?.login && op.variables.isLive !== false;

  // Twitch counts points and watch streaks by these events.
  const isTracking = (op) =>
    /sendSpadeEvents/i.test(op?.operationName ?? '') || /\bsendSpadeEvents\b/.test(op?.query ?? '');

  function loggedOut(init) {
    const headers = [...new Headers(init.headers)].filter(([name]) => LOGGED_OUT_HEADERS.test(name));
    return { ...init, headers, credentials: 'omit' };
  }

  const json = (value) =>
    new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } });

  async function filtered(input, init) {
    const { noDrops, noPoints } = await toggles;
    let body;
    try {
      body = JSON.parse(init.body);
    } catch {
      return pageFetch.call(window, input, init);
    }
    const ops = Array.isArray(body) ? body : [body];
    const video = ops.filter((op) => noDrops && isLiveVideo(op));
    const tracking = ops.filter((op) => noPoints && isTracking(op));
    if (video.length + tracking.length === 0) return pageFetch.call(window, input, init);
    if (tracking.length === ops.length) return json(Array.isArray(body) ? ops.map(() => SENT) : SENT);
    if (video.length === ops.length) return pageFetch.call(window, input, loggedOut(init));

    // A batch with other requests, which keep the login.
    const rest = ops.filter((op) => !video.includes(op) && !tracking.includes(op));
    const answers = new Map(tracking.map((op) => [op, SENT]));
    const parts = [
      [rest, init],
      [video, loggedOut(init)],
    ].filter(([part]) => part.length > 0);
    const responses = await Promise.all(
      parts.map(([part, options]) => pageFetch.call(window, input, { ...options, body: JSON.stringify(part) })),
    );
    const failed = responses.find((r) => !r.ok);
    if (failed) return failed;
    for (const [i, [part]] of parts.entries()) {
      const results = await responses[i].json();
      part.forEach((op, n) => answers.set(op, results[n]));
    }
    return json(ops.map((op) => answers.get(op)));
  }

  window.fetch = function fetch(input, init) {
    const url = typeof input === 'string' || input instanceof URL ? String(input) : '';
    const body = init?.body;
    if (GQL.test(url) && typeof body === 'string' && /PlaybackAccessToken|sendSpadeEvents/i.test(body)) {
      return filtered(input, init);
    }
    return pageFetch.apply(this, arguments);
  };
})();
