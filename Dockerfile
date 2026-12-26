FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY dashboard.html go.mod *.go ./
RUN go test ./...
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /proxy .
RUN mkdir -p /rootfs/stats && chown 65532:65532 /rootfs/stats
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /proxy /proxy
COPY --from=build /rootfs/ /
ENV STATS_FILE=/stats/daily.json TZ=UTC
VOLUME ["/stats"]
USER 65532:65532
ENV LISTEN=:8080
ENTRYPOINT ["/proxy"]
