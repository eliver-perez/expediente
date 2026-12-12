#!/bin/sh
# AIDEX owns these paths only; no previous product state is imported.
# The optional prefix is used only by isolated tests; installed callers pass none.
aidex_select_profile() {
    prefix=${1-}
    ACCOUNT=aidex
    DATA="$prefix/var/lib/aidex"
    PACKAGE_STATE="$prefix/var/lib/aidex-package"
    CONFIG_DIR="$prefix/etc/aidex"
    CONFIG="$CONFIG_DIR/config.json"
    BINARY="$prefix/usr/lib/aidex/aidex-server"
    UNIT=aidex.service
    for path in "$DATA" "$CONFIG_DIR" "$CONFIG" "$BINARY" "$prefix/etc/systemd/system/aidex.service.d/installation.conf"; do
        current=$path
        while [ "$current" != / ] && [ -n "$current" ]; do
            [ ! -L "$current" ] || { echo "Enlace no permitido: $current" >&2; return 1; }
            current=$(dirname "$current")
        done
    done
}

# The incoming preinst embeds this helper so it can run before unpacking.
aidex_package_version() {
    action=$1
    version=$2
    if [ "$action" = legacy ]; then
        set -- runuser -u "$ACCOUNT" -- /usr/bin/python3 -I - "$action" "$DATA" "$version"
    else
        set -- /usr/bin/python3 -I - "$action" "$PACKAGE_STATE" "$version"
    fi
    "$@" <<'PY'
import contextlib
import os
from pathlib import Path
import secrets
import stat
import sys

action, directory, version = sys.argv[1:]
marker = "package-version"
expected = (version + "\n").encode("ascii")
directory_flags = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW


def checked_directory(fd, private=False):
    info = os.fstat(fd)
    forbidden = 0o077 if private else 0o022
    if info.st_uid != 0 or info.st_mode & forbidden:
        raise ValueError("Directorio de versión con propietario o permisos inesperados")


def read_version(directory_fd, owner):
    try:
        fd = os.open(marker, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=directory_fd)
    except FileNotFoundError:
        return False
    with os.fdopen(fd, "rb") as source:
        info = os.fstat(source.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_uid != owner or info.st_nlink != 1:
            raise ValueError("Identidad del marcador de versión inesperada")
        if source.read(len(expected) + 1) != expected:
            raise ValueError("Versión de datos no compatible")
    return True


def store_version(directory_fd):
    temporary = ".version-" + secrets.token_hex(16)
    fd = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW,
                 0o600, dir_fd=directory_fd)
    try:
        with os.fdopen(fd, "wb") as output:
            output.write(expected)
            output.flush()
            os.fsync(output.fileno())
        os.replace(temporary, marker, src_dir_fd=directory_fd, dst_dir_fd=directory_fd)
        os.fsync(directory_fd)
    finally:
        with contextlib.suppress(FileNotFoundError):
            os.unlink(temporary, dir_fd=directory_fd)


try:
    with contextlib.ExitStack() as opened:
        if action == "legacy":
            # The data entry is controlled by the service. Read it only as that UID.
            data = os.open(directory, directory_flags)
            opened.callback(os.close, data)
            found = read_version(data, os.getuid())
        else:
            path = Path(directory)
            parent = os.open("/", directory_flags)
            opened.callback(os.close, parent)
            checked_directory(parent)
            for part in path.parts[1:-1]:
                parent = os.open(part, directory_flags, dir_fd=parent)
                opened.callback(os.close, parent)
                checked_directory(parent)
            if action == "write":
                try:
                    os.mkdir(path.name, 0o700, dir_fd=parent)
                    os.fsync(parent)
                except FileExistsError:
                    pass
            try:
                data = os.open(path.name, directory_flags, dir_fd=parent)
            except FileNotFoundError:
                if action == "read":
                    sys.exit(0)
                raise
            opened.callback(os.close, data)
            checked_directory(data, private=True)
            found = read_version(data, 0)
            if action == "write" and not found:
                store_version(data)
        if found:
            print(version)
except FileNotFoundError:
    if action != "legacy":
        sys.exit("No se encontró el directorio del marcador de AIDEX. Se conservan los datos.")
except (OSError, ValueError) as error:
    sys.exit(f"No se pudo comprobar el marcador de AIDEX: {error}. Se conservan los datos.")
PY
}
