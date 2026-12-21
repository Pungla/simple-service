# --- сборка ---
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY . .
# Кеш модулей и сборки сохраняется между сборками. Если есть каталог vendor/,
# зависимости берутся из него без обращения к сети.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/simple-service .

# --- запуск: только бинарник, без shell и пакетного менеджера ---
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/simple-service /simple-service
USER 65532:65532
EXPOSE 8080 6060
ENTRYPOINT ["/simple-service"]
