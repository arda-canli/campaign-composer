# One stage per binary, so each final target compiles only what it carries:
#   docker build --target app      (campaign api and worker)
#   docker build --target provider (sms-service and email-service)
#   docker build --target crm
FROM golang:1.27-bookworm AS src
WORKDIR /src

# Modules first, in their own layer: source edits do not re-download them.
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

# CGO off gives a static binary that runs on distroless/static. -trimpath and
# -s -w drop build paths and debug tables to keep the images small and the
# builds reproducible.
#
# The Go build cache is a BuildKit cache mount shared by every stage, locked so
# that only one compile runs at a time. docker compose builds its six services'
# images in parallel, and the Anthropic SDK is one very large package: several
# compiles of it at once ran a 4 GB Docker VM out of memory (the compiler was
# killed). Locked, the second build of the same code waits and then reuses the
# first one's cache.
#
# The SDK's main package alone peaks at about 2.1 GB to compile. A soft memory
# limit on the compiler and a serial back end for that one package bring it to
# about 1.5 GB (measured), for some 20 s more build time.
FROM src AS build-app
RUN --mount=type=cache,target=/root/.cache/go-build,sharing=locked \
    CGO_ENABLED=0 GOMEMLIMIT=1200MiB go build -trimpath -ldflags="-s -w" \
      -gcflags=github.com/anthropics/anthropic-sdk-go=-c=1 -o /out/app ./cmd/app

FROM src AS build-provider
RUN --mount=type=cache,target=/root/.cache/go-build,sharing=locked \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/provider ./cmd/provider

FROM src AS build-crm
RUN --mount=type=cache,target=/root/.cache/go-build,sharing=locked \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/crm ./cmd/crm

# distroless has no shell or package manager, and :nonroot runs as uid 65532.
# Health probes therefore use each binary's own `healthcheck` subcommand.

FROM gcr.io/distroless/static-debian12:nonroot AS app
COPY --from=build-app /out/app /app
USER nonroot:nonroot
EXPOSE 8080 8081
ENTRYPOINT ["/app"]

FROM gcr.io/distroless/static-debian12:nonroot AS provider
COPY --from=build-provider /out/provider /provider
USER nonroot:nonroot
EXPOSE 8090
ENTRYPOINT ["/provider"]

FROM gcr.io/distroless/static-debian12:nonroot AS crm
COPY --from=build-crm /out/crm /crm
USER nonroot:nonroot
EXPOSE 8070
ENTRYPOINT ["/crm"]
