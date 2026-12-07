FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS build
ENV GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o /spacebridge ./cmd/spacebridge \
    && mkdir /work

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /spacebridge /spacebridge
COPY --from=build --chown=65532:65532 /work /work
WORKDIR /work
USER 65532:65532
ENTRYPOINT ["/spacebridge"]
CMD ["--help"]
