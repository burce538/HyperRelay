FROM node:22-bookworm-slim AS console
WORKDIR /build
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-fund --no-audit
COPY frontend/index.html frontend/tsconfig.json frontend/vite.config.js ./
COPY frontend/src ./src
RUN npm run build

FROM redis:7-alpine
ENV TZ=Asia/Shanghai
WORKDIR /app

COPY release/bin/master_linux /app/master
COPY release/bin/node_linux /app/node
COPY public /app/public
COPY --from=console /build/dist /app/public/console
COPY release/docker/config.example.yml /app/config.yml

RUN chmod +x /app/master /app/node && mkdir -p /app/data

EXPOSE 18888
VOLUME ["/app/data"]

ENTRYPOINT ["/app/master"]
CMD ["-config", "/app/config.yml"]
