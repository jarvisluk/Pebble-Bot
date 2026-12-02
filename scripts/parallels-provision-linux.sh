#!/usr/bin/env bash
set -euo pipefail

# Unattended creation of a lightweight ARM64 Linux desktop VM (Debian 13 Trixie)
# in Parallels Desktop for on-demand Pebble Linux CLI/Server/Wails/Desktop regression.

VM_NAME="${PEBBLE_LINUX_VM_NAME:-Pebble Linux}"
VM_USER="${PEBBLE_LINUX_VM_USER:-pebble}"
CPUS="${PEBBLE_LINUX_VM_CPUS:-4}"
MEM_MB="${PEBBLE_LINUX_VM_MEM_MB:-4096}"
DISK_SIZE="${PEBBLE_LINUX_VM_DISK_SIZE:-24G}"
AGENT_DESKTOP_VERSION="${AGENT_DESKTOP_VERSION:-1.0.2}"
DEBIAN_BASE_URL="${DEBIAN_CLOUD_IMAGE_BASE:-https://cloud.debian.org/images/cloud/trixie/latest}"
DEBIAN_ARCHIVE="debian-13-generic-arm64.tar.xz"
SSH_KEY_PATH="${PEBBLE_LINUX_SSH_KEY:-$HOME/.ssh/pebble_parallels_linux_ed25519}"
CACHE_DIR="${PEBBLE_LINUX_CACHE_DIR:-$HOME/Library/Caches/Pebble/parallels-linux}"
PRL_APP="/Applications/Parallels Desktop.app/Contents"
PRL_DISK_TOOL="$PRL_APP/MacOS/prl_disk_tool"
PRL_TOOLS_ISO="$PRL_APP/Resources/Tools/prl-tools-lin-arm.iso"
KEEP_RUNNING=0
FORCE=0

usage() {
  cat <<'EOF' >&2
Usage: scripts/parallels-provision-linux.sh [options]

Provision a lightweight Debian 13 (Trixie) ARM64 desktop VM in Parallels Desktop
with GTK4/WebKitGTK 6.0, Xvfb/Openbox/LightDM, agent-desktop, and Parallels Tools.

Options:
  --name <vm-name>      Parallels VM name (default: "Pebble Linux")
  --cpus <n>            vCPU count (default: 4)
  --mem <mb>            Memory in MiB (default: 4096)
  --disk <size>         Expanding disk size (default: 24G)
  --keep-running        Leave VM running after provisioning (default: suspend)
  --force               Delete and recreate an existing VM with the same name
  -h, --help            Show this help
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --name) VM_NAME="${2:-}"; shift 2 ;;
    --cpus) CPUS="${2:-}"; shift 2 ;;
    --mem) MEM_MB="${2:-}"; shift 2 ;;
    --disk) DISK_SIZE="${2:-}"; shift 2 ;;
    --keep-running) KEEP_RUNNING=1; shift ;;
    --force) FORCE=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "ERROR: unknown option: $1" >&2; usage; exit 2 ;;
  esac
done

for bin in prlctl curl tar xz hdiutil ssh ssh-keygen shasum; do
  if ! command -v "$bin" >/dev/null 2>&1; then
    echo "ERROR: required host tool missing: $bin" >&2
    exit 1
  fi
done
if [ ! -x "$PRL_DISK_TOOL" ]; then
  echo "ERROR: Parallels disk tool not found at $PRL_DISK_TOOL" >&2
  exit 1
fi
if [ ! -f "$PRL_TOOLS_ISO" ]; then
  echo "ERROR: Parallels Tools ARM64 Linux ISO not found at $PRL_TOOLS_ISO" >&2
  exit 1
fi

if prlctl status "$VM_NAME" >/dev/null 2>&1; then
  if [ "$FORCE" != "1" ]; then
    echo "VM '$VM_NAME' already exists (status: $(prlctl status "$VM_NAME")). Use --force to recreate."
    exit 0
  fi
  echo "==> Removing existing VM '$VM_NAME' (--force)..."
  prlctl stop "$VM_NAME" --kill >/dev/null 2>&1 || true
  prlctl delete "$VM_NAME"
fi

mkdir -p "$CACHE_DIR" "$(dirname "$SSH_KEY_PATH")"
if [ ! -f "$SSH_KEY_PATH" ]; then
  echo "==> Generating dedicated SSH key: $SSH_KEY_PATH"
  ssh-keygen -t ed25519 -N "" -C "pebble-parallels-linux" -f "$SSH_KEY_PATH" >/dev/null
