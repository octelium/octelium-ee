FROM golang:1.27.5-trixie AS builder

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        git \
        g++ \
        cmake \
        ninja-build \
        libssl-dev \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /build

ADD . /build/

RUN make build-notificationman

FROM alpine:3.25 AS certs
RUN apk --no-cache add ca-certificates

FROM gcr.io/distroless/cc-debian13

ARG OCTELIUM_UID=3454
ARG OCTELIUM_GID=3454

COPY --from=certs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt

WORKDIR /app

COPY --from=builder --chown=${OCTELIUM_UID}:${OCTELIUM_GID} /build/bin/octeliumee-notificationman /app/

USER ${OCTELIUM_UID}:${OCTELIUM_GID}

ENTRYPOINT ["/app/octeliumee-notificationman"]