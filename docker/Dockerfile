# syntax=docker/dockerfile:1

FROM node:24-alpine AS frontend-builder

WORKDIR /app

COPY package.json package-lock.json ./
RUN npm ci

COPY vite.config.ts tsconfig.json ./
COPY resources ./resources
RUN npm run build


FROM golang:1.27-alpine AS backend-builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/app .


FROM alpine:3.21 AS runtime

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S appgroup \
    && adduser -S appuser -G appgroup

WORKDIR /app

COPY --from=backend-builder /out/app ./app
COPY public ./public
COPY --from=frontend-builder /app/public/build ./public/build

RUN mkdir -p storage/app/private storage/app/public storage/framework/sessions storage/logs \
    && chown -R appuser:appgroup /app/storage

ENV SERVER_HOST=0.0.0.0 \
    SERVER_PORT=8000

EXPOSE 8000

USER appuser

ENTRYPOINT ["/app/app"]
