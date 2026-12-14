# Source this in a PACE job to use rootless Podman with node-local storage.
# Home and project storage are network filesystems, which overlay storage
# cannot use, and there is no /etc/subuid entry, so image layers owned by
# other users must have their ownership squashed (ignore_chown_errors).
export XDG_RUNTIME_DIR=/tmp/xdg-$(id -u)
mkdir -p "$XDG_RUNTIME_DIR" && chmod 700 "$XDG_RUNTIME_DIR"
ASI_PODMAN_ROOT=/tmp/asi-podman-$(id -u)
mkdir -p "$ASI_PODMAN_ROOT"
export CONTAINERS_STORAGE_CONF=$ASI_PODMAN_ROOT/storage.conf
cat > "$CONTAINERS_STORAGE_CONF" <<CONF
[storage]
driver = "overlay"
graphroot = "$ASI_PODMAN_ROOT/storage"
runroot = "$XDG_RUNTIME_DIR/containers"
[storage.options.overlay]
ignore_chown_errors = "true"
CONF
