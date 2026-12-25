FROM golang:1.25-alpine AS build

RUN apk add --no-cache ca-certificates git

WORKDIR /src

COPY server/go.mod server/go.sum ./
RUN go mod download

COPY server/ .
COPY VERSION ./VERSION

RUN VERSION=$(cat VERSION) && CGO_ENABLED=0 GOOS=linux go build -trimpath \
	-ldflags="-s -w -X github.com/ekhrunov/messenger/server/internal/version.Version=${VERSION}" \
	-o /out/ws ./cmd/ws

FROM alpine:3.21

RUN apk add --no-cache ca-certificates wget \
	&& adduser -D -H -s /sbin/nologin appuser

COPY --from=build /out/ws /usr/local/bin/ws

USER appuser

EXPOSE 8081

ENTRYPOINT ["/usr/local/bin/ws"]
