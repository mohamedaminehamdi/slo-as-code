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

