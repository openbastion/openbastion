# Keep the upstream PostgreSQL 16 image reproducible, but refresh Debian security
# updates at build time. The upstream digest pins the multi-platform index; each
# platform receives its corresponding upstream manifest.
# The upstream PostgreSQL image still ships gosu built with Go 1.24.6. Rebuild the same
# upstream utility from its immutable Go module pseudo-version with the patched toolchain so
# Trivy does not leave a HIGH stdlib finding in the runtime image. The Go module proxy and
# checksum database avoid a direct git fetch from GitHub during container builds.
FROM golang:1.27.5-alpine@sha256:373193bcdbf03ded14f4fce730caddd5fd877bebf719d7829c50a75589e45c8d AS gosu-build
ARG GOSU_VERSION=v0.0.0-20261025094355-29b939aa5bd4
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    GOBIN=/out CGO_ENABLED=0 go install -trimpath "github.com/tianon/gosu@${GOSU_VERSION}"

FROM postgres:16-bookworm@sha256:ce3efec6bc404f6b15ebf5d9bed6b45a9d4655aea238d7dacc3467ccb05a1175
COPY --from=gosu-build /out/gosu /usr/local/bin/gosu

USER root

# CVE fixes can land in Debian security between upstream PostgreSQL image builds.
# Fail the build unless the fixed apt packages are installed; never silently keep
# the vulnerable versions when the security repository is unavailable.
# A shell loop returns its last iteration's status: each check in a loop exits on failure.
RUN apt-get -o Acquire::Retries=5 update \
    && apt-get -o Acquire::Retries=5 install --no-install-recommends --yes --only-upgrade \
        apt libapt-pkg6.0 \
        libpam-modules libpam-modules-bin libpam-runtime libpam0g \
        libzstd1 zstd zlib1g \
        libc-bin libc6 locales \
        bsdutils libblkid1 libfdisk1 libmount1 libsmartcols1 libuuid1 mount util-linux util-linux-extra \
        login passwd \
    && apt_version="$(dpkg-query -W -f='${Version}' apt)" \
    && libapt_version="$(dpkg-query -W -f='${Version}' libapt-pkg6.0)" \
    && pam_modules_version="$(dpkg-query -W -f='${Version}' libpam-modules)" \
    && pam_modules_bin_version="$(dpkg-query -W -f='${Version}' libpam-modules-bin)" \
    && pam_runtime_version="$(dpkg-query -W -f='${Version}' libpam-runtime)" \
    && pam_version="$(dpkg-query -W -f='${Version}' libpam0g)" \
    && libzstd_version="$(dpkg-query -W -f='${Version}' libzstd1)" \
    && zstd_version="$(dpkg-query -W -f='${Version}' zstd)" \
    && zlib_version="$(dpkg-query -W -f='${Version}' zlib1g)" \
    && libc_version="$(dpkg-query -W -f='${Version}' libc6)" \
    && libc_bin_version="$(dpkg-query -W -f='${Version}' libc-bin)" \
    && util_linux_version="$(dpkg-query -W -f='${Version}' util-linux)" \
    && login_version="$(dpkg-query -W -f='${Version}' login)" \
    && passwd_version="$(dpkg-query -W -f='${Version}' passwd)" \
    && dpkg --compare-versions "$apt_version" ge 2.6.2 \
    && dpkg --compare-versions "$libapt_version" ge 2.6.2 \
    && for version in "$pam_modules_version" "$pam_modules_bin_version" "$pam_runtime_version" "$pam_version"; do \
        dpkg --compare-versions "$version" ge 1.5.2-6+deb12u3 || exit 1; \
    done \
    && for version in "$libzstd_version" "$zstd_version"; do \
        dpkg --compare-versions "$version" ge 1.5.4+dfsg2-5+deb12u1 || exit 1; \
    done \
    && dpkg --compare-versions "$zlib_version" ge 1:1.2.13.dfsg-1+deb12u1 \
    && dpkg --compare-versions "$libc_version" ge 2.36-9+deb12u15 \
    && dpkg --compare-versions "$libc_bin_version" ge 2.36-9+deb12u15 \
    && dpkg --compare-versions "$util_linux_version" ge 2.38.1-5+deb12u4 \
    && for version in "$login_version" "$passwd_version"; do \
        dpkg --compare-versions "$version" ge 1:4.13.1+dfsg1-0+deb12u1 || exit 1; \
    done \
    && printf 'apt=%s libapt-pkg6.0=%s libpam=%s libzstd1=%s zstd=%s zlib1g=%s libc6=%s libc-bin=%s util-linux=%s login=%s passwd=%s\n' "$apt_version" "$libapt_version" "$pam_version" "$libzstd_version" "$zstd_version" "$zlib_version" "$libc_version" "$libc_bin_version" "$util_linux_version" "$login_version" "$passwd_version" \
    && rm -rf /var/lib/apt/lists/*
