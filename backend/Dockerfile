FROM golang:1.26-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -o /out/ ./cmd/...

FROM build AS test
CMD ["sh", "-c", "go vet ./... && go test -count=1 -v ./..."]

FROM alpine:3.23 AS runtime
COPY --from=build /out/ /usr/local/bin/
USER nobody
