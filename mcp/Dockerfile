# syntax=docker/dockerfile:1

FROM golang:1.25-alpine AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download && go mod verify

COPY . .

ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/panda-mcp .

## Deploy
FROM alpine:3.22

RUN apk add --no-cache tzdata ca-certificates \
    && adduser -D -H -u 10001 panda
ENV TZ=Europe/Prague

COPY --from=build /out/panda-mcp /usr/local/bin/panda-mcp

USER panda
EXPOSE 50010

ENTRYPOINT ["panda-mcp"]
