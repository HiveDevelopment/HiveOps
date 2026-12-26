FROM --platform=$BUILDPLATFORM node:24-alpine AS frontend
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS backend
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/hiveops ./cmd/hiveops

FROM --platform=$BUILDPLATFORM alpine:3.23 AS runtime-files
RUN apk add --no-cache ca-certificates && addgroup -S hiveops && adduser -S -G hiveops hiveops && mkdir /data && chown hiveops:hiveops /data

FROM alpine:3.23
COPY --from=runtime-files /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=runtime-files /etc/passwd /etc/passwd
COPY --from=runtime-files /etc/group /etc/group
COPY --from=runtime-files --chown=hiveops:hiveops /data /data
COPY --from=backend /out/hiveops /usr/local/bin/hiveops
USER hiveops
# With a read-only system, /data is the only place for temporary files. SQLite needs
# them for large sorts and the IW4MAdmin import for a working copy.
ENV HIVEOPS_LISTEN=0.0.0.0:8080 HIVEOPS_DATA_DIR=/data TMPDIR=/data
EXPOSE 8080
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["hiveops", "--healthcheck"]
ENTRYPOINT ["hiveops"]
