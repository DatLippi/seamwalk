# Interface: Cross-Origin-Resource-Policy and idle limit

As of: 2026-12-21 · Audit 2026-12-20, findings S41 and S42

## What

- Every answer of the interface carries `Cross-Origin-Resource-Policy: same-origin` and `X-Content-Type-Options: nosniff`,
  every refusal too. The guard now sets the protective headers before the Host check, so that the refusal to a wrong host
  carries them as well.
- The HTTP server is built by `gui.Server.HTTPServer`: `ReadHeaderTimeout` 10 s as before, plus `IdleTimeout` 60 s. A
  keep-alive connection without a new request is closed by the server after one minute.

## Why

- Page, script and icon contain nothing secret and come without a session. A foreign web page in the same browser could
  still load them as `<img>` or `<script>` and tell from the success that seamwalk is running on a port. With
  `same-origin` the browser refuses such embedding; the own page loads everything from the same origin.
- Without an idle limit, a connection stayed open forever after a refused request. Another account on the machine could
  thus hold any number of connections and goroutines in the GUI process. The browser rebuilds a closed connection on the
  next click by itself; the event stream is a running answer and is not affected by the idle limit.

## Rejected

- `ReadTimeout`/`WriteTimeout` for the whole request: They would abort uploading large files and the event stream
  (`/api/events`).
- A maximum number of open connections without access: more code for a note-level finding; the idle limit takes the
  duration away from holding, and the number of file descriptors is limited by the process anyway.
- CORP only on the static files: One header for all answers in one place is simpler and covers error pages too.

Check: `TestGuardHeadersOnEveryAnswer`, `TestHTTPServerHasTimeouts`, `TestHTTPServerClosesIdleConnections`;
ledger row `gui-access`.
