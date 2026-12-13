# Built from the repository root, so the image also carries the Kobo plugin it hands out for updates.
FROM golang:1.23-alpine AS build
WORKDIR /src
COPY inkcast/ .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /inkcast . \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /kab-touch ./cmd/kab-touch

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /inkcast /inkcast
# The bridge copies kab-touch into Android, where it injects touches through uinput.
COPY --from=build /kab-touch /kab-touch
COPY kobo/androidbridge.koplugin/main.lua kobo/androidbridge.koplugin/_meta.lua /plugin/
EXPOSE 8080
HEALTHCHECK --interval=1m --timeout=15s --start-period=3m CMD ["/inkcast", "-healthcheck"]
ENTRYPOINT ["/inkcast"]
