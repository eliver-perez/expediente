"""Build AIDEX's private PostgreSQL runtime for Ubuntu 24.04."""
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys
from tempfile import TemporaryDirectory

from postgresql_source import VERSION, source_archive, source_notice

PREFIX = Path("/usr/lib/aidex/tools/postgresql")
MACHINES = {"amd64": ("x86_64", 62), "arm64": ("aarch64", 183)}
SYSTEM_DEPENDENCIES = "libc6 (>= 2.39), libreadline8t64, zlib1g"
SYSTEM_LIBRARIES = {"libc.so.6", "libm.so.6", "libreadline.so.8", "libtinfo.so.6", "libz.so.1"}
PROGRAMS = ("initdb", "pg_ctl", "pg_isready", "postgres", "psql")


def native_ubuntu(architecture):
    if sys.platform != "linux" or platform.machine() != MACHINES[architecture][0]:
        return False
    release = platform.freedesktop_os_release()
    return release.get("ID") == "ubuntu" and release.get("VERSION_ID") == "24.04"


def run(*args, **kwargs):
    return subprocess.run([str(arg) for arg in args], check=True, timeout=1200, **kwargs)


def verify_runtime(runtime, architecture):
    loader = {"amd64": "ld-linux-x86-64.so.2", "arm64": "ld-linux-aarch64.so.1"}[architecture]
    for binary in sorted(list((runtime / "bin").iterdir()) + list((runtime / "lib").glob("*.so*"))):
        with binary.open("rb") as file:
            header = file.read(20)
        if header[:6] != b"\x7fELF\x02\x01" or int.from_bytes(header[18:20], "little") != MACHINES[architecture][1]:
            raise RuntimeError(f"Wrong PostgreSQL ELF architecture: {binary}")
        linked = run("ldd", binary, capture_output=True, text=True).stdout
        if binary.parent.name == "lib" and linked.strip() == "statically linked":
            continue  # Some backend modules have no dynamic dependencies.
        for line in linked.splitlines():
            fields = line.split()
            if not fields:
                continue
            name = Path(fields[0]).name
            if name in {"linux-vdso.so.1", loader}:
                continue
            if len(fields) < 4 or fields[1] != "=>" or not Path(fields[2]).is_file():
                raise RuntimeError(f"Unresolved dependency in {binary.name}: {line.strip()}")
            if name == "libpq.so.5" and Path(fields[2]).resolve() == runtime / "lib" / name:
                continue
            if name not in SYSTEM_LIBRARIES:
                raise RuntimeError(f"Unexpected dependency in {binary.name}: {line.strip()}")
    for path in ("lib/unaccent.so", "lib/plpgsql.so", "lib/libpq.so.5", "share/extension/unaccent.control",
                 "share/extension/unaccent--1.1.sql", "share/tsearch_data/unaccent.rules", "share/postgres.bki"):
        if not (runtime / path).is_file():
            raise RuntimeError(f"Incomplete PostgreSQL runtime: missing {path}")


