# Image for the mctf CLI itself (not a challenge image).
# Built and published by goreleaser (dockers_v2): the build context holds
# the prebuilt binary at <os>/<arch>/mctf, so this does not compile anything.
#
# git + ssh are included because `mctf build`/`deploy` shell out to them;
# docker/kubectl are expected to be provided by the CI runner (e.g. a mounted
# docker socket) rather than baked in.
FROM alpine:3.20

RUN apk add --no-cache ca-certificates git openssh-client

ARG TARGETPLATFORM
COPY $TARGETPLATFORM/mctf /usr/local/bin/mctf

ENTRYPOINT ["/usr/local/bin/mctf"]
