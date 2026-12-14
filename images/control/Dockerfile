# The control-plane image for Kubernetes: every asi command, statically
# linked, on an empty base. Cross-compile first (make control-linux); the
# build needs no Go toolchain. Used by deploy/k8s/*.yaml on kind.
FROM scratch
ARG TARGETARCH
COPY bin/linux_${TARGETARCH}/control/ /usr/local/bin/
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/asi-worker"]