fi
SSH_PUB_KEY="$(cat "${SSH_KEY_PATH}.pub")"

ARCHIVE_PATH="$CACHE_DIR/$DEBIAN_ARCHIVE"
SUMS_PATH="$CACHE_DIR/SHA512SUMS"
echo "==> Fetching Debian 13 ARM64 checksums..."
curl -fsSL "$DEBIAN_BASE_URL/SHA512SUMS" -o "$SUMS_PATH"
WANT_SHA512="$(awk -v f="$DEBIAN_ARCHIVE" '$2 == f {print $1; exit}' "$SUMS_PATH")"
if [ -z "$WANT_SHA512" ]; then
  echo "ERROR: $DEBIAN_ARCHIVE not found in SHA512SUMS" >&2
  exit 1
fi

NEED_DL=1
if [ -f "$ARCHIVE_PATH" ]; then
  GOT_SHA512="$(shasum -a 512 "$ARCHIVE_PATH" | awk '{print $1}')"
  if [ "$GOT_SHA512" = "$WANT_SHA512" ]; then
    echo "==> Using cached verified $ARCHIVE_PATH"
    NEED_DL=0
  fi
fi
if [ "$NEED_DL" = "1" ]; then
  echo "==> Downloading $DEBIAN_BASE_URL/$DEBIAN_ARCHIVE..."
  curl -fL --progress-bar "$DEBIAN_BASE_URL/$DEBIAN_ARCHIVE" -o "${ARCHIVE_PATH}.part"
  GOT_SHA512="$(shasum -a 512 "${ARCHIVE_PATH}.part" | awk '{print $1}')"
  if [ "$GOT_SHA512" != "$WANT_SHA512" ]; then
    rm -f "${ARCHIVE_PATH}.part"
    echo "ERROR: SHA-512 mismatch for $DEBIAN_ARCHIVE (got $GOT_SHA512, want $WANT_SHA512)" >&2
    exit 1
  fi
  mv -f "${ARCHIVE_PATH}.part" "$ARCHIVE_PATH"
fi

WORK="$(mktemp -d "${TMPDIR:-/tmp}/pebble-linux-vm.XXXXXX")"
cleanup() {
  rm -rf "$WORK"
}
trap cleanup EXIT

echo "==> Extracting disk.raw from $DEBIAN_ARCHIVE..."
tar -xJf "$ARCHIVE_PATH" -C "$WORK" disk.raw
mv "$WORK/disk.raw" "$WORK/debian13.dmg"

echo "==> Creating Parallels VM '$VM_NAME'..."
prlctl create "$VM_NAME" -d debian --no-hdd
VM_HOME="$(prlctl list --info "$VM_NAME" | awk -F': ' '/^Home: /{print $2; exit}')"
if [ -z "$VM_HOME" ] || [ ! -d "$VM_HOME" ]; then
  echo "ERROR: could not resolve VM home directory for '$VM_NAME'" >&2
  exit 1
fi
HDD_PATH="${VM_HOME%/}/harddisk.hdd"

echo "==> Converting Debian 13 raw image into expanding Parallels disk ($DISK_SIZE)..."
"$PRL_DISK_TOOL" create --hdd "$HDD_PATH" --dmg "$WORK/debian13.dmg"
"$PRL_DISK_TOOL" convert --hdd "$HDD_PATH" --expanding
rm -f "$WORK/debian13.dmg"
"$PRL_DISK_TOOL" resize --hdd "$HDD_PATH" --size "$DISK_SIZE"

echo "==> Generating cloud-init NoCloud seed ISO..."
SEED_DIR="$WORK/cidata"
mkdir -p "$SEED_DIR"
cat > "$SEED_DIR/meta-data" <<EOF
instance-id: pebble-linux-$(date +%s)
local-hostname: pebble-linux
EOF

cat > "$SEED_DIR/user-data" <<EOF
#cloud-config
users:
  - name: ${VM_USER}
    groups: [sudo, video, input, audio]
    shell: /bin/bash
    sudo: ALL=(ALL) NOPASSWD:ALL
    lock_passwd: true
    ssh_authorized_keys:
      - ${SSH_PUB_KEY}
