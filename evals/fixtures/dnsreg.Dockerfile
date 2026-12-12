# Фикстура для кейсов архитектора: репозиторий dnsreg с одним коммитом.
FROM debian:stable-slim
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates curl procps && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY . /app
RUN git init -q -b main && git -c user.name=fixture -c user.email=fixture@example.com add -A \
 && git -c user.name=fixture -c user.email=fixture@example.com commit -qm "dnsreg"
