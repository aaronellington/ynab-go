# Build from the root of the repository: docker build -f mcp/Dockerfile .
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY mcp/go.mod mcp/go.sum ./mcp/
RUN cd mcp && go mod download
COPY ynab ./ynab
COPY mcp ./mcp
ARG TARGETOS TARGETARCH VERSION=dev
RUN cd mcp && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
	go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /out/mcp-for-ynab .
RUN mkdir /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/mcp-for-ynab /mcp-for-ynab
# A new volume takes over the owner of this directory.
COPY --from=build --chown=65532:65532 /out/data /data
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD ["/mcp-for-ynab", "healthcheck"]
ENTRYPOINT ["/mcp-for-ynab"]
