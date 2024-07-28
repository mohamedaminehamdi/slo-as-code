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

