# Virgin Media Hub Exporter

Prometheus exporter for a Virgin Media Hub's cable line: channel lock, power, signal quality, error counters and timeouts. It also forwards the hub's event log as syslog.

It reads the hub's status page, which needs no login, so it works in modem mode. Tested on a Hub 4 (Arris TG3492LG) in modem mode.

## Development

Needs [mise](https://mise.jdx.dev) and Docker.

- `make test` runs the Go checks, builds the image and checks it serves `/metrics`.
- `make start` builds the image and runs it on <http://localhost:10069>.

## Licence

[MIT](LICENSE)
