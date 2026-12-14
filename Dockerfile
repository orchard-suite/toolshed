FROM --platform=$BUILDPLATFORM golang:1.27.3-alpine AS build
ARG TARGETOS=linux
ARG TARGETARCH=amd64
WORKDIR /src
COPY go.mod go.sum ./
COPY reader ./reader
RUN go mod download
COPY VERSION ./
COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations
RUN version=$(cut -d' ' -f1 VERSION) \
 && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=$version" -o /out/toolshed ./cmd/toolshed

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/toolshed /usr/local/bin/toolshed
EXPOSE 8081
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/toolshed"]
CMD ["serve"]
