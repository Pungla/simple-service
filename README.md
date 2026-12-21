# simple-service

Сервис на Go для приёма потоковых метрик от IoT-устройств (CPU, RPS) с простой статистической аналитикой:

- **сглаживание и прогноз** — скользящее среднее по окну из 50 событий;
- **поиск аномалий** — z-score по тому же окну, аномалия при |z| > 2;
- **Redis** — общее состояние окон и кеш результатов (поды не хранят состояние, поэтому HPA может свободно их добавлять);
- **Prometheus/Grafana** — метрики RPS, задержек, аномалий, точности прогноза; три дашборда и алерты;
- **Kubernetes (kind)** — Deployment, ConfigMap, Service, HPA по CPU (2–5 реплик), NGINX Ingress, PDB.

## Структура

```
main.go                        запуск, конфигурация из окружения, graceful shutdown, pprof
internal/analytics/            rolling average, z-score, синтетические данные, оценка качества, тесты
internal/pipeline/             очередь (каналы) и воркеры-горутины, расчёт и сохранение результатов
internal/store/                хранилище окон: Redis (Lua-скрипт) и in-memory
internal/api/                  HTTP: /ingest, /analyze, /healthz, /readyz, /metrics; локальный TTL-кеш
internal/metrics/              метрики Prometheus
cmd/evaluate/                  таблица точности на синтетических данных
deploy/kind-config.yaml        кластер kind: 1 control-plane + 2 worker, порт 8088 → ingress
deploy/k8s/                    манифесты сервиса, ingress-nginx, metrics-server
deploy/helm/                   values для bitnami/redis, prometheus-community/prometheus, grafana/grafana
deploy/charts/                 сами чарты (версии зафиксированы)
deploy/grafana/dashboards/     JSON трёх дашбордов
deploy/deploy.sh               развёртывание всего стенда одной командой
loadtest/                      Locust: locustfile, Job для кластера, скрипт запуска, результаты
docs/                          отчёт (.docx, .pdf), презентация, схема архитектуры, скриншоты
```

## API

| Метод | Путь | Описание |
|---|---|---|
| POST | `/ingest` | одно событие или массив до 1000: `{"device_id":"dev-1","timestamp":"…","cpu":42.5,"rps":120}`. Ответ 202, при переполнении очереди 503 |
| GET | `/analyze?device_id=dev-1` | последний анализ устройства: значение, прогноз, сглаженное значение, z-score, флаг аномалии по CPU и RPS |
| GET | `/analyze` | сводка: число устройств и последние 20 аномалий |
| GET | `/metrics` | метрики Prometheus |
| GET | `/healthz`, `/readyz` | liveness и readiness (readiness проверяет Redis) |

pprof доступен на отдельном порту 6060 (`/debug/pprof/`), наружу не публикуется.

## Локальный запуск и проверка аналитики

```bash
go test ./...                    # юнит-тесты, включая проверку точности > 70 % и FPR < 10 %
go run ./cmd/evaluate            # таблица качества по 5 сценариям синтетических данных
go run .                         # без REDIS_ADDR сервис хранит окна в памяти
```

## Развёртывание в kind

Нужны docker, kind, kubectl, helm.

```bash
cd deploy
./deploy.sh
curl -X POST localhost:8088/ingest -d '{"device_id":"dev-1","cpu":41,"rps":120}'
curl "localhost:8088/analyze?device_id=dev-1"
```

Если kind не может присоединить рабочие ноды (в логах kubelet `too many open files`), нужно поднять лимит inotify:
`sudo sysctl fs.inotify.max_user_instances=8192`.

После перезапуска WSL или компьютера лимит inotify сбрасывается, и kube-proxy падает с той же ошибкой. Тогда нужно снова выполнить sysctl и перезапустить kube-proxy:

```bash
sudo sysctl fs.inotify.max_user_instances=8192
kubectl -n kube-system delete pod -l k8s-app=kube-proxy
```

Grafana и Prometheus:

```bash
kubectl -n monitoring port-forward svc/grafana 3000:80          # http://localhost:3000, admin / admin123
kubectl -n monitoring port-forward svc/prometheus-server 9090:80
kubectl -n monitoring port-forward svc/prometheus-alertmanager 9093:9093
```

## Нагрузочный тест

Locust запускается как Job внутри кластера и бьёт в Ingress-контроллер:

```bash
cd loadtest
./run-test.sh rps500 500 5m      # ~500 RPS, 5 минут
./run-test.sh rps1000 1000 5m    # ~1000 RPS
```

Результаты (сводка Locust, состояние HPA каждые 15 секунд, события масштабирования) сохраняются в `loadtest/results/<name>/`.

## Настройки (ConfigMap `simple-service-config`)

| Переменная | По умолчанию | Смысл |
|---|---|---|
| WINDOW_SIZE | 50 | размер скользящего окна |
| Z_THRESHOLD | 2 | порог аномалии по |z| |
| MIN_SAMPLES | 10 | минимум значений в окне для поиска аномалий |
| WORKERS / QUEUE_SIZE | 8 / 10000 | число горутин-воркеров и размер очередей |
| REDIS_ADDR, REDIS_PASSWORD | — | Redis; без адреса используется память процесса |
| KEY_TTL | 1h | TTL окон и результатов в Redis |
| CACHE_ENABLED / CACHE_TTL | true / 1s | локальный кеш ответов /analyze |
