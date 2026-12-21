# syntax=docker/dockerfile:1
# Build from the mcp/ directory:
#   docker build -f cmd/entra-spike/Dockerfile -t panda-mcp-entra-spike .

FROM golang:1.25-alpine AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download && go mod verify

COPY . .

ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/entra-spike ./cmd/entra-spike

FROM alpine:3.22

RUN apk add --no-cache tzdata ca-certificates \
    && adduser -D -H -u 10001 panda
ENV TZ=Europe/Prague

COPY --from=build /out/entra-spike /usr/local/bin/entra-spike

USER panda
EXPOSE 50011

ENTRYPOINT ["entra-spike"]
