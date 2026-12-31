# Virgin Media Hub Exporter

Prometheus exporter for a Virgin Media Hub's cable line: channel lock, power, signal quality, error counters and timeouts. It also forwards the hub's event log as syslog.

It reads the hub's status page, which needs no login, so it works in modem mode.

**Work in progress:** the line metrics work; forwarding the event log doesn't yet.

## Usage

```sh
virgin-media-hub-exporter -hub-url http://192.168.100.1
```

- `/hub` asks the hub for its status on each request and serves it as `vmhub_*` metrics. It fails with a 5xx when the hub can't be reached or its reply doesn't have the expected shape, so the scrape's `up` drops rather than reporting wrong values.
- `/metrics` serves the exporter's own metrics, such as `vmhub_scrape_errors_total` by reason.

| Flag | Default | |
|---|---|---|
| `-listen-address` | `:10069` | Address to serve on |
| `-hub-url` | `http://192.168.100.1` | The hub's address |
| `-hub-timeout` | `10s` | How long to wait for the hub; keep it under the scrape timeout |

The hub's web server is slow, so scrape it no more than once a minute, with a timeout of at least 15s.

## Development

Needs [mise](https://mise.jdx.dev) and Docker.

- `make test` runs the Go checks, builds the image and checks it serves `/metrics`.
- `make start` builds the image and runs it on <http://localhost:10069>.

## Licence

[MIT](LICENSE)
