# Build from the repository root: docker build -f relay/Dockerfile .
FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd/relay cmd/relay
COPY internal/betalogin internal/betalogin
COPY internal/betarating internal/betarating
COPY relay relay
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /relay ./cmd/relay

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /relay /relay
EXPOSE 8020
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD ["/relay", "-healthcheck"]
ENTRYPOINT ["/relay"]
