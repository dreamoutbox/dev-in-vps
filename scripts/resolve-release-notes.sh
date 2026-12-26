#!/bin/sh
# Resolve release notes file for a given git tag (or GITHUB_REF_NAME in CI).
# Uses release-notes/<tag>.md when present and disables auto-generated notes;
# otherwise falls back to generate_release_notes=true.
#
# Usage:
#   ./scripts/resolve-release-notes.sh [tag]
#
# Examples:
#   ./scripts/resolve-release-notes.sh v1.6.0
#   GITHUB_REF_NAME=v1.6.0 ./scripts/resolve-release-notes.sh
#   GITHUB_REF_NAME=v1.6.0 GITHUB_OUTPUT=/tmp/gh-out ./scripts/resolve-release-notes.sh

set -eu

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

TAG="${1:-${GITHUB_REF_NAME:-}}"
if [ -z "${TAG}" ]; then
	echo "error: tag argument or GITHUB_REF_NAME is required" >&2
	exit 1
fi

REL_NOTES_PATH="release-notes/${TAG}.md"
if [ -f "${PROJECT_ROOT}/${REL_NOTES_PATH}" ]; then
	BODY_PATH="${REL_NOTES_PATH}"
	GEN_NOTES="false"
	NOTE_MSG="Using release notes from ${REL_NOTES_PATH}"
else
	BODY_PATH=""
	GEN_NOTES="true"
	NOTE_MSG="No release notes found at ${REL_NOTES_PATH}; falling back to generated release notes"
fi

if [ -n "${GITHUB_OUTPUT:-}" ]; then
	{
		echo "body_path=${BODY_PATH}"
		echo "generate_release_notes=${GEN_NOTES}"
	} >> "${GITHUB_OUTPUT}"
	echo "${NOTE_MSG}"
else
	echo "body_path=${BODY_PATH}"
	echo "generate_release_notes=${GEN_NOTES}"
fi
