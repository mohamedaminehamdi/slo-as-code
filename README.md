# slo-as-code

[![ci](https://github.com/mohamedaminehamdi/slo-as-code/actions/workflows/ci.yml/badge.svg)](https://github.com/mohamedaminehamdi/slo-as-code/actions/workflows/ci.yml)

`slogen` turns SLOs written as small YAML specs into the Prometheus recording rules, multi-window
multi-burn-rate alerts and Grafana dashboards you would otherwise copy and paste by hand.

```console
$ slogen validate -f examples/
ok: 3 services, 4 SLOs
$ slogen generate -f examples/ -o out/
wrote out/rules/checkout-api.yaml
wrote out/dashboards/checkout-api.json
...
```

## Why

Getting SLO alerting right takes a lot of PromQL that is easy to get subtly wrong: seven
error-ratio recording rules per SLO, four burn-rate thresholds that depend on the objective and the
SLO window, alert pairs whose windows must line up, and a dashboard that uses the same numbers. Written
by hand, every new SLO is a copy of the last one with a typo somewhere.

With `slogen` an SLO is ten lines of YAML reviewed in a pull request. The tool owns the math, the
naming and the consistency between rules, alerts and dashboards, and CI checks the output with
`promtool` before it ships.

## How burn-rate alerting works

An objective of 99.9% leaves an **error budget** of 0.1% of events over the SLO window (say 30 days).
The **burn rate** is how fast that budget is being spent: at 1x it runs out exactly at the end of the
window, at 14.4x it is gone in about two days.

Following the [Google SRE workbook](https://sre.google/workbook/alerting-on-slos/), `slogen` alerts
when a significant share of the budget is being spent, measured over a long window (precision: no
alert for a short spike) and confirmed over a short one (the alert resolves soon after the problem
stops):

| Severity | Long window | Short window | Budget spent in long window | Burn rate (30d window) |
|----------|-------------|--------------|-----------------------------|------------------------|
| page     | 1h          | 5m           | 2%                          | 14.4x                  |
| page     | 6h          | 30m          | 5%                          | 6x                     |
| ticket   | 1d          | 2h           | 10%                         | 3x                     |
| ticket   | 3d          | 6h           | 10%                         | 1x                     |

The thresholds are derived from the budget share, `burn rate = budget spent × SLO window / long
window`, so a 28d window gets 13.44x / 5.6x / 2.8x / 0.93x instead of reusing the 30d numbers. An
alert fires when the error ratio exceeds `burn rate × error budget` over **both** windows of a pair.

## Quickstart

```sh
go install github.com/mohamedaminehamdi/slo-as-code/cmd/slogen@latest

slogen validate -f examples/
slogen generate -f examples/ -o out/
```

Then load the rules and dashboards:

```yaml
# prometheus.yml
rule_files:
  - /etc/prometheus/slo-rules/*.yaml   # out/rules/
```

```yaml
# Grafana dashboard provisioning
apiVersion: 1
providers:
  - name: slos
    folder: SLOs
    options:
      path: /var/lib/grafana/dashboards/slos   # out/dashboards/
```

Each dashboard has a `datasource` variable, so it works with whichever Prometheus data source you
pick. From a checkout, `make build` produces `bin/slogen` and `make promtool` renders the examples
and checks them with `promtool` in docker.

## Spec reference

One file per service. `-f` takes a file or a directory, searched recursively for `*.yaml` / `*.yml`.

```yaml
service: checkout-api            # required; lowercase, digits, - and _; at most 36 chars
labels:                          # optional; added to every recorded series and alert
  team: payments
slos:
  - name: availability           # required; unique within the service
    description: Requests served without a 5xx error.   # optional; shown on the dashboard
    objective: 99.9              # required; percent of good events, 0 < objective < 100
    window: 30d                  # optional; SLO period, default 30d, at least 7d (m, h, d or w)
    sli:                         # required: total, plus exactly one of errors or good
      errors: sum(rate(http_requests_total{job="checkout-api",code=~"5.."}[{{.window}}]))
      total: sum(rate(http_requests_total{job="checkout-api"}[{{.window}}]))
      # good: sum(rate(http_request_duration_seconds_bucket{le="0.3"}[{{.window}}]))
    labels:                      # optional; merged over the service labels
      tier: "1"
    alerting:                    # optional
      name: CheckoutApiAvailabilityErrorBudgetBurn   # default: <Service><Slo>ErrorBudgetBurn
      runbook_url: https://runbooks.example.com/checkout-api/availability
      page:
        labels: {severity: critical, route: payments-oncall}   # default severity: page
      ticket:
        labels: {severity: warning, route: payments-backlog}   # default severity: ticket
```

`{{.window}}` is replaced with each window (`5m`, `30m`, `1h`, ...), so it belongs inside the range
selector of `rate()` / `increase()`. Validation rejects queries that do not use it.

Validation reports every problem at once, pointing at the file, line and field:

```console
$ slogen validate -f slos/
slos/broken.yaml:1: service: must be lowercase letters, digits, '-' or '_', starting with a letter, got "Checkout"
slos/broken.yaml:3: labels.slo_name: label name is reserved
slos/broken.yaml:6: slos[0].objective: must be a percentage between 0 and 100 (exclusive), got 100
slos/broken.yaml:7: slos[0].window: must be at least 7d, got 2d
slos/broken.yaml:9: slos[0].sli.good: must use the {{.window}} placeholder as its range, e.g. rate(http_requests_total[{{.window}}])
slos/broken.yaml:8: slos[0].sli.total: is required
slos/typo.yaml:4: unknown field "objectve"
```

The [examples](examples/) cover an HTTP API availability SLO, a latency SLO built from histogram
buckets (with a 28d window), and a queue consumer that relies on all the defaults.

## Example output

For each SLO, `out/rules/<service>.yaml` gets one rule group
([full file](internal/generate/testdata/checkout-api.rules.yaml)):

| Rule | What it records |
|------|-----------------|
| `slo:sli_error:ratio_rate{5m,30m,1h,2h,6h,1d,3d}` | error ratio over each alerting window, from the SLI queries |
| `slo:sli_error:ratio_rate30d` (the SLO window) | average of the 5m error ratio over the window |
| `slo:error_budget_remaining:ratio` | `1 - error ratio / error budget`; below 0 means the SLO is breached |
| alert, `severity: page` / `ticket` | multi-window, multi-burn-rate conditions from the table above |

Every series carries `slo_service` and `slo_name` labels plus the spec labels. The page alert for
`checkout-api`:

```yaml
- alert: CheckoutApiAvailabilityErrorBudgetBurn
  expr: |-
    (
      slo:sli_error:ratio_rate1h{slo_service="checkout-api",slo_name="availability"} > (14.4 * 0.001)
    and
      slo:sli_error:ratio_rate5m{slo_service="checkout-api",slo_name="availability"} > (14.4 * 0.001)
    )
    or
    (
      slo:sli_error:ratio_rate6h{slo_service="checkout-api",slo_name="availability"} > (6 * 0.001)
    and
      slo:sli_error:ratio_rate30m{slo_service="checkout-api",slo_name="availability"} > (6 * 0.001)
    )
  labels:
    route: payments-oncall
    severity: critical
  annotations:
    description: 'Error budget burn rate is above 14.4x over 1h/5m (2% of budget in 1h) or 6x over 6h/30m (5% of budget in 6h). Objective: 99.9% over 30d.'
    runbook_url: https://runbooks.example.com/checkout-api/availability
    summary: checkout-api availability SLO is burning its error budget too fast
```

`out/dashboards/<service>.json` ([example](internal/generate/testdata/search-api.dashboard.json)) has
one row per SLO with:

- **SLI** and **Error budget remaining** stats over the SLO window, coloured against the objective;
- **SLI** over time (5m and 1h), with the objective as a dashed line;
- **Burn rate** over 1h, 6h, 1d and 3d, with a dashed line at every alert threshold.

## Design decisions

- **Budget share, not fixed multipliers.** Burn-rate thresholds are computed from the share of the
  budget each alert tolerates, so non-30d windows stay correct.
- **One rule group per SLO, recordings first.** Rules in a group run in order, so alerts always
  read ratios from the same evaluation. Separate groups keep SLOs independent.
- **The window is in the metric name** (`ratio_rate5m`), and the SLO is in the `slo_service` /
  `slo_name` labels, which specs cannot override. Queries and dashboards select by both.
- **SLO-window ratio as an average of 5m ratios.** `rate()` over 30 days of raw samples is expensive
  to evaluate every minute. Averaging the 5m recording is cheap, at the cost of weighting quiet and
  busy periods equally.
- **Strict, complete validation.** Unknown fields are errors (typos do not silently disable
  anything), every problem is reported in one run, and each error carries a file, line and field
  path. Nothing is written unless every spec is valid.
- **Tested against Prometheus itself.** Golden files pin the exact output; CI runs
  `promtool check rules --lint-fatal` on it and a `promtool test rules` suite
  ([checkout-api.promtool.yaml](internal/generate/testdata/checkout-api.promtool.yaml)) that feeds
  synthetic traffic and asserts which alerts fire at 20x, 5x and 0.5x burn.
- **Small surface.** Standard library plus `gopkg.in/yaml.v3`; `flag` is enough for two commands.

## Development

```sh
make test      # go test -race ./... (unit, table and golden-file tests)
make lint      # golangci-lint in docker
make promtool  # render examples, promtool check rules + alert unit tests (docker)
make golden    # rewrite golden files after an intentional output change
```

## Roadmap

- PromQL syntax checks during `validate` (today `promtool` catches them in CI).
- `slogen diff` / `--check` to fail CI when committed output is stale.
- Traffic-weighted SLO-window ratio (record numerator and denominator separately).
- Time-slice SLIs (e.g. "minutes with p99 under 300ms") and freshness SLIs for queues.
- Optional output as `PrometheusRule` objects for the Prometheus Operator.

## License

[MIT](LICENSE)
