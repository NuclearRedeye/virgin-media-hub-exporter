FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

# Built outside the image by make, so mise.toml is the only Go pin.
ARG TARGETARCH
COPY dist/linux-${TARGETARCH}/virgin-media-hub-exporter /virgin-media-hub-exporter

# The image's nonroot user, as a number so runAsNonRoot can verify it.
USER 65532
EXPOSE 10069

ENTRYPOINT ["/virgin-media-hub-exporter"]
