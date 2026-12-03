#!/bin/sh
# Roll a Harbor release out: one canary, then the fleet.
set -eu

version="${1:?usage: rollout.sh <version>}"
canary="$(harbor fleet pick --role canary)"

harbor deploy --host "$canary" --version "$version"
harbor wait --host "$canary" --healthy --for 10m || exit 1
harbor deploy --role fleet --version "$version"
