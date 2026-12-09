#!/bin/sh
# Build the switchboard image inside the podman user's storage.
set -e

RT=/tmp/podman-rt
mkdir -p "$RT"
chown podman:podman "$RT"

su -s /bin/sh podman -c "export HOME=/home/podman XDG_RUNTIME_DIR=$RT; podman build --no-cache=false -t switchboard:latest /opt/switchboard"

su -s /bin/sh podman -c "export HOME=/home/podman XDG_RUNTIME_DIR=$RT; podman images"
