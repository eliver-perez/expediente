"""Source lock and redistribution notices for the source-built PostgreSQL runtimes."""
import hashlib
import shutil
import subprocess

VERSION = "18.7"
ARCHIVE = f"postgresql-{VERSION}.tar.bz2"
SOURCE = f"https://ftp.postgresql.org/pub/source/v{VERSION}/{ARCHIVE}"
SHA256 = "441dfae4280cae3e0425e5f876f80559fb0731c140f1aae22b3e5a54d0411bfd"


def source_archive(archive, work):
    if archive is None:
        archive = work / ARCHIVE
        subprocess.run(["/usr/bin/curl", "--fail", "--location", "--silent", "--show-error",
                        "--output", str(archive), SOURCE], check=True, timeout=600)
    if hashlib.sha256(archive.read_bytes()).hexdigest() != SHA256:
        raise RuntimeError(f"Source archive differs from the pinned PostgreSQL {VERSION} SHA-256")
    return archive.resolve()


def source_notice(source, destination):
    destination.mkdir(parents=True)
    shutil.copy2(source / "COPYRIGHT", destination / "COPYRIGHT.txt")
    (destination / "source.txt").write_text(f"{SOURCE}\nSHA-256 {SHA256}\n", encoding="utf-8")
