#!/usr/bin/env bash
# Format (only if unformatted), mount, and persist a DigitalOcean block storage
# volume on a Linux host. Safe to run repeatedly (idempotent).
#
# Usage:
#   ./mount.sh <volume_name> <ext4|xfs>
#
# Examples:
#   ./mount.sh dev-data ext4
#   ./mount.sh app-cache xfs
#   ssh root@203.0.113.10 bash -s -- dev-data ext4 < pkg/volume/mount.sh

set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "usage: $0 <volume_name> <ext4|xfs>" >&2
  exit 1
fi

VOLUME_NAME="$1"
REQUESTED_FS="$2"

if [ -z "$VOLUME_NAME" ]; then
  echo "error: volume_name must not be empty" >&2
  exit 1
fi

case "$REQUESTED_FS" in
  ext4|xfs)
    ;;
  *)
    echo "error: unsupported filesystem '${REQUESTED_FS}' (expected ext4 or xfs)" >&2
    exit 1
    ;;
esac

DEVICE="/dev/disk/by-id/scsi-0DO_Volume_${VOLUME_NAME}"
MOUNT_POINT="/mnt/${VOLUME_NAME}"
FSTAB="/etc/fstab"

MAX_ATTEMPTS=15
SLEEP_SECONDS=2
attempt=0
while [ ! -b "$DEVICE" ]; do
  if [ "$attempt" -ge "$MAX_ATTEMPTS" ]; then
    echo "error: block device not found after $((MAX_ATTEMPTS * SLEEP_SECONDS))s: ${DEVICE}" >&2
    exit 1
  fi
  sleep "$SLEEP_SECONDS"
  attempt=$((attempt + 1))
done

EXISTING_FS="$(blkid -o value -s TYPE "$DEVICE" || true)"
if [ -z "$EXISTING_FS" ]; then
  case "$REQUESTED_FS" in
    ext4)
      mkfs.ext4 -F "$DEVICE"
      ;;
    xfs)
      mkfs.xfs -f "$DEVICE"
      ;;
  esac
  ACTUAL_FS="$REQUESTED_FS"
else
  ACTUAL_FS="$EXISTING_FS"
  if [ "$EXISTING_FS" != "$REQUESTED_FS" ]; then
    echo "warning: ${DEVICE} already has filesystem ${EXISTING_FS} (requested ${REQUESTED_FS}); keeping existing filesystem" >&2
  fi
fi

mkdir -p "$MOUNT_POINT"

if ! mountpoint -q "$MOUNT_POINT"; then
  mount -o discard,defaults,noatime "$DEVICE" "$MOUNT_POINT"
fi

FSTAB_ENTRY="${DEVICE} ${MOUNT_POINT} ${ACTUAL_FS} defaults,nofail,discard 0 0"
if [ ! -f "$FSTAB" ] || ! awk -v dev="$DEVICE" -v mnt="$MOUNT_POINT" '
  !/^[[:space:]]*#/ && ($1 == dev || $2 == mnt) { found = 1; exit }
  END { exit !found }
' "$FSTAB"; then
  printf '%s\n' "$FSTAB_ENTRY" >> "$FSTAB"
fi
