# Playground

Demonstration of installing and running the [lazyjournal](https://github.com/Lifailon/lazyjournal) binary in an automated [Killercoda](https://killercoda.com/lazyjournal/scenario/playground) playground environment.

Before launch, the environment is pre-configured with:

- **Lightweight Kubernetes (`k3s`)** — installs a lightweight Kubernetes cluster in the background with Traefik and ServiceLB disabled, waiting until all cluster pods are ready.
- **Podman** — runs a Docker socket proxy with a continuous background healthcheck loop to generate live container logs.
- **Docker Compose Stack** — deploys **Prometheus** and [logporter](https://github.com/Lifailon/logporter) (a lightweight alternative to cAdvisor) to scrape container metrics and generate active service logs.
- **Custom Log File** — downloads a sample colorized log file to `/etc/color.log` to demonstrate custom path monitoring.