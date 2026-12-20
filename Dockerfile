FROM --platform=$BUILDPLATFORM node:26-slim AS client
WORKDIR /src/AutoLurk.Client
COPY src/AutoLurk.Client/package.json src/AutoLurk.Client/package-lock.json ./
RUN npm ci
COPY src/AutoLurk.Client/ ./
RUN npm run check && npm run build

FROM mcr.microsoft.com/dotnet/sdk:11.0-resolute-aot AS server
ARG TARGETARCH
WORKDIR /repo
COPY Directory.Build.props ./
COPY src/AutoLurk.Core/AutoLurk.Core.csproj src/AutoLurk.Core/
COPY src/AutoLurk.Web/AutoLurk.Web.csproj src/AutoLurk.Web/
RUN dotnet restore src/AutoLurk.Web/AutoLurk.Web.csproj -a $TARGETARCH
COPY src/AutoLurk.Core/ src/AutoLurk.Core/
COPY src/AutoLurk.Web/ src/AutoLurk.Web/
COPY --from=client /src/AutoLurk.Web/wwwroot src/AutoLurk.Web/wwwroot
RUN dotnet publish src/AutoLurk.Web/AutoLurk.Web.csproj -c Release --no-restore -a $TARGETARCH \
    -p:DebugType=none -p:StripSymbols=true -o /app && mkdir /data

FROM mcr.microsoft.com/dotnet/runtime-deps:11.0-resolute-chiseled
WORKDIR /app
COPY --from=server /app ./
COPY --from=server /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=server --chown=$APP_UID:$APP_UID /data /data
ENV AUTOLURK_DATA=/data
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=60s --timeout=10s --start-period=30s CMD ["./AutoLurk.Web", "--healthcheck"]
ENTRYPOINT ["./AutoLurk.Web"]
