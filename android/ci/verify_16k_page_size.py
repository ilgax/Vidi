#!/usr/bin/env python3
"""Verify Android 16 KB page-size compatibility for a built APK or AAB."""

from __future__ import annotations

import argparse
import os
import secrets
import shutil
import subprocess
import sys
import tempfile
import zipfile
from collections.abc import Iterable, Sequence
from pathlib import Path

PAGE_ALIGNMENT_16K = 0x4000


class VerificationError(RuntimeError):
    """A concise, non-secret artifact verification failure."""


def native_library_entries(names: Iterable[str]) -> list[str]:
    """Return bundle/APK entries containing native shared libraries."""
    return sorted(
        name
        for name in names
        if name.lower().endswith(".so") and "lib" in Path(name).parts[:-1]
    )


def archive_native_library_entries(archive: Path) -> list[str]:
    try:
        with zipfile.ZipFile(archive) as bundle:
            return native_library_entries(info.filename for info in bundle.infolist())
    except (OSError, zipfile.BadZipFile) as error:
        raise VerificationError(f"cannot inspect archive {archive.name}") from error


def parse_load_alignments(readelf_output: str) -> list[int]:
    """Parse the final alignment column from every ELF LOAD program header."""
    alignments: list[int] = []
    for line in readelf_output.splitlines():
        if not line.lstrip().startswith("LOAD"):
            continue
        value = line.split()[-1]
        try:
            if value.lower().startswith("0x"):
                alignment = int(value, 16)
            elif value.startswith("2**"):
                alignment = 1 << int(value[3:])
            else:
                alignment = int(value, 0)
        except ValueError as error:
            raise VerificationError("ELF LOAD alignment could not be parsed") from error
        alignments.append(alignment)
    if not alignments:
        raise VerificationError("ELF contains no LOAD program headers")
    return alignments


def _run(command: Sequence[str], label: str) -> subprocess.CompletedProcess[str]:
    try:
        result = subprocess.run(
            list(command),
            check=False,
            capture_output=True,
            text=True,
        )
    except OSError as error:
        raise VerificationError(f"{label} could not be started") from error
    if result.returncode != 0:
        raise VerificationError(f"{label} failed")
    return result


def _first_file(paths: Iterable[Path]) -> Path | None:
    for path in paths:
        if path.is_file():
            return path
    return None


def _sdk_roots() -> list[Path]:
    roots: list[Path] = []
    for variable in ("ANDROID_HOME", "ANDROID_SDK_ROOT"):
        value = os.environ.get(variable)
        if value:
            roots.append(Path(value))
    return list(dict.fromkeys(roots))


def find_zipalign(explicit: str | None) -> Path:
    if explicit:
        candidate = Path(explicit)
        if candidate.is_file():
            return candidate
        raise VerificationError("requested zipalign tool does not exist")

    for name in ("zipalign", "zipalign.exe"):
        found = shutil.which(name)
        if found:
            return Path(found)
    for sdk in _sdk_roots():
        build_tools = sdk / "build-tools"
        versions = (
            sorted(
                (path for path in build_tools.iterdir() if path.is_dir()),
                reverse=True,
            )
            if build_tools.is_dir()
            else []
        )
        candidate = _first_file(version / "zipalign" for version in versions)
        if candidate is None:
            candidate = _first_file(version / "zipalign.exe" for version in versions)
        if candidate is not None:
            return candidate
    raise VerificationError("zipalign is required when native libraries are present")


