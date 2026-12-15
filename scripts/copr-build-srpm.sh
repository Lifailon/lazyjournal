#!/bin/bash
set -euo pipefail

VERSION="@@VERSION@@"
VERSION="${VERSION#v}"
RESULTDIR="${COPR_RESULTDIR:-$PWD}"
WORKDIR=$(mktemp -d)

trap 'rm -rf "$WORKDIR"' EXIT

git clone --depth 1 --branch "$VERSION" https://github.com/Lifailon/lazyjournal.git "$WORKDIR/lazyjournal"
cd "$WORKDIR/lazyjournal"

sed -i -E "s/^Version:.*/Version:        $VERSION/" lazyjournal.spec
go mod vendor

git archive --format=tar.gz --prefix="lazyjournal-$VERSION/" -o "$RESULTDIR/lazyjournal-$VERSION.tar.gz" "$VERSION"
tar -czf "$RESULTDIR/lazyjournal-$VERSION-vendor.tar.gz" vendor
cp lazyjournal.spec "$RESULTDIR/lazyjournal.spec"
