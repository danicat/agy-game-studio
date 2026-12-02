#!/usr/bin/env bash
# Copyright 2026 Google LLC
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

set -euo pipefail

REPO="danicat/agy-game-studio"
VERSION=""
TARGET_DIR="${HOME}/.gemini/config/plugins/agy-game-studio"

usage() {
  cat <<EOF
Install agy-game-studio plugin from GitHub Releases.

Usage:
  install.sh [--version <tag>] [--dir <path>]

Options:
  --version <tag>  Release tag to install (defaults to latest GitHub release)
  --dir <path>     Target plugin directory (default: ${TARGET_DIR})
  -h, --help       Show this help message
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --version)
      [ $# -ge 2 ] || { echo "ERROR: --version requires an argument" >&2; exit 1; }
      VERSION="$2"
      shift 2
      ;;
    --dir)
      [ $# -ge 2 ] || { echo "ERROR: --dir requires an argument" >&2; exit 1; }
      TARGET_DIR="$2"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "ERROR: Unknown argument: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

for cmd in curl tar; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "ERROR: Required command '$cmd' not found in PATH." >&2
    exit 1
  fi
done

UNAME_S="$(uname -s)"
UNAME_M="$(uname -m)"

case "$UNAME_S" in
  Darwin) OS="darwin" ;;
  Linux)  OS="linux" ;;
  *)
    echo "ERROR: Unsupported OS '$UNAME_S'. Supported: macOS (darwin) and Linux. Windows users can download the .zip archive from GitHub Releases." >&2
    exit 1
    ;;
esac

case "$UNAME_M" in
  arm64|aarch64) ARCH="arm64" ;;
  x86_64|amd64)  ARCH="amd64" ;;
  *)
    echo "ERROR: Unsupported architecture '$UNAME_M'. Supported: arm64, amd64." >&2
    exit 1
    ;;
esac

if [ -z "$VERSION" ]; then
  API_URL="https://api.github.com/repos/${REPO}/releases/latest"
  VERSION="$(curl -fsSL "$API_URL" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
  if [ -z "$VERSION" ]; then
    echo "ERROR: Failed to resolve latest release tag from ${API_URL}." >&2
    exit 1
  fi
fi

ARCHIVE_VER="${VERSION#v}"
ARCHIVE_NAME="agy-game-studio_${ARCHIVE_VER}_${OS}_${ARCH}.tar.gz"
BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

echo "Downloading ${ARCHIVE_NAME} (${VERSION})..."
curl -fsSL -o "${TMP_DIR}/${ARCHIVE_NAME}" "${BASE_URL}/${ARCHIVE_NAME}"
curl -fsSL -o "${TMP_DIR}/checksums.txt" "${BASE_URL}/checksums.txt"

EXPECTED_SHA="$(awk -v name="$ARCHIVE_NAME" '$2 == name { print $1 }' "${TMP_DIR}/checksums.txt")"
if [ -z "$EXPECTED_SHA" ]; then
  echo "ERROR: Checksum entry for '${ARCHIVE_NAME}' not found in checksums.txt." >&2
  exit 1
fi

if command -v shasum >/dev/null 2>&1; then
  ACTUAL_SHA="$(shasum -a 256 "${TMP_DIR}/${ARCHIVE_NAME}" | awk '{print $1}')"
elif command -v sha256sum >/dev/null 2>&1; then
  ACTUAL_SHA="$(sha256sum "${TMP_DIR}/${ARCHIVE_NAME}" | awk '{print $1}')"
else
  echo "ERROR: Neither shasum nor sha256sum is installed; cannot verify download integrity." >&2
  exit 1
fi

if [ "$ACTUAL_SHA" != "$EXPECTED_SHA" ]; then
  echo "ERROR: SHA-256 mismatch for ${ARCHIVE_NAME} (expected ${EXPECTED_SHA}, got ${ACTUAL_SHA})." >&2
  exit 1
fi

STAGE_DIR="${TMP_DIR}/stage"
mkdir -p "$STAGE_DIR"
tar -xzf "${TMP_DIR}/${ARCHIVE_NAME}" -C "$STAGE_DIR"

if [ ! -f "${STAGE_DIR}/bin/agy-game-studio-mcp" ]; then
  echo "ERROR: Extracted archive is missing bin/agy-game-studio-mcp." >&2
  exit 1
fi
chmod +x "${STAGE_DIR}/bin/agy-game-studio-mcp"

mkdir -p "$(dirname "$TARGET_DIR")"
if [ -L "$TARGET_DIR" ]; then
  rm -f "$TARGET_DIR"
elif [ -d "$TARGET_DIR" ]; then
  rm -rf "$TARGET_DIR"
fi
mv "$STAGE_DIR" "$TARGET_DIR"

echo "Installed agy-game-studio ${VERSION} (${OS}/${ARCH}) to ${TARGET_DIR}."
