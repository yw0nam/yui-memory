FROM golang:1.26-bookworm AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/yui-memory ./cmd/yui-memory

FROM gcr.io/distroless/static-debian12:nonroot
USER 65532:65532
COPY --from=builder /out/yui-memory /usr/local/bin/yui-memory
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/yui-memory"]
CMD ["serve"]
