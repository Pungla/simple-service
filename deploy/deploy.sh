#!/usr/bin/env bash
# Полное развёртывание стенда в kind. Запускать из каталога deploy/.
set -euo pipefail
CLUSTER=hl-service
CTX=kind-$CLUSTER
k() { kubectl --context "$CTX" "$@"; }

# 0. Кластер (если ещё нет)
kind get clusters | grep -qx "$CLUSTER" || kind create cluster --config kind-config.yaml

# 1. Образ сервиса: собираем и загружаем прямо в ноды kind (без registry)
docker build -t simple-service:1.1 ..
kind load docker-image simple-service:1.1 --name "$CLUSTER"

# 2. metrics-server — источник метрик CPU для HPA (в манифест добавлен --kubelet-insecure-tls)
k apply -f k8s/metrics-server.yaml

# 3. NGINX Ingress Controller (манифест для kind)
k apply -f k8s/ingress-nginx-kind.yaml
k -n ingress-nginx wait --for=condition=ready pod -l app.kubernetes.io/component=controller --timeout=180s

# 4. Redis из Helm-чарта bitnami/redis (чарты лежат в charts/, версии зафиксированы)
k apply -f k8s/00-namespace.yaml
helm --kube-context "$CTX" upgrade --install redis charts/redis-28.3.20.tgz \
  -n hl -f helm/redis-values.yaml --wait

# 5. Сервис: ConfigMap, Deployment, Service, HPA, Ingress, PDB
k apply -f k8s/10-configmap.yaml -f k8s/20-deployment.yaml -f k8s/30-service.yaml \
        -f k8s/40-hpa.yaml -f k8s/50-ingress.yaml -f k8s/60-pdb.yaml
k -n hl rollout status deployment/simple-service --timeout=180s

# 6. Мониторинг: Prometheus (+Alertmanager, kube-state-metrics) и Grafana
k create namespace monitoring --dry-run=client -o yaml | k apply -f -
helm --kube-context "$CTX" upgrade --install prometheus charts/prometheus-31.0.2.tgz \
  -n monitoring -f helm/prometheus-values.yaml --wait
k -n monitoring create configmap grafana-dashboards-simple-service \
  --from-file=grafana/dashboards --dry-run=client -o yaml | k apply -f -
helm --kube-context "$CTX" upgrade --install grafana charts/grafana-10.5.15.tgz \
  -n monitoring -f helm/grafana-values.yaml --wait

k get pods -A -o wide
