# A reference RDP client against the Windows target (ADR-0071): FreeRDP 3's xfreerdp3, on a virtual
# display. It answers one question our client cannot: does a known client get past the MCS
# Connect-Initial on this machine? Test only: never shipped, and not the client under test.
FROM debian:13-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
RUN apt-get update \
 && apt-get install -y --no-install-recommends freerdp3-x11 xvfb ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && mkdir -m 1777 /tmp/.X11-unix
COPY client.sh /client.sh
ENTRYPOINT ["sh", "/client.sh"]