def find_readelf(explicit: str | None) -> Path:
    if explicit:
        candidate = Path(explicit)
        if candidate.is_file():
            return candidate
        raise VerificationError("requested ELF inspection tool does not exist")

    for name in (
        "llvm-readelf",
        "llvm-readelf.exe",
        "readelf",
        "readelf.exe",
        "llvm-objdump",
        "llvm-objdump.exe",
    ):
        found = shutil.which(name)
        if found:
            return Path(found)

    ndk_roots: list[Path] = []
    for variable in ("ANDROID_NDK_HOME", "ANDROID_NDK_ROOT"):
        value = os.environ.get(variable)
        if value:
            ndk_roots.append(Path(value))
    for sdk in _sdk_roots():
        ndk_dir = sdk / "ndk"
        if ndk_dir.is_dir():
            ndk_roots.extend(
                sorted(
                    (path for path in ndk_dir.iterdir() if path.is_dir()), reverse=True
                )
            )
        ndk_roots.append(sdk / "ndk-bundle")

    for ndk in dict.fromkeys(ndk_roots):
        candidates = sorted(
            (
                *ndk.glob("toolchains/llvm/prebuilt/*/bin/llvm-readelf"),
                *ndk.glob("toolchains/llvm/prebuilt/*/bin/llvm-readelf.exe"),
                *ndk.glob("toolchains/llvm/prebuilt/*/bin/llvm-objdump"),
                *ndk.glob("toolchains/llvm/prebuilt/*/bin/llvm-objdump.exe"),
            ),
            key=str,
        )
        candidate = _first_file(candidates)
        if candidate is not None:
            return candidate

    program_files = os.environ.get("ProgramFiles")
    if program_files:
        candidate = _first_file(
            Path(program_files) / "LLVM" / "bin" / name
            for name in ("llvm-readelf.exe", "llvm-objdump.exe")
        )
        if candidate is not None:
            return candidate
    raise VerificationError(
        "an ELF inspection tool is required when native libraries are present"
    )


def find_java(explicit: str | None, name: str) -> Path:
    if explicit:
        candidate = Path(explicit)
        if candidate.is_file():
            return candidate
        raise VerificationError(f"requested {name} tool does not exist")
    java_home = os.environ.get("JAVA_HOME")
    if java_home:
        candidate = (
            Path(java_home) / "bin" / (name + (".exe" if os.name == "nt" else ""))
        )
        if candidate.is_file():
            return candidate
    found = shutil.which(name)
    if found:
        return Path(found)
    raise VerificationError(f"{name} is required for AAB verification")


def _verify_bundle_alignment(bundletool: Path, java: Path, aab: Path) -> None:
    config = _run(
        [str(java), "-jar", str(bundletool), "dump", "config", f"--bundle={aab}"],
        "bundletool configuration inspection",
    ).stdout
    if "PAGE_ALIGNMENT_16K" not in config:
        raise VerificationError(
            "AAB bundle configuration does not declare PAGE_ALIGNMENT_16K"
        )


def _build_universal_apk(bundletool: Path, java: Path, aab: Path, output: Path) -> None:
    keystore = output.with_suffix(".jks")
    keytool_name = "keytool.exe" if os.name == "nt" else "keytool"
    keytool = java.with_name(keytool_name)
    if not keytool.is_file():
        keytool = find_java(None, "keytool")
    verification_password = secrets.token_urlsafe(32)
    _run(
        [
            str(keytool),
            "-genkeypair",
            "-keystore",
            str(keystore),
            "-storetype",
            "JKS",
            "-storepass",
            verification_password,
            "-keypass",
            verification_password,
            "-alias",
            "verification",
            "-keyalg",
            "RSA",
            "-keysize",
            "2048",
            "-validity",
            "1",
            "-dname",
            "CN=Vidi 16KB verification",
        ],
        "temporary verification keystore creation",
    )
    apks = output.with_suffix(".apks")
    _run(
        [
            str(java),
            "-jar",
            str(bundletool),
            "build-apks",
            f"--bundle={aab}",
            f"--output={apks}",
            "--mode=universal",
            f"--ks={keystore}",
            f"--ks-pass=pass:{verification_password}",
            "--ks-key-alias=verification",
            f"--key-pass=pass:{verification_password}",
        ],
        "bundletool universal APK generation",
    )
    try:
        with zipfile.ZipFile(apks) as apk_set:
            apk_set.extract("universal.apk", output.parent)
    except (OSError, zipfile.BadZipFile, KeyError) as error:
        raise VerificationError(
            "bundletool output did not contain universal.apk"
        ) from error


