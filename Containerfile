# fixus in a container, with the agent locked up inside it: see docs/container.md
#   podman build --target claude -t fixus .    with Claude Code
#   podman build --target fixus -t fixus .     without an agent, to add your own
FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.26-alpine AS build
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ./
COPY assets assets
COPY internal internal
RUN CGO_ENABLED=0 GOARCH=$TARGETARCH go build -trimpath -tags timetzdata -ldflags "-s -w" -o /fixus .

# The tailnet client, for [tailnet] up = true in fixus.toml: see docs/tailnet.md. Pinned like Claude Code is.
FROM docker.io/tailscale/tailscale:v1.106.6 AS tailscale

# Only what is needed, without a package manager.
FROM docker.io/library/alpine:3.23 AS files
RUN apk add -q --root /out --initdb --no-cache --keys-dir /etc/apk/keys --repositories-file /etc/apk/repositories \
        busybox bash openssh-client-default ca-certificates-bundle \
    && chroot /out /bin/busybox --install -s /bin \
    && rm -rf /out/lib/apk /out/usr/lib/apk /out/etc/apk /out/var/cache /out/dev /out/proc /out/sys \
    && mkdir -p /out/config /out/state /out/run/fixus /out/proc /out/dev /out/sys /out/etc && install -d -m 1777 /out/tmp \
    && printf 'root:x:0:0:root:/root:/bin/sh\nagent:x:1000:1000:agent:/tmp:/bin/bash\n' > /out/etc/passwd \
    && printf 'root:x:0:\nagent:x:1000:\n' > /out/etc/group
COPY --from=build /fixus /out/usr/bin/fixus
COPY --from=tailscale /usr/local/bin/tailscaled /usr/local/bin/tailscale /out/usr/bin/

FROM docker.io/library/alpine:3.23 AS get-claude
ARG CLAUDE_VERSION=2.1.351
ARG TARGETARCH
RUN apk add -q --no-cache curl jq
RUN case ${TARGETARCH:-$(apk --print-arch)} in amd64|x86_64) p=linux-x64-musl ;; arm64|aarch64) p=linux-arm64-musl ;; *) exit 1 ;; esac \
    && from=https://downloads.claude.ai/claude-code-releases/$CLAUDE_VERSION \
    && curl -fsSLo /claude "$from/$p/claude" \
    && echo "$(curl -fsSL "$from/manifest.json" | jq -er ".platforms[\"$p\"].checksum")  /claude" | sha256sum -c - \
    && chmod 755 /claude \
    && apk add -q --root /libs --initdb --no-cache --keys-dir /etc/apk/keys --repositories-file /etc/apk/repositories libgcc libstdc++ \
    && mkdir /out && cp -a /libs/usr/lib/libgcc_s.so* /libs/usr/lib/libstdc++.so* /out/

FROM scratch AS fixus
COPY --from=files /out /
ENV PATH=/usr/bin:/bin HOME=/root SHELL=/bin/bash LANG=C.UTF-8 \
    FIXUS_CONFIG_DIR=/config XDG_STATE_HOME=/state XDG_RUNTIME_DIR=/run/fixus FIXUS_AGENT_UID=1000
ENTRYPOINT ["/usr/bin/fixus"]
CMD ["serve"]

FROM fixus AS claude
COPY --from=get-claude /out /usr/lib
COPY --from=get-claude /claude /usr/bin/claude
