# telescopectl for CI: the same binary as in the archives of the release.
#
# release.yml builds it with the context holding linux-amd64/telescopectl and
# linux-arm64/telescopectl. A sign-in in the image has no keychain: give a key
# with TELESCOPE_TOKEN.
FROM gcr.io/distroless/static-debian12:nonroot

ARG TARGETARCH

COPY linux-${TARGETARCH}/telescopectl /usr/local/bin/telescopectl

ENTRYPOINT ["telescopectl"]
