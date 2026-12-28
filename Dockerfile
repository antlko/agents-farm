# One distroless image: server + dashboard + the four farm-node binaries, farm-llm for the same four and farm-llm.exe in /downloads.
FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /web
COPY web-ui/package.json web-ui/package-lock.json ./
RUN npm ci
COPY web-ui/ ./
# the type check imports the Go golden fixtures (src/api/types.test.ts)
COPY backend/internal/api/dto/testdata /backend/internal/api/dto/testdata
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
COPY --from=web /web/dist ./internal/webui/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags="-s -w -X main.version=${VERSION}" -o /server ./cmd/server
# The worker binaries the farm serves at /dl/ (always built for the four targets), and
# the model machine program (farm-llm) for the same four targets and for Windows (farm-llm.exe,
# with its name, version and publisher in it).
RUN set -e; mkdir /downloads; \
    for t in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do \
      os=${t%/*}; arch=${t#*/}; \
      CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
        -ldflags="-s -w -X main.version=${VERSION}" -o /downloads/farm-node-$os-$arch ./cmd/farm-node; \
      CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
        -ldflags="-s -w -X main.version=${VERSION}" -o /downloads/farm-llm-$os-$arch ./cmd/farm-llm; \
    done; \
    go run ./internal/winres/gen -version "$VERSION" -o cmd/farm-llm/rsrc_windows_amd64.syso; \
    CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath \
      -ldflags="-s -w -X main.version=${VERSION}" -o /downloads/farm-llm-windows-amd64.exe ./cmd/farm-llm; \
    cd /downloads && sha256sum farm-node-* farm-llm-* > SHA256SUMS
RUN mkdir /data

FROM gcr.io/distroless/static:nonroot
COPY --from=build /server /server
COPY --from=build /downloads /downloads
COPY --from=build --chown=65532:65532 /data /data
ENV NODE_BINARIES_DIR=/downloads DATA_DIR=/data
USER nonroot:nonroot
EXPOSE 8080
HEALTHCHECK CMD ["/server", "healthcheck"]
ENTRYPOINT ["/server"]