ssh_pwauth: false
package_update: true
package_upgrade: false
packages:
  - openssh-server
  - curl
  - ca-certificates
  - python3
  - xvfb
  - openbox
  - dbus-x11
  - at-spi2-core
  - fonts-noto-cjk
  - xserver-xorg
  - x11-xserver-utils
  - x11-apps
  - lightdm
  - libgtk-4-1
  - libwebkitgtk-6.0-4
  - libgtk-4-dev
  - libwebkitgtk-6.0-dev
  - pkg-config
  - build-essential
  - dkms
  - linux-headers-arm64
  - xdotool
  - scrot
write_files:
  - path: /etc/lightdm/lightdm.conf.d/50-pebble-autologin.conf
    content: |
      [Seat:*]
      autologin-user=${VM_USER}
      autologin-user-timeout=0
      user-session=openbox
  - path: /usr/local/sbin/pebble-vm-finish.sh
    permissions: '0755'
    content: |
      #!/usr/bin/env bash
      set -euxo pipefail
      exec >/var/log/pebble-vm-provision.log 2>&1

      # Configure Openbox clean dark background for visual clarity
      mkdir -p /home/${VM_USER}/.config/openbox
      cat > /home/${VM_USER}/.config/openbox/autostart <<'AUTOSTART'
      xsetroot -solid "#1e222a" &
      xset s off -dpms &
      AUTOSTART
      chown -R ${VM_USER}:${VM_USER} /home/${VM_USER}/.config

      # Install verified agent-desktop linux-arm64 binary + clipboard owner helper
      AD_TMP=\$(mktemp -d)
      curl -fsSL "https://registry.npmjs.org/agent-desktop/-/agent-desktop-${AGENT_DESKTOP_VERSION}.tgz" | tar -xz -C "\$AD_TMP"
      for name in agent-desktop-linux-arm64 agent-desktop-linux-clipboard-owner-linux-arm64; do
        BIN_FILE="\$AD_TMP/package/bin/\$name"
        SHA_FILE="\${BIN_FILE}.sha256"
        if [ -f "\$SHA_FILE" ]; then
          WANT=\$(awk '{print \$1}' "\$SHA_FILE")
          GOT=\$(sha256sum "\$BIN_FILE" | awk '{print \$1}')
          [ "\$GOT" = "\$WANT" ]
        fi
      done
      install -m 0755 "\$AD_TMP/package/bin/agent-desktop-linux-arm64" /usr/local/bin/agent-desktop
      install -m 0755 "\$AD_TMP/package/bin/agent-desktop-linux-clipboard-owner-linux-arm64" /usr/local/bin/agent-desktop-linux-clipboard-owner-linux-arm64
      rm -rf "\$AD_TMP"

      # Install Parallels Tools from attached ISO if present
      mkdir -p /mnt/prltools
      for dev in /dev/sr0 /dev/sr1 /dev/cdrom /dev/cdrom1; do
        [ -b "\$dev" ] || continue
        if mount -o ro "\$dev" /mnt/prltools 2>/dev/null; then
          if [ -x /mnt/prltools/install ]; then
            /mnt/prltools/install --install-unattended || true
            umount /mnt/prltools || true
            break
          fi
          umount /mnt/prltools || true
        fi
      done

      systemctl enable lightdm
      touch /var/lib/pebble-vm-provisioned
      systemctl start lightdm || true
runcmd:
  - [ /usr/local/sbin/pebble-vm-finish.sh ]
EOF

SEED_ISO="${VM_HOME%/}/cidata.iso"
rm -f "$SEED_ISO"
hdiutil makehybrid -o "$SEED_ISO" -hfs -joliet -iso -default-volume-name cidata "$SEED_DIR" >/dev/null

echo "==> Configuring VM hardware, shared folders, and boot media..."
prlctl set "$VM_NAME" \
  --cpus "$CPUS" \
  --memsize "$MEM_MB" \
  --autostart off \
  --autostop suspend \
  --on-window-close suspend \
  --startup-view headless \
  --shf-host on \
  --shf-host-defined home

prlctl set "$VM_NAME" --device-add hdd --image "$HDD_PATH" --iface sata
# Disconnect default cdrom0 if present, then attach cloud-init seed ISO and Parallels Tools ISO.
if prlctl list --info "$VM_NAME" | grep -q "cdrom0"; then
  prlctl set "$VM_NAME" --device-set cdrom0 --image "$SEED_ISO" --connect
