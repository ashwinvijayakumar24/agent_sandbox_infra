# The Job-per-task baseline (cmd/asi-k8s-jobs): the sandbox image plus the
# replay agent and one file per recorded episode. bin/episodes comes from
# `asi-k8s-jobs split`. Recorded traces stay out of any public registry: the
# image is only ever loaded onto nodes directly.
ARG BASE=asi-sandbox:dev
FROM ${BASE}
ARG TARGETARCH
COPY bin/episodes/ /episodes/
COPY bin/linux_${TARGETARCH}/control/asi-k8s-jobs /usr/local/bin/asi-k8s-jobs
ENTRYPOINT ["/usr/local/bin/asi-k8s-jobs"]
