FROM golang:1.27.2-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
COPY --from=conveyor . /conveyor
COPY . .
RUN go build -ldflags="-s -w" -o /out/conveyordemo ./cmd/conveyordemo

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/conveyordemo /conveyordemo
USER nonroot:nonroot
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s --start-period=10s --retries=3 CMD ["/conveyordemo", "-healthcheck"]
ENTRYPOINT ["/conveyordemo"]
