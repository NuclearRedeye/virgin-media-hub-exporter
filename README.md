# Virgin Media Hub Exporter

Prometheus exporter for a Virgin Media Hub's cable line: channel lock, power, signal quality, error counters and timeouts. It also forwards the hub's event log as syslog.

It reads the hub's status page, which needs no login, so it works in modem mode.

## Usage

```sh
virgin-media-hub-exporter -hub-url http://192.168.100.1
```

- `/hub` asks the hub for its status on each request and serves it as `vmhub_*` metrics. It fails with a 5xx when the hub can't be reached or its reply doesn't have the expected shape, so the scrape's `up` drops rather than reporting wrong values.
- `/metrics` serves the exporter's own metrics, such as `vmhub_scrape_errors_total` by reason.

With `-syslog-address`, each scrape also sends the hub's new events as RFC 5424 syslog over TCP, with the hub's own time and the DOCSIS priority as the severity:

- Events already in the log when the exporter starts aren't sent, as nothing is stored between runs; it logs how many it skipped.
- A send that fails is retried after the next scrape, and queued events are sent once more on shutdown. A send that fails part-way is retried whole, so an event can arrive twice.
- `/metrics` counts events sent and dropped, failed sends, and reads that didn't overlap the last, when events between them may be missing. It also shows how many entries the last read skipped, as they're in an unexpected form.

| Flag | Default | |
|---|---|---|
| `-listen-address` | `:10069` | Address to serve on |
| `-hub-url` | `http://192.168.100.1` | The hub's address |
| `-hub-timeout` | `10s` | How long to wait for the hub; keep it under the scrape timeout |
| `-syslog-address` | none | TCP address, such as `logs:514`, to send events to; none sends no events |
| `-syslog-hostname` | `virgin-media-hub` | The hub's name in each syslog message |
| `-timezone` | `Europe/London` | The time zone the hub's clock is set to, as its event times give none |

The hub's web server is slow, so scrape it no more than once a minute, with a timeout of at least 15s. Events are read by each scrape, so they're sent up to a scrape interval after the hub logs them.

## Development

Needs [mise](https://mise.jdx.dev) and Docker.

- `make test` runs the Go checks, builds the image and checks it serves `/metrics`.
- `make start` builds the image and runs it on <http://localhost:10069>.

## Licence

[MIT](LICENSE)
