# ADR-0061: the Active Directory of the directory login tests — a Samba domain controller from
# Debian's packages, on the pinned official image (ADR-0051), never a third-party image. Built by
# test/integration/ldap_flow_test.go; the certificate, its authority and the passwords are the
# test's, mounted at /seed.
FROM debian:13-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends samba samba-ad-dc samba-ad-provision python3-samba ldb-tools \
 && rm -rf /var/lib/apt/lists/*
COPY entrypoint.sh /entrypoint.sh
EXPOSE 636
ENTRYPOINT ["/bin/sh", "/entrypoint.sh"]
