FROM golang:1.27.4-alpine AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w" \
    -o /out/tts-backend .

FROM alpine:3.22

RUN apk add --no-cache ca-certificates wget \
    && addgroup -S app \
    && adduser -S -G app app

WORKDIR /app
COPY --from=build /out/tts-backend ./tts-backend
COPY config.yaml ./config.yaml

USER app
EXPOSE 3000
ENTRYPOINT ["./tts-backend"]
