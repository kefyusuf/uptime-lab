FROM node:24.24.0-bookworm-slim@sha256:115c0283a4266dd3efe6c0cd3841738842d8fd66fb8b4fd2eebbaee2ff7d27b8 AS build
WORKDIR /build
RUN npm install --global npm@11.19.1
COPY apps/web/package.json apps/web/package-lock.json apps/web/.npmrc ./
RUN npm ci
COPY apps/web/ ./
RUN npm run build

FROM node:24.24.0-bookworm-slim@sha256:115c0283a4266dd3efe6c0cd3841738842d8fd66fb8b4fd2eebbaee2ff7d27b8 AS runtime

LABEL org.opencontainers.image.title="uptime-lab-web" \
    org.opencontainers.image.description="React web client and same-origin gateway for uptime-lab" \
    org.opencontainers.image.licenses="MIT"

RUN apt-get update && apt-get upgrade -y && rm -rf /var/lib/apt/lists/*
RUN groupadd --gid 10001 uptime \
    && useradd --uid 10001 --gid uptime --no-create-home --shell /usr/sbin/nologin uptime
WORKDIR /app
COPY --from=build --chown=10001:10001 /build/dist ./dist
COPY --from=build --chown=10001:10001 /build/dist-server ./dist-server
COPY --from=build --chown=10001:10001 /build/package.json ./package.json
USER 10001:10001
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s --retries=3 --start-period=5s \
    CMD ["node", "-e", "fetch('http://127.0.0.1:8080/healthz').then(r=>process.exit(r.ok?0:1)).catch(()=>process.exit(1))"]
CMD ["node", "dist-server/main.js"]
