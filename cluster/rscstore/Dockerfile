FROM golang:1.27.4-trixie AS builder
RUN apt-get update && apt-get install -y git g++ cmake ninja-build libssl-dev
RUN mkdir /build
ADD . /build/
WORKDIR /build
RUN make build-rscstore

FROM alpine:3.25 AS certs
RUN apk --no-cache add ca-certificates

FROM gcr.io/distroless/cc-debian13

ARG OCTELIUM_UID=3454
ARG OCTELIUM_GID=3454

COPY --from=certs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt

WORKDIR /app

COPY --from=builder --chown=${OCTELIUM_UID}:${OCTELIUM_GID} /build/bin/octeliumee-rscstore /app/

USER ${OCTELIUM_UID}:${OCTELIUM_GID}

ENTRYPOINT ["/app/octeliumee-rscstore"]