else
  prlctl set "$VM_NAME" --device-add cdrom --image "$SEED_ISO" --iface sata
fi
prlctl set "$VM_NAME" --device-add cdrom --image "$PRL_TOOLS_ISO" --iface sata
prlctl set "$VM_NAME" --device-set cdrom1 --connect
prlctl set "$VM_NAME" --device-bootorder "hdd0 cdrom0"

echo "==> Starting VM '$VM_NAME' for first-boot cloud-init provisioning..."
prlctl start "$VM_NAME"

# Wait for either SSH (via Parallels shared network IP) or prlctl exec
VM_IP=""
SSH_OPTS=(-i "$SSH_KEY_PATH" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=3 -o BatchMode=yes)

echo "==> Waiting for VM network & SSH / cloud-init completion (up to 10 min)..."
READY=0
for i in $(seq 1 120); do
  if [ -z "$VM_IP" ]; then
    VM_IP="$(prlctl list --full "$VM_NAME" 2>/dev/null | awk 'NR==2 && $3 != "-" {print $3}' || true)"
    if [ -z "$VM_IP" ]; then
      # Fallback: check Parallels DHCP leases
      VM_MAC="$(prlctl list --info "$VM_NAME" | awk '/net0/{for(j=1;j<=NF;j++) if($j ~ /^mac=/){gsub("mac=","",$j); print tolower($j)}}')"
      if [ -n "$VM_MAC" ] && [ -f /Library/Preferences/Parallels/parallels_dhcp_leases ]; then
        VM_IP="$(awk -F'[="]+' -v m="$VM_MAC" 'tolower($0) ~ m {print $1; exit}' /Library/Preferences/Parallels/parallels_dhcp_leases || true)"
      fi
    fi
    if [ -n "$VM_IP" ]; then
      echo "    Detected VM IP: $VM_IP"
    fi
  fi

  if prlctl exec "$VM_NAME" test -f /var/lib/pebble-vm-provisioned >/dev/null 2>&1; then
    echo "==> Provisioning complete (verified via prlctl exec after $((i*5))s)!"
    READY=1
    break
  fi

  if [ -n "$VM_IP" ]; then
    if ssh "${SSH_OPTS[@]}" "${VM_USER}@${VM_IP}" "test -f /var/lib/pebble-vm-provisioned" >/dev/null 2>&1; then
      echo "==> Provisioning complete (verified via SSH after $((i*5))s)!"
      READY=1
      break
    fi
    if [ $((i % 6)) -eq 0 ]; then
      ssh "${SSH_OPTS[@]}" "${VM_USER}@${VM_IP}" "cloud-init status 2>/dev/null || true; tail -n 3 /var/log/pebble-vm-provision.log 2>/dev/null || true" || true
    fi
  fi
  sleep 5
done

if [ "$READY" != "1" ]; then
  echo "ERROR: timed out waiting for cloud-init provisioning on '$VM_NAME' (ip=${VM_IP:-unknown})" >&2
  if [ -n "$VM_IP" ]; then
    ssh "${SSH_OPTS[@]}" "${VM_USER}@${VM_IP}" "sudo tail -n 50 /var/log/cloud-init-output.log /var/log/pebble-vm-provision.log 2>/dev/null || true" || true
  fi
  exit 1
fi

# Reboot once cleanly so Parallels Tools kernel modules & LightDM desktop session initialize cleanly
echo "==> Rebooting VM cleanly to activate Parallels Tools and LightDM desktop session..."
prlctl restart "$VM_NAME"
for i in $(seq 1 60); do
  if prlctl exec "$VM_NAME" id >/dev/null 2>&1; then
    echo "==> prlctl exec ready after reboot (${i}s)!"
    break
  fi
  sleep 2
done

# Detach temporary provisioning ISOs
prlctl set "$VM_NAME" --device-set cdrom0 --disconnect >/dev/null 2>&1 || true
prlctl set "$VM_NAME" --device-del cdrom1 >/dev/null 2>&1 || true
rm -f "$SEED_ISO"

if [ "$KEEP_RUNNING" != "1" ]; then
  echo "==> Suspending '$VM_NAME' so it stays parked until on-demand regression..."
  prlctl suspend "$VM_NAME"
fi

echo "==> Provisioned '$VM_NAME' successfully!"
prlctl list "$VM_NAME"
