# One builder stage compiles all three binaries; three tiny final targets each
# carry exactly one of them:
#   docker build --target app      (campaign api and worker)
#   docker build --target provider (sms-service and email-service)
#   docker build --target crm
FROM golang:1.27-bookworm AS build
WORKDIR /src

# Modules first, in their own layer: source edits do not re-download them.
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
# CGO off gives a static binary that runs on distroless/static. -trimpath and
# -s -w drop build paths and debug tables to keep the images small and the
# builds reproducible.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

# distroless has no shell or package manager, and :nonroot runs as uid 65532.
# Health probes therefore use each binary's own `healthcheck` subcommand.

FROM gcr.io/distroless/static-debian12:nonroot AS app
COPY --from=build /out/app /app
USER nonroot:nonroot
EXPOSE 8080 8081
ENTRYPOINT ["/app"]

FROM gcr.io/distroless/static-debian12:nonroot AS provider
COPY --from=build /out/provider /provider
USER nonroot:nonroot
EXPOSE 8090
ENTRYPOINT ["/provider"]

FROM gcr.io/distroless/static-debian12:nonroot AS crm
COPY --from=build /out/crm /crm
USER nonroot:nonroot
EXPOSE 8070
ENTRYPOINT ["/crm"]
