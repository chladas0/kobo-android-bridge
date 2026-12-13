#!/bin/sh
# Loads the binder driver redroid needs, and uinput for fast touches, and keeps them loaded across reboots. Run as root.
set -eu

if modprobe uinput 2>/dev/null; then
    echo uinput > /etc/modules-load.d/kab-uinput.conf
    # adbd in Android runs as shell, and a container gets the host's mode for the node.
    echo 'KERNEL=="uinput", MODE="0666"' > /etc/udev/rules.d/99-kab-uinput.rules
    chmod 666 /dev/uinput
else
    echo "No uinput driver; inkcast falls back to Android's slower input command."
fi

if grep -qw binder /proc/filesystems; then
    echo "binderfs is available, nothing to do."
    exit 0
fi

if ! modprobe binder_linux devices=binder,hwbinder,vndbinder 2>/dev/null; then
    echo "This kernel has no binder driver." >&2
    echo "On Debian/Ubuntu cloud images install the generic kernel (linux-image-amd64 or linux-generic) and reboot." >&2
    exit 1
fi

echo binder_linux > /etc/modules-load.d/redroid.conf
echo "options binder_linux devices=binder,hwbinder,vndbinder" > /etc/modprobe.d/redroid.conf
echo 'KERNEL=="*binder", MODE="0666"' > /etc/udev/rules.d/99-redroid-binder.rules
chmod 666 /dev/binder /dev/hwbinder /dev/vndbinder
echo "binder loaded and set to load on boot."
