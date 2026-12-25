FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=0.0.0
ARG COMMIT=none
RUN test "$TARGETOS" = linux && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=$VERSION -X main.commit=$COMMIT" -o /desk-lights ./cmd/desk-lights

FROM scratch
COPY --from=build /desk-lights /desk-lights
USER 10001:10001
EXPOSE 8089
ENTRYPOINT ["/desk-lights"]
