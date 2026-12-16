# The sandbox template: sandboxd plus a Python toolchain. The same image is
# run directly by Docker/Podman, as a gVisor pod, and converted to an ext4
# root filesystem for Firecracker (scripts/template/build_rootfs.sh).
# sandboxd is cross-compiled first (make sandboxd-linux), so the image build
# needs no Go toolchain.
# Replays of the recorded RL traces need PYTHON=3.12, the recorder's version:
# 3.11 reports one more audit event for some programs, which is a mismatch.
ARG PYTHON=3.11
FROM python:${PYTHON}-slim
ARG TARGETARCH
RUN pip install --no-cache-dir pytest==8.3.3 \
 && useradd --uid 1000 --create-home --shell /bin/sh sandbox \
 && mkdir -p /work && chown sandbox:sandbox /work
COPY bin/linux_${TARGETARCH}/sandboxd /usr/local/bin/sandboxd
EXPOSE 7000
ENTRYPOINT ["/usr/local/bin/sandboxd", "--listen", "tcp://0.0.0.0:7000", "--session-dir", "/work", "--user", "sandbox"]
