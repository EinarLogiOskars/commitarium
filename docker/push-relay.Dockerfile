# --- Build stage ---
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build-stage

ARG TARGETOS
ARG TARGETARCH

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/push-relay ./cmd/push-relay

RUN go test ./cmd/push-relay
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o /push-relay ./cmd/push-relay

FROM alpine:3.22

RUN addgroup -g 65532 commitarium && \
    adduser -D -H -u 65532 -G commitarium -s /sbin/nologin commitarium

COPY --from=build-stage /push-relay /push-relay

USER commitarium
EXPOSE 8091
ENTRYPOINT ["/push-relay"]
