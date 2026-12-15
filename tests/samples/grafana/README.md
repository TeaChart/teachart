# Grafana

Use `grafana` **15.0.0** from [Grafana Community](https://grafana-community.github.io/helm-charts/) with [values.yaml](values.yaml). The [original Grafana chart](https://github.com/grafana/helm-charts/tree/main/charts/grafana) moved to [this repository](https://github.com/grafana-community/helm-charts/releases/tag/grafana-15.0.0).

| Image and tag source | Version | Checked |
| --- | --- | --- |
| [docker.io/grafana/grafana](https://hub.docker.com/v2/repositories/grafana/grafana/tags/13.4.0-distroless) | `13.4.0-distroless` | 2026-12-16 |

The chart's distroless image matches the [stable release](https://github.com/grafana/grafana/releases/tag/v13.4.0). We pin that tag explicitly, disable Helm's test pod, set a test administrator password and expose port 3000. The default ephemeral database needs no extra images.

Run `make test-e2e-samples SAMPLES=grafana` after [setup](../). Both deployments must return `database: ok` from `/api/health` and confirm the authenticated server administrator at `/api/user`.
