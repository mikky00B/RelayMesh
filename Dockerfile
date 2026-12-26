FROM node:22-alpine AS ui-builder
WORKDIR /src/ui
COPY ui/package.json ./
RUN npm install
COPY ui/ ./
RUN npm run build

FROM golang:1.26-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=ui-builder /src/internal/webui/dist ./internal/webui/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/relay-cloud ./cmd/relay-cloud

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 10001 relay && mkdir -p /data && chown relay:relay /data
USER relay
WORKDIR /app
COPY --from=builder /out/relay-cloud /usr/local/bin/relay-cloud
EXPOSE 8080
ENTRYPOINT ["relay-cloud"]
CMD ["serve", "--addr", ":8080", "--db", "/data/relay-cloud.db"]
