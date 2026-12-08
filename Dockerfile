FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# modernc sqlite is pure Go, so CGO is not needed
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/wanotify .

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 10001 app && mkdir /data && chown app /data
USER app
ENV DATA_DIR=/data LISTEN_ADDR=:8080
VOLUME /data
EXPOSE 8080
COPY --from=build /out/wanotify /usr/local/bin/wanotify
ENTRYPOINT ["wanotify"]
