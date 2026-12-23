#!/bin/bash

set -euo pipefail

UPDATE_ALL_IMAGES=${UPDATE_ALL_IMAGES:-false}

source "$(dirname "$0")/k0s-update-common.sh"

function update_go_dependencies() {
    make go.mod
}

# Restores every go.mod and go.sum, the root ones included. The pathspec is
# quoted so git expands it: an unquoted **/go.mod is expanded by bash, which
# without globstar matches only files one directory deep and skips the root.
function reset_go_dependencies() {
    git checkout -- ':(glob)**/go.mod' ':(glob)**/go.sum'
}

function update_k0s_metadata() {
    # if the metadata file for the minor version does not exist, copy it from the previous minor version
    if [ ! -f "./pkg/config/static/metadata-1_${K0S_MINOR_VERSION}.yaml" ]; then
        echo "metadata-1_${K0S_MINOR_VERSION}.yaml not found, copying from metadata-1_$((K0S_MINOR_VERSION - 1)).yaml"
        cp "./pkg/config/static/metadata-1_$((K0S_MINOR_VERSION - 1)).yaml" "./pkg/config/static/metadata-1_${K0S_MINOR_VERSION}.yaml"
    fi

    make buildtools
    if [ "$UPDATE_ALL_IMAGES" = "true" ]; then
        ./output/bin/buildtools update images k0s
    else
        ./output/bin/buildtools update images \
            --image kube-proxy --image pause \
            --image calico-cni --image calico-node --image calico-kube-controllers \
            k0s
    fi
}

function main() {
    local minor_version=$1
    local minor_version_minus_1=$((minor_version - 1))
    local minor_version_minus_2=$((minor_version - 2))
    local k0s_version

    # substitute images for the major.minor version minus 2
    export K0S_MINOR_VERSION="$minor_version_minus_2"
    update_go_dependencies
    update_k0s_metadata

    reset_go_dependencies

    # substitute images for the major.minor version minus 1
    export K0S_MINOR_VERSION="$minor_version_minus_1"
    update_go_dependencies
    update_k0s_metadata

    reset_go_dependencies

    # substitute images for the current major.minor version
    export K0S_MINOR_VERSION="$minor_version"
    k0s_version=$(get_k0s_version "$minor_version")
    sync_k8s_replace_directives "$k0s_version"
    update_go_dependencies
    update_k0s_metadata

    echo "Done"
}

main "$@"
