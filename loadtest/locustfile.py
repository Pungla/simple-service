"""Нагрузочный тест simple-service.

Каждый пользователь Locust изображает одно IoT-устройство: раз в секунду
отправляет метрики (CPU, RPS) и иногда запрашивает аналитику. Поэтому
число пользователей примерно равно целевому RPS: -u 500 даёт ~500 запросов/с.
"""
import math
import os
import random

from locust import FastHttpUser, constant_throughput, task

SPIKE_PROBABILITY = float(os.getenv("SPIKE_PROBABILITY", "0.01"))  # доля выбросов
PERIOD = 1200  # период медленной волны нагрузки, в событиях (~20 минут при 1 событии в секунду)


class Device(FastHttpUser):
    wait_time = constant_throughput(1)

    def on_start(self):
        self.device_id = f"dev-{random.randrange(1_000_000):06d}"
        self.base_cpu = random.uniform(20, 60)
        self.base_rps = random.uniform(50, 500)
        self.step = random.randrange(PERIOD)

    def _sample(self):
        self.step += 1
        wave = math.sin(2 * math.pi * self.step / PERIOD)
        cpu = self.base_cpu + 10 * wave + random.gauss(0, 2)
        rps = self.base_rps * (1 + 0.2 * wave) + random.gauss(0, self.base_rps * 0.03)
        if random.random() < SPIKE_PROBABILITY:  # искусственная аномалия
            cpu += random.choice((-1, 1)) * random.uniform(15, 30)
        return min(max(cpu, 0), 100), max(rps, 0)

    @task(8)
    def ingest(self):
        cpu, rps = self._sample()
        self.client.post("/ingest", json={"device_id": self.device_id, "cpu": round(cpu, 2), "rps": round(rps, 1)},
                         name="POST /ingest")

    @task(1)
    def analyze_device(self):
        # 404 — нормальный ответ для устройства, которое ещё ничего не прислало
        with self.client.get(f"/analyze?device_id={self.device_id}", name="GET /analyze?device_id",
                             catch_response=True) as resp:
            if resp.status_code in (200, 404):
                resp.success()

    @task(1)
    def analyze_summary(self):
        self.client.get("/analyze", name="GET /analyze (summary)")
