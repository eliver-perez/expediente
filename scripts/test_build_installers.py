import codecs
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

import build_installers as builder
import release_manifest


class WindowsTemplateTests(unittest.TestCase):
    def test_template_accepts_bom_and_bomless_sources_without_duplicating_bom(self):
        text = '#Requires -Version 5.1\nparam([string]$Action)\n# Configuración @VERSION@\n'
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for encoding in ('utf-8', 'utf-8-sig'):
                with self.subTest(encoding=encoding):
                    source, target = root / 'source.ps1', root / 'payload/manage.ps1'
                    source.write_text(text, encoding=encoding)
                    builder.copy(source, target, template=True)
                    expected = codecs.BOM_UTF8 + text.replace('@VERSION@', builder.VERSION).encode('utf-8')
                    self.assertEqual(target.read_bytes(), expected)

    def test_actual_manage_script_preserves_header_and_spanish_text(self):
        with tempfile.TemporaryDirectory() as directory:
            source = builder.ROOT / 'packaging/windows/manage.ps1'
            target = Path(directory) / 'manage.ps1'
            builder.copy(source, target, template=True)
            expected = source.read_text(encoding='utf-8-sig').replace('@VERSION@', builder.VERSION)
            self.assertEqual(target.read_bytes(), codecs.BOM_UTF8 + expected.encode('utf-8'))
            self.assertTrue(target.read_text(encoding='utf-8-sig').startswith('#Requires -Version 5.1\nparam('))
            self.assertIn('Configuración', target.read_text(encoding='utf-8-sig'))

    def test_non_powershell_templates_remain_bomless(self):
        with tempfile.TemporaryDirectory() as directory:
            source, target = Path(directory) / 'source', Path(directory) / 'preinst'
            source.write_text('#!/bin/sh\n# @VERSION@\n', encoding='utf-8')
            builder.copy(source, target, mode=0o755, template=True)
            self.assertTrue(target.read_bytes().startswith(b'#!/bin/sh\n'))
            self.assertEqual(target.stat().st_mode & 0o777, 0o755)


class WindowsParserTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.engine = os.environ.get('AIDEX_TEST_POWERSHELL') or shutil.which('powershell.exe') or shutil.which('pwsh')
        if not cls.engine:
            raise unittest.SkipTest('PowerShell is required for parser tests')

    def check_payload(self, transform=lambda content: content):
        with tempfile.TemporaryDirectory() as directory:
            target = Path(directory) / 'manage.ps1'
            builder.copy(builder.ROOT / 'packaging/windows/manage.ps1', target, template=True)
            target.write_bytes(transform(target.read_bytes()))
            return subprocess.run([self.engine, '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass',
                                   '-File', str(builder.ROOT / 'scripts/check_windows_script.ps1'), '-Path', str(target)],
                                  capture_output=True, text=True, timeout=30)

    def test_actual_payload_parses_and_has_installer_parameters(self):
        result = self.check_payload()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn('syntax and parameters OK', result.stdout)

    def test_rejects_original_double_bom_regression(self):
        result = self.check_payload(lambda content: codecs.BOM_UTF8 + content)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('Duplicate UTF-8 BOM', result.stdout + result.stderr)

    def test_rejects_syntax_errors(self):
        result = self.check_payload(lambda content: content + b'\nif (\n')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('Invalid PowerShell installer payload', result.stdout + result.stderr)

    def test_rejects_missing_parameter_contract(self):
        result = self.check_payload(lambda content: content.replace(b'$PreflightBinary', b'$DifferentParameter'))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('Missing installer parameter', result.stdout + result.stderr)


@unittest.skipUnless(shutil.which("ssh-keygen"), "OpenSSH is required for publication signature tests")
class ReleaseManifestTests(unittest.TestCase):
    def test_verifier_requires_authentic_metadata_and_matching_package(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            artifact = root / "aidex_1.0.0_arm64.deb"
            artifact.write_bytes(b"AIDEX specimen")
            manifest = root / "release-manifest.json"
            revision = "a" * 40
            release_manifest.write_manifest(manifest, {
                "schema": release_manifest.SCHEMA,
                "version": "1.0.0",
                "commit": revision,
                "artifacts": [release_manifest.artifact_record(artifact, "ubuntu", "arm64", {}, {})],
            })
            key = root / "publication"
            wrong_key = root / "other"
            for identity in (key, wrong_key):
                subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", str(identity)], check=True)
            subprocess.run(["ssh-keygen", "-Y", "sign", "-f", str(key), "-n", "aidex-release", str(manifest)],
                           check=True, capture_output=True)
            signature = manifest.with_suffix(".json.sig")
            command = [
                sys.executable, str(builder.ROOT / "scripts/release_manifest.py"), "verify",
                "--manifest", str(manifest), "--signature", str(signature),
                "--public-key", str(key.with_suffix(".pub")), "--version", "1.0.0",
                "--commit", revision, "--platform", "ubuntu", "--architecture", "arm64", str(artifact),
            ]

            def verify():
                return subprocess.run(command, capture_output=True, text=True, timeout=20)

            result = verify()
            self.assertEqual(result.returncode, 0, result.stderr)
            for option, value in (("--public-key", str(wrong_key.with_suffix(".pub"))),
                                  ("--commit", "b" * 40), ("--architecture", "amd64")):
                with self.subTest(option=option):
                    index = command.index(option) + 1
                    original = command[index]
                    command[index] = value
                    self.assertNotEqual(verify().returncode, 0)
                    command[index] = original
            original_document = manifest.read_bytes()
            manifest.write_bytes(original_document + b" ")
            self.assertNotEqual(verify().returncode, 0)
            manifest.write_bytes(original_document)
            artifact.write_bytes(b"Different specimen")
            result = verify()
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("SHA-256 incorrecto", result.stderr)


if __name__ == '__main__':
    unittest.main()
