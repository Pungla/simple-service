#!/usr/bin/env bash
# Запуск нагрузочного теста и запись логов масштабирования.
#   ./run-test.sh <name> <users> <duration>     например: ./run-test.sh rps500 500 5m
set -euo pipefail
cd "$(dirname "$0")"
export NAME=$1 USERS=$2 DURATION=$3 SPAWN_RATE=${SPAWN_RATE:-50}
OUT=results/$NAME; mkdir -p "$OUT"

kubectl -n hl create configmap locustfile --from-file=locustfile.py --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl -n hl delete job "locust-$NAME" --ignore-not-found >/dev/null
envsubst < locust-job.yaml | kubectl apply -f -

# каждые 15 секунд пишем состояние HPA и загрузку подов
(
  while [ -z "$(kubectl -n hl get job "locust-$NAME" -o jsonpath='{.status.succeeded}{.status.failed}' 2>/dev/null)" ]; do
    echo "=== $(date +%T)"
    kubectl -n hl get hpa simple-service --no-headers
    kubectl -n hl top pods -l app=simple-service --no-headers 2>/dev/null || true
    sleep 15
  done
) > "$OUT/hpa.log" 2>&1 &
WATCH=$!

# ждём завершения Job (успешного или нет)
until [ -n "$(kubectl -n hl get job "locust-$NAME" -o jsonpath='{.status.succeeded}{.status.failed}')" ]; do sleep 5; done
kill $WATCH 2>/dev/null || true
kubectl -n hl logs "job/locust-$NAME" > "$OUT/locust.log"
kubectl -n hl get events --field-selector involvedObject.name=simple-service --sort-by=.lastTimestamp > "$OUT/events.log"
tail -40 "$OUT/locust.log"
