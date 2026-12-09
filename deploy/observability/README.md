# Orchestration observability stack

Local Fluent Bit + Loki + Prometheus + OpenTelemetry Collector + Grafana for Task 5.

## Ports

| Service | URL |
|---|---|
| Grafana | http://127.0.0.1:3001 (admin/admin) |
| Prometheus | http://127.0.0.1:9090 |
| Loki | http://127.0.0.1:3100 |
| Fluent Bit OTLP | http://127.0.0.1:4318 |
| Orchestrator metrics | http://127.0.0.1:9091/metrics |

## Start

```powershell
cd D:\MLS-Server\maas-migration-agent
New-Item -ItemType Directory -Force logs | Out-Null
cd deploy\observability
docker compose up -d
```

Point the orchestrator at a JSONL log file under `maas-migration-agent/logs` so Fluent Bit can tail it (`MAAS_LOG_FILE`).
