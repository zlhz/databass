FROM node:24-alpine AS ui
WORKDIR /src/frontend
COPY frontend/package*.json ./
RUN npm ci --legacy-peer-deps
COPY frontend/ ./
RUN npm run build

FROM golang:1.27 AS server
WORKDIR /src/backend
COPY backend/go.* ./
RUN go mod download
COPY backend/ ./
COPY --from=ui /src/backend/dist ./dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /databass .

FROM mysql:8.4
RUN mysql --version && mysqldump --version && mkdir -p /data && chown mysql:mysql /data
COPY --from=server /databass /usr/local/bin/databass
USER mysql
ENV DATABASS_DATA=/data DATABASS_ADDR=0.0.0.0:18736
ENTRYPOINT ["/usr/local/bin/databass"]