def _verify_zip_alignment(zipalign: Path, apk: Path) -> None:
    _run(
        [str(zipalign), "-c", "-P", "16", "-v", "4", str(apk)],
        "16 KB APK zip alignment check",
    )


def _verify_elf_alignment(readelf: Path, apk: Path) -> None:
    with (
        zipfile.ZipFile(apk) as archive,
        tempfile.TemporaryDirectory(prefix="vidi-16k-elf-") as temp,
    ):
        temp_dir = Path(temp)
        entries = native_library_entries(info.filename for info in archive.infolist())
        if not entries:
            raise VerificationError("universal APK contains no native libraries")
        for entry in entries:
            extracted = temp_dir / Path(entry).name
            extracted.write_bytes(archive.read(entry))
            tool_name = readelf.name.lower()
            elf_arguments = ["-p"] if "objdump" in tool_name else ["-lW"]
            output = _run(
                [str(readelf), *elf_arguments, str(extracted)],
                f"ELF inspection for {entry}",
            ).stdout
            alignments = parse_load_alignments(output)
            if any(alignment < PAGE_ALIGNMENT_16K for alignment in alignments):
                values = ", ".join(f"0x{alignment:x}" for alignment in alignments)
                raise VerificationError(
                    f"{entry} has LOAD alignment below 16 KB ({values})"
                )
            print(f"ELF OK: {entry} LOAD alignment >= 0x{PAGE_ALIGNMENT_16K:x}")


def verify_artifact(
    artifact: Path,
    bundletool: Path | None,
    java: Path | None,
    zipalign: str | None,
    readelf: str | None,
) -> None:
    if not artifact.is_file():
        raise VerificationError(f"artifact does not exist: {artifact}")
    if artifact.suffix.lower() not in {".apk", ".aab"}:
        raise VerificationError("artifact must be an APK or AAB")

    native_entries = archive_native_library_entries(artifact)
    if not native_entries:
        print(
            f"16 KB verification: no native ELF shared libraries found in {artifact.name}; "
            "native compatibility check not required."
        )
        return

    abis = sorted(
        {
            Path(entry).parts[Path(entry).parts.index("lib") + 1]
            for entry in native_entries
        }
    )
    print(
        f"16 KB verification: found {len(native_entries)} native libraries (ABIs: {', '.join(abis)})"
    )

    apk = artifact
    with tempfile.TemporaryDirectory(prefix="vidi-16k-") as temp:
        temp_dir = Path(temp)
        if artifact.suffix.lower() == ".aab":
            if bundletool is None or not bundletool.is_file():
                raise VerificationError(
                    "bundletool is required for native AAB verification"
                )
            java_path = java or find_java(None, "java")
            _verify_bundle_alignment(bundletool, java_path, artifact)
            universal_apk = temp_dir / "universal.apk"
            _build_universal_apk(bundletool, java_path, artifact, universal_apk)
            apk = universal_apk

        zipalign_path = find_zipalign(zipalign)
        readelf_path = find_readelf(readelf)
        _verify_zip_alignment(zipalign_path, apk)
        print("ZIPALIGN OK: APK passes -P 16 alignment verification")
        _verify_elf_alignment(readelf_path, apk)

    print("16 KB verification: passed")


def _parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("artifact", type=Path, help="final APK or AAB to inspect")
    parser.add_argument(
        "--bundletool", type=Path, help="pinned bundletool JAR for native AABs"
    )
    parser.add_argument("--java", help="java executable used for bundletool")
    parser.add_argument("--zipalign", help="zipalign executable")
    parser.add_argument("--readelf", help="llvm-readelf or readelf executable")
    return parser


def main(argv: Sequence[str] | None = None) -> int:
    args = _parser().parse_args(argv)
    try:
        verify_artifact(
            args.artifact,
            args.bundletool,
            Path(args.java) if args.java else None,
            args.zipalign,
            args.readelf,
        )
    except VerificationError as error:
        print(f"16 KB verification failed: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
