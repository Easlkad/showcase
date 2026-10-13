# Build from the repository root:
#   docker build --build-context conveyor=../conveyor -f cmd/impactdemo/Dockerfile .
FROM golang:1.27.2-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
# git is needed by the tests (they fetch from local repositories).
RUN apk add --no-cache git
COPY --from=conveyor . /conveyor
COPY . .
ARG SOURCE_COMMIT=dev
RUN go vet ./... && go test ./... \
 && go build -ldflags="-s -w -X main.version=${SOURCE_COMMIT}" -o /out/impactdemo ./cmd/impactdemo
# impact is used as a CLI at a pinned, checksum-verified version.
ARG IMPACT_VERSION=v0.1.1
RUN GOBIN=/out go install -ldflags="-s -w" github.com/Easlkad/impact/cmd/impact@${IMPACT_VERSION} \
 && /out/impact version

# Run: git (impact reads commits through it) and nothing else. No Go
# toolchain, no git-lfs, no shell tools beyond busybox. Non-root.
FROM alpine:3.22
RUN apk add --no-cache git ca-certificates \
 && adduser -D -H -u 10001 demo \
 && mkdir /data && chown demo /data
COPY --from=build /out/impactdemo /out/impact /usr/local/bin/
USER demo
ENV DATA_DIR=/data WORK_DIR=/tmp/work
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 CMD ["impactdemo", "-healthcheck"]
ENTRYPOINT ["impactdemo"]
