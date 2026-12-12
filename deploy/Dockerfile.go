FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG SERVICE
RUN case "$SERVICE" in catalog|submissions|outbox-publisher) ;; *) exit 1 ;; esac && \
    CGO_ENABLED=0 go build -trimpath -o /service "./cmd/$SERVICE"

FROM alpine:3.23
RUN apk add --no-cache ca-certificates && addgroup -S app && adduser -S -G app app
COPY --from=build /service /service
USER app
ENTRYPOINT ["/service"]
