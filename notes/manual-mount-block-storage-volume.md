# Manual Mount for Block Storage Volumes (BSV)

**Date:** 2026-12-26

## Summary
Reference steps to format (only if empty), mount, persist in `/etc/fstab`, and
safely unmount a DigitalOcean Block Storage Volume attached in `manual` mode
(or when skipping `auto` mount).

## Key points
- Device path: `/dev/disk/by-id/scsi-0DO_Volume_<volume_name>`.
- Default mount point: `/mnt/<volume_name>`.
- Always check `blkid` first; skip `mkfs` if a filesystem already exists so
  existing data is not wiped.
- Supported filesystems in `dev-vps`: `ext4` (default) and `xfs`.
- Mount options: `discard,defaults,noatime`; `/etc/fstab` options:
  `defaults,nofail,discard 0 0`.
- Unmount and remove the `/etc/fstab` entry before detaching the volume.
- Shortcut: `dev-vps volume mount <volume> [server]` runs these steps
  idempotently over SSH.

## Code / commands
```bash
VOL="<volume_name>"
FS="ext4" # or xfs
DEV="/dev/disk/by-id/scsi-0DO_Volume_${VOL}"
MNT="/mnt/${VOL}"

# 1. Check if the volume already has a filesystem (empty = unformatted)
sudo blkid -o value -s TYPE "$DEV"

# 2. Format ONLY if unformatted (choose one)
[ -b "$DEV" ] && [ -z "$(sudo blkid "$DEV")" ] && sudo mkfs.ext4 -F "$DEV"
# [ -b "$DEV" ] && [ -z "$(sudo blkid "$DEV")" ] && sudo mkfs.xfs -f "$DEV"

# 3. Create mount point and mount
sudo mkdir -p "$MNT"
sudo mount -o discard,defaults,noatime "$DEV" "$MNT"

# 4. Persist across reboots in /etc/fstab
echo "${DEV} ${MNT} ${FS} defaults,nofail,discard 0 0" \
  | sudo tee -a /etc/fstab

# 5. Safe unmount before detaching (and remove the matching line in /etc/fstab)
sudo umount "$MNT"
sudo editor /etc/fstab
```

## Open questions / next steps
- Use `dev-vps volume mount <volume> [server]` to automate formatting (if empty)
  and mounting over SSH instead of running the commands by hand.
