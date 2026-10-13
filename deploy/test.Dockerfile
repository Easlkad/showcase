FROM golang:1.27.2-alpine
WORKDIR /src
RUN apk add --no-cache git build-base
COPY --from=conveyor . /conveyor
COPY . .
RUN go mod download && go test -run '^$' ./...
ENV GOTOOLCHAIN=local CGO_ENABLED=1
CMD ["sh", "-c", "go vet ./... && go test -race -count=1 -v ./..."]
