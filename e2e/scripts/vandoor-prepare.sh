#!/usr/bin/env bash
set -euox pipefail

DIR=/usr/local/bin
. $DIR/common.sh

download_release() {
    local app_version_label=
    app_version_label="$1"
    local license_id=
    license_id="$2"

    curl --retry 5 --retry-all-errors -fL -o ec-release.tgz \
        "https://ec-e2e-replicated-app.testcluster.net/embedded/embedded-cluster-smoke-test-staging-app/ci/${app_version_label}" \
        -H "Authorization: ${license_id}" \
    && gzip -t ec-release.tgz
}

main() {
    local app_version_label=
    app_version_label="$1"
    local license_id=
    license_id="$2"

    echo "downloading from https://ec-e2e-replicated-app.testcluster.net/embedded/embedded-cluster-smoke-test-staging-app/ci/${app_version_label}"
    # curl cannot detect a gzip stream the server truncates before closing
    # the connection cleanly (observed in CI: tar failed with "unexpected end
    # of file" after curl reported success), so the download and its
    # integrity check are retried together.
    retry 5 download_release "$app_version_label" "$license_id"
    tar xzf ec-release.tgz

    mkdir -p /assets
    mv embedded-cluster-smoke-test-staging-app /usr/local/bin/embedded-cluster
    mv license.yaml /assets/license.yaml
}

main "$@"
