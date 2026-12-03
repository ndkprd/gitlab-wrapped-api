FROM golang:1.26.9-trixie AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/gitlab-wrapped-api ./cmd/server

FROM debian:trixie-20261104-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --system --uid 10001 --no-create-home --shell /usr/sbin/nologin app
COPY --from=build /out/gitlab-wrapped-api /usr/local/bin/gitlab-wrapped-api
USER 10001
EXPOSE 8080
CMD ["gitlab-wrapped-api"]
