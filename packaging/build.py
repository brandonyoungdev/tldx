#!/usr/bin/env python3
"""Build the npm and PyPI packages from a GitHub release's archives.

    python3 packaging/build.py --version 1.6.1 --assets DIR --out DIR

DIR/npm gets one directory per npm package, DIR/pypi gets one wheel per
platform. Nothing is published. Needs only the standard library.
"""

import argparse
import base64
import hashlib
import io
import json
import re
import shutil
import tarfile
import zipfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = "https://github.com/brandonyoungdev/tldx"
DESCRIPTION = "Check domain availability across many TLDs, with prefix, suffix and regex permutations"
KEYWORDS = ["domain", "domains", "tld", "rdap", "whois", "cli", "mcp"]

# (GoReleaser os, GoReleaser arch, npm os, npm cpu, wheel platform tag)
#
# macOS is tagged 13.0 because Go 1.27 binaries need it. The Linux binaries are
# static (CGO_ENABLED=0), so one wheel covers both glibc and musl.
PLATFORMS = [
    ("darwin", "amd64", "darwin", "x64", "macosx_13_0_x86_64"),
    ("darwin", "arm64", "darwin", "arm64", "macosx_13_0_arm64"),
    ("linux", "amd64", "linux", "x64", "manylinux_2_17_x86_64.manylinux2014_x86_64.musllinux_1_1_x86_64"),
    ("linux", "arm64", "linux", "arm64", "manylinux_2_17_aarch64.manylinux2014_aarch64.musllinux_1_1_aarch64"),
    ("windows", "amd64", "win32", "x64", "win_amd64"),
    ("windows", "arm64", "win32", "arm64", "win_arm64"),
]


def read_archive(assets, version, goos, goarch):
    """Return (binary, license) from a release archive, checking its checksum."""
    ext = "zip" if goos == "windows" else "tar.gz"
    name = f"tldx_{version}_{goos}_{goarch}.{ext}"
    data = (assets / name).read_bytes()

    checksums = {}
    for line in (assets / "tldx_checksums.txt").read_text().splitlines():
        digest, filename = line.split()
        checksums[filename] = digest
    if checksums.get(name) != hashlib.sha256(data).hexdigest():
        raise SystemExit(f"checksum mismatch or missing checksum: {name}")

    if ext == "zip":
        with zipfile.ZipFile(io.BytesIO(data)) as z:
            return z.read("tldx.exe"), z.read("LICENSE")
    with tarfile.open(fileobj=io.BytesIO(data)) as t:
        return t.extractfile("tldx").read(), t.extractfile("LICENSE").read()


def write(path, data, mode=0o644):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(data)
    path.chmod(mode)


def npm_manifest(name, version, **extra):
    manifest = {
        "name": name,
        "version": version,
        "description": DESCRIPTION,
        "license": "Apache-2.0",
        "homepage": f"{REPO}#readme",
        "bugs": {"url": f"{REPO}/issues"},
        # npm trusted publishing needs this to match the GitHub repository.
        "repository": {"type": "git", "url": f"git+{REPO}.git"},
        **extra,
    }
    return (json.dumps(manifest, indent=2) + "\n").encode()


def build_npm_platform(out, version, npm_os, npm_cpu, binary, license_text):
    name = f"tldx-{npm_os}-{npm_cpu}"
    exe = "tldx.exe" if npm_os == "win32" else "tldx"
    root = out / name
    write(root / "bin" / exe, binary, 0o755)
    write(root / "LICENSE", license_text)
    write(
        root / "README.md",
        f"# {name}\n\nThe {npm_os} {npm_cpu} binary for [tldx](https://www.npmjs.com/package/tldx-cli). "
        "Install `tldx-cli` instead.\n".encode(),
    )
    write(
        root / "package.json",
        npm_manifest(name, version, os=[npm_os], cpu=[npm_cpu], files=["bin"], preferUnplugged=True),
    )
    return name