def compile_runtime(archive, output, architecture):
    if not native_ubuntu(architecture):
        raise RuntimeError(f"PostgreSQL build requires Ubuntu 24.04 {architecture}")
    with TemporaryDirectory(prefix="aidex-postgresql-") as directory:
        work = Path(directory)
        archive = source_archive(archive, work)
        run("tar", "-xf", archive, "-C", work)
        source = work / f"postgresql-{VERSION}"
        stage = work / "stage"
        installed = stage / PREFIX.relative_to("/")
        environment = dict(os.environ, LC_ALL="C", CFLAGS="-O2")
        for variable in ("MAKEFLAGS", "MAKELEVEL", "MFLAGS"):
            environment.pop(variable, None)
        jobs = min(len(os.sched_getaffinity(0)), 8)
        with (work / "build.log").open("w+") as log:
            try:
                for command in [
                    ("./configure", f"--prefix={PREFIX}", "--without-icu", "--disable-rpath"),
                    ("make", "-s", f"-j{jobs}", "all"),
                    ("make", "-s", "install", f"DESTDIR={stage}"),
                    ("make", "-s", "-C", "contrib/unaccent", "install", f"DESTDIR={stage}"),
                ]:
                    run(*command, cwd=source, env=environment, stdout=log, stderr=subprocess.STDOUT)
            except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
                log.seek(0, os.SEEK_END)
                log.seek(max(0, log.tell() - 7000))
                print(log.read(), file=sys.stderr)
                raise
        runtime = output / "runtime"
        (runtime / "bin").mkdir(parents=True)
        (runtime / "lib").mkdir()
        for name in PROGRAMS:
            shutil.copy2(installed / "bin" / name, runtime / "bin")
        for library in sorted((installed / "lib").glob("*.so")):
            if not library.is_symlink():
                shutil.copy2(library, runtime / "lib")
        shutil.copy2(installed / "lib/libpq.so.5", runtime / "lib/libpq.so.5")
        shutil.copytree(installed / "share", runtime / "share")
        for directory, search_path in (("bin", "$ORIGIN/../lib"), ("lib", "$ORIGIN")):
            binaries = sorted((runtime / directory).iterdir())
            run("strip", "--strip-unneeded", *binaries)
            for binary in binaries:
                if "libpq.so.5" in run("patchelf", "--print-needed", binary, capture_output=True, text=True).stdout.splitlines():
                    run("patchelf", "--set-rpath", search_path, binary)
        verify_runtime(runtime, architecture)
        source_notice(source, output / "license")
        tools = {
            "ubuntu": platform.freedesktop_os_release()["PRETTY_NAME"],
            "cc": run("cc", "--version", capture_output=True, text=True).stdout.splitlines()[0],
            "build_packages": run("dpkg-query", "-W", "-f", "${binary:Package}=${Version}\n",
                                  "bison", "flex", "make", "patchelf", "libc6-dev",
                                  "libreadline-dev", "zlib1g-dev", capture_output=True,
                                  text=True).stdout.splitlines(),
        }
        (output / "build-tools.json").write_text(json.dumps(tools), encoding="utf-8")
    print(f"PostgreSQL {VERSION} for Ubuntu 24.04 {architecture}: ELF runtime and dependencies verified")


def build_postgresql(archive, runtime, docs, work, architecture):
    output = work / "postgresql"
    output.mkdir()
    if native_ubuntu(architecture):
        compile_runtime(archive, output, architecture)
    else:
        if not shutil.which("docker"):
            raise RuntimeError(f"Install Docker or build on Ubuntu 24.04 {architecture}")
        scripts = Path(__file__).resolve().parent
        context = scripts.parent / "packaging" / "ubuntu"
        image = f"aidex-postgresql-build:{architecture}"
        target = f"linux/{architecture}"
        run("docker", "build", "--platform", target, "-t", image, "-f", context / "postgresql.Dockerfile", context)
        container = run("docker", "create", "--network", "none", "--platform", target, image,
                        "python3", "/ubuntu_postgresql.py", "/source.tar.bz2", "/output", architecture,
                        capture_output=True, text=True).stdout.strip()
        try:
            run("docker", "cp", archive, f"{container}:/source.tar.bz2")
            for name in ("ubuntu_postgresql.py", "postgresql_source.py"):
                run("docker", "cp", scripts / name, f"{container}:/{name}")
            run("docker", "start", "-a", container)
            run("docker", "cp", f"{container}:/output/.", output)
        finally:
            run("docker", "rm", "-f", container, stdout=subprocess.DEVNULL)
    shutil.copytree(output / "runtime", runtime)
    shutil.copytree(output / "license", docs / "third-party" / "postgresql")
    return json.loads((output / "build-tools.json").read_text(encoding="utf-8"))


if __name__ == "__main__":
    archive_path, output_path, target_architecture = sys.argv[1:]
    compile_runtime(Path(archive_path), Path(output_path), target_architecture)
