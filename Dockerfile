# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.27.5 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY main.go ./
COPY internal/ ./internal/
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w -X main.version=$VERSION" -o /proxy .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /proxy /usr/local/bin/azure-sql-proxy
COPY LICENSE /usr/share/doc/azure-sql-proxy/LICENSE
USER 65532:65532
ENV AZSQL_PROXY_HOME=/home/nonroot/state
ENTRYPOINT ["/usr/local/bin/azure-sql-proxy"]
