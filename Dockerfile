FROM golang:1.26.0-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG BUILD_SHA=""

RUN go tool sqlc generate

RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w -X main.buildSHA=${BUILD_SHA}" -o server ./cmd/api

FROM alpine:latest

WORKDIR /root/

RUN apk --no-cache add ca-certificates

COPY --from=builder /app/server .

EXPOSE 8080

CMD ["./server"]