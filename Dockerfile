FROM --platform=$BUILDPLATFORM node:26-slim AS client
WORKDIR /src/src/AutoLurk.Client
COPY src/AutoLurk.Client/package.json src/AutoLurk.Client/package-lock.json ./
RUN npm ci
COPY src/AutoLurk.Client/ ./
RUN npm run check && npm run build

FROM --platform=$BUILDPLATFORM golang:1.27 AS server
ARG TARGETOS TARGETARCH TARGETVARIANT
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=client /src/internal/server/wwwroot/dist internal/server/wwwroot/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags="-s -w" -o /out/autolurk ./cmd/autolurk && mkdir /out/data

FROM scratch
COPY --from=server /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=server /out/autolurk /autolurk
COPY --from=server --chown=65532:65532 /out/data /data
USER 65532:65532
ENV AUTOLURK_DATA=/data
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=60s --timeout=10s --start-period=30s CMD ["/autolurk", "--healthcheck"]
ENTRYPOINT ["/autolurk"]
