#!/bin/sh
# Fails when anyone can read the given ghcr.io package without signing in.
#
#   package-is-private.sh ghcr.io/owner/name
#
# A package that a workflow of a public repository makes starts public, and no
# API changes that: it is made private by hand, once, in the settings of the
# package (Package settings, Change visibility). This is the check that it was
# done. A package that does not exist yet passes.
set -eu

image="$1"
repository="${image#ghcr.io/}"

# For a private package the registry may refuse the token itself; the request
# below then goes out with no token and is refused too.
token=$(curl -s "https://ghcr.io/token?scope=repository:$repository:pull&service=ghcr.io" |
    sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
code=$(curl -sS -o /dev/null -w '%{http_code}' \
    -H "Authorization: Bearer $token" "https://ghcr.io/v2/$repository/tags/list")

if [ "$code" = "200" ]; then
    echo "::error::$image can be read by anyone. Make the package private: its page on GitHub, Package settings, Change visibility."
    exit 1
fi
echo "$image is not readable without signing in (HTTP $code)"