def build_npm_main(out, version, platform_packages, license_text):
    # npm rejects the name "tldx" as too similar to existing packages.
    root = out / "tldx-cli"
    write(root / "bin" / "tldx.js", (HERE / "npm" / "launcher.js").read_bytes(), 0o755)
    write(root / "README.md", (HERE / "npm" / "README.md").read_bytes())
    write(root / "LICENSE", license_text)
    write(
        root / "package.json",
        npm_manifest(
            "tldx-cli",
            version,
            keywords=KEYWORDS,
            bin={"tldx": "bin/tldx.js", "tldx-cli": "bin/tldx.js"},
            files=["bin"],
            engines={"node": ">=18"},
            optionalDependencies={name: version for name in platform_packages},
        ),
    )


def build_wheel(out, version, tag, goos, binary, license_text):
    info = f"tldx_cli-{version}.dist-info"
    exe = "tldx.exe" if goos == "windows" else "tldx"
    metadata = "\n".join(
        [
            "Metadata-Version: 2.4",
            "Name: tldx-cli",
            f"Version: {version}",
            f"Summary: {DESCRIPTION}",
            "License-Expression: Apache-2.0",
            "License-File: LICENSE",
            f"Keywords: {','.join(KEYWORDS)}",
            f"Project-URL: Homepage, {REPO}",
            f"Project-URL: Issues, {REPO}/issues",
            "Requires-Python: >=3.8",
            "Description-Content-Type: text/markdown",
            "",
            (HERE / "pypi" / "README.md").read_text(),
        ]
    )
    tags = "".join(f"Tag: py3-none-{t}\n" for t in tag.split("."))
    files = [
        ("tldx_cli/__init__.py", b"", 0o644),
        ("tldx_cli/__main__.py", (HERE / "pypi" / "launcher.py").read_bytes(), 0o644),
        (f"tldx_cli/bin/{exe}", binary, 0o755),
        (f"{info}/METADATA", metadata.encode(), 0o644),
        (f"{info}/WHEEL", f"Wheel-Version: 1.0\nGenerator: tldx\nRoot-Is-Purelib: false\n{tags}".encode(), 0o644),
        (
            f"{info}/entry_points.txt",
            b"[console_scripts]\ntldx = tldx_cli.__main__:main\ntldx-cli = tldx_cli.__main__:main\n",
            0o644,
        ),
        (f"{info}/licenses/LICENSE", license_text, 0o644),
    ]
    record = "".join(
        f"{path},sha256={base64.urlsafe_b64encode(hashlib.sha256(data).digest()).rstrip(b'=').decode()},{len(data)}\n"
        for path, data, _ in files
    )
    files.append((f"{info}/RECORD", f"{record}{info}/RECORD,,\n".encode(), 0o644))

    out.mkdir(parents=True, exist_ok=True)
    with zipfile.ZipFile(out / f"tldx_cli-{version}-py3-none-{tag}.whl", "w", zipfile.ZIP_DEFLATED) as z:
        for path, data, mode in files:
            entry = zipfile.ZipInfo(path)
            entry.create_system = 3  # Unix, so installers keep the executable bit
            entry.external_attr = (0o100000 | mode) << 16
            entry.compress_type = zipfile.ZIP_DEFLATED
            z.writestr(entry, data)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--version", required=True, help="release version without the leading v")
    parser.add_argument("--assets", required=True, type=Path, help="directory holding the release's files")
    parser.add_argument("--out", required=True, type=Path)
    args = parser.parse_args()
    if not re.fullmatch(r"\d+\.\d+\.\d+", args.version):
        parser.error("--version must look like 1.6.1")

    npm, pypi = args.out / "npm", args.out / "pypi"
    for directory in (npm, pypi):
        shutil.rmtree(directory, ignore_errors=True)

    names = []
    for goos, goarch, npm_os, npm_cpu, tag in PLATFORMS:
        binary, license_text = read_archive(args.assets, args.version, goos, goarch)
        names.append(build_npm_platform(npm, args.version, npm_os, npm_cpu, binary, license_text))
        build_wheel(pypi, args.version, tag, goos, binary, license_text)
    build_npm_main(npm, args.version, names, license_text)
    print(f"built {len(names) + 1} npm packages and {len(names)} wheels in {args.out}")


if __name__ == "__main__":
    main()
