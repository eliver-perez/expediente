#!/usr/bin/env python3
"""Record AIDEX installer provenance and verify OpenSSH-signed manifests."""

import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import tarfile
import tempfile


SCHEMA = "aidex-release-v1"
NAMESPACE = "aidex-release"
SIGNER = "aidex-publication"


def sha256(path):
    with path.open("rb") as source:
        return stream_sha256(source)


def stream_sha256(source):
    digest = hashlib.sha256()
    for block in iter(lambda: source.read(1024 * 1024), b""):
        digest.update(block)
    return digest.hexdigest()


def artifact_record(path, system, architecture, tools, dependencies):
    return {
        "name": path.name,
        "platform": system,
        "architecture": architecture,
        "sha256": sha256(path),
        "tools": tools,
        "dependencies": dependencies,
    }


def write_manifest(path, manifest):
    with path.open("x", encoding="utf-8", newline="\n") as output:
        json.dump(manifest, output, indent=2, sort_keys=True)
        output.write("\n")


def select_artifact(manifest, name):
    if manifest["schema"] != SCHEMA:
        raise ValueError("Formato de manifiesto desconocido")
    matches = [record for record in manifest["artifacts"] if record["name"] == name]
    if len(matches) != 1:
        raise ValueError(f"El manifiesto debe identificar un solo artefacto llamado {name}")
    return matches[0]


def verify_signature(document, signature, public_key):
    key = public_key.read_text(encoding="ascii").split()
    if len(key) < 2 or key[0] != "ssh-ed25519" or not re.fullmatch(r"[A-Za-z0-9+/]+={0,2}", key[1]):
        raise ValueError("Se requiere la clave pública Ed25519 de publicación en formato OpenSSH")
    with tempfile.TemporaryDirectory(prefix="aidex-signers-") as directory:
        allowed = Path(directory) / "allowed_signers"
        allowed.write_text(f'{SIGNER} namespaces="{NAMESPACE}" {key[0]} {key[1]}\n', encoding="ascii")
        subprocess.run(
            ["ssh-keygen", "-Y", "verify", "-f", str(allowed), "-I", SIGNER,
             "-n", NAMESPACE, "-s", str(signature)],
            input=document, check=True,
        )


def verify(args):
    document = args.manifest.read_bytes()
    verify_signature(document, args.signature, args.public_key)
    manifest = json.loads(document)
    if manifest["version"] != args.version or manifest["commit"] != args.commit:
        raise ValueError("La versión o el commit difieren de los esperados")
    record = select_artifact(manifest, args.artifact.name)
    if (record["platform"], record["architecture"]) != (args.platform, args.architecture):
        raise ValueError("La plataforma o la arquitectura difieren de las esperadas")
    if sha256(args.artifact) != record["sha256"]:
        raise ValueError(f"SHA-256 incorrecto para {args.artifact.name}")
    print(f"Verificado {args.artifact.name} · AIDEX {args.version} · {args.commit}")


def bundle(args):
    manifest = json.loads(args.manifest.read_bytes())
    installer = select_artifact(manifest, args.deb)
    if installer["platform"] != "ubuntu" or not args.deb.endswith(".deb"):
        raise ValueError("Se requiere el DEB de Ubuntu registrado por el constructor")
    if any(record["name"] == args.archive.name for record in manifest["artifacts"]):
        raise ValueError("Ya existe un artefacto con el nombre del bundle")
    with tarfile.open(args.archive, "r:gz") as archive:
        files = {}
        for member in archive.getmembers():
            name = member.name.removeprefix("./")
            if member.isdir():
                if name not in (".", "repository"):
                    raise ValueError(f"Directorio inesperado en el bundle: {name}")
                continue
            if (not member.isfile() or name in files or
                    not re.fullmatch(r"(Packages|SHA256SUMS|install\.sh|repository/[A-Za-z0-9_.+%~:-]+\.deb)", name)):
                raise ValueError(f"Entrada inesperada en el bundle: {name}")
            files[name] = member
        expected = f"repository/{args.deb}"
        if (not {"Packages", "SHA256SUMS", "install.sh", expected} <= files.keys() or
                [name for name in files if name.startswith("repository/aidex_")] != [expected]):
            raise ValueError("El bundle debe contener los índices, el instalador y un solo DEB de AIDEX")
        with archive.extractfile(files[expected]) as embedded:
            if stream_sha256(embedded) != installer["sha256"]:
                raise ValueError("El DEB del bundle difiere del DEB registrado")
    dependencies = dict(installer["dependencies"])
    dependencies["ubuntu_offline_debs"] = sorted(name.split("/")[1] for name in files if name.startswith("repository/"))
    manifest["artifacts"].append(artifact_record(
        args.archive, "ubuntu", installer["architecture"], installer["tools"], dependencies,
    ))
    write_manifest(args.output, manifest)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    verification = commands.add_parser("verify", help="verify a signed manifest and an installer or bundle")
    verification.add_argument("--manifest", required=True, type=Path)
    verification.add_argument("--signature", required=True, type=Path)
    verification.add_argument("--public-key", required=True, type=Path)
    verification.add_argument("--version", required=True)
    verification.add_argument("--commit", required=True)
    verification.add_argument("--platform", required=True, choices=["macos", "windows", "ubuntu"])
    verification.add_argument("--architecture", required=True, choices=["amd64", "arm64"])
    verification.add_argument("artifact", type=Path)
    offline = commands.add_parser("bundle", help="add an Ubuntu offline archive before signing")
    offline.add_argument("--manifest", required=True, type=Path)
    offline.add_argument("--output", required=True, type=Path)
    offline.add_argument("--deb", required=True)
    offline.add_argument("archive", type=Path)
    args = parser.parse_args()
    try:
        (verify if args.command == "verify" else bundle)(args)
    except (KeyError, OSError, ValueError, subprocess.CalledProcessError, tarfile.TarError) as error:
        parser.exit(1, f"{error}\n")


if __name__ == "__main__":
    main()
