#!/usr/bin/env bash
# Remove a DigitalOcean block storage volume's /etc/fstab entry and unmount it
# if currently mounted. Safe to run repeatedly (idempotent).
#
# Usage:
#   ./unmount.sh <volume_name>
#
# Examples:
#   ./unmount.sh dev-data
#   ssh root@203.0.113.10 bash -s -- dev-data < pkg/volume/unmount.sh

set -euo pipefail

if [ "$#" -ne 1 ]; then
  echo "usage: $0 <volume_name>" >&2
  exit 1
fi

VOLUME_NAME="$1"

if [ -z "$VOLUME_NAME" ]; then
  echo "error: volume_name must not be empty" >&2
  exit 1
fi

MOUNT_POINT="/mnt/${VOLUME_NAME}"
FSTAB="/etc/fstab"

if [ -f "$FSTAB" ] && awk -v mnt="$MOUNT_POINT" '
  !/^[[:space:]]*#/ && $2 == mnt { found = 1; exit }
  END { exit !found }
' "$FSTAB"; then
  TMP_FSTAB="$(mktemp "${FSTAB}.XXXXXX")"
  trap 'rm -f "$TMP_FSTAB"' EXIT
  awk -v mnt="$MOUNT_POINT" '/^[[:space:]]*#/ || $2 != mnt' "$FSTAB" > "$TMP_FSTAB"
  chmod --reference="$FSTAB" "$TMP_FSTAB" 2>/dev/null || chmod 644 "$TMP_FSTAB"
  mv "$TMP_FSTAB" "$FSTAB"
  trap - EXIT
fi

if mountpoint -q "$MOUNT_POINT"; then
  umount "$MOUNT_POINT"
fi
