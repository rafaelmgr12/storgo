FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd/storgod ./cmd/storgod
COPY internal ./internal
COPY pkg ./pkg
RUN CGO_ENABLED=0 go build -o /storgod ./cmd/storgod

FROM alpine:3.22
RUN adduser -D -u 10001 storgo && mkdir /data /sync && chown storgo:storgo /data /sync
COPY --from=build /storgod /usr/local/bin/storgod
# The working directory holds the config.yaml that storgod reads by default.
WORKDIR /etc/storgo
ARG CONFIG=config.yaml.example
COPY ${CONFIG} ./config.yaml
RUN chmod 644 ./config.yaml
USER storgo
# These depend on the container, so they override the file.
ENV STORGO_DATA_DIR=/data STORGO_HTTP_ADDR=0.0.0.0:8080 STORGO_P2P_ADDR=0.0.0.0:7000
VOLUME /data
EXPOSE 8080 7000
ENTRYPOINT ["storgod"]
CMD ["serve"]
