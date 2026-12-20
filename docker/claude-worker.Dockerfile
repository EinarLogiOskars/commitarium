# --- Build and verify the provider-neutral worker service ---
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build-stage

ARG TARGETOS
ARG TARGETARCH

RUN apk add --no-cache git

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

RUN go test -v ./...
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o /worker ./cmd/worker
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o /commitarium-toolchain ./cmd/toolchain
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o /commitarium-artifact ./cmd/artifact
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o /commitarium-act ./cmd/act

# Pin Claude Code so rebuilding cannot silently change the stream protocol
# underneath the tested Go adapter.
FROM node:22-bookworm-slim AS build-release-stage

ARG CLAUDE_CODE_VERSION=2.1.270
ARG MISE_VERSION=2026.9.5

# Agents check web apps in a headless browser (Playwright's Chromium), which
# needs these system libraries and fonts; without them every project had to
# approve the same packages first.
RUN apt-get update && \
    apt-get install --yes --no-install-recommends \
        build-essential \
        ca-certificates \
        curl \
        fontconfig \
        fonts-dejavu-core \
        fonts-noto-color-emoji \
        git \
        jq \
        libasound2 \
        libatk1.0-0 \
        libatk-bridge2.0-0 \
        libatspi2.0-0 \
        libdbus-1-3 \
        libgbm1 \
        libglib2.0-0 \
        libnspr4 \
        libnss3 \
        libx11-6 \
        libxcb1 \
        libxcomposite1 \
        libxdamage1 \
        libxext6 \
        libxfixes3 \
        libxkbcommon0 \
        libxrandr2 \
        openssh-client \
        pkg-config \
        python-is-python3 \
        python3 \
        python3-pip \
        python3-venv \
        ripgrep \
        unzip \
        zip && \
    rm -rf /var/lib/apt/lists/* && \
    npm install --global --omit=dev "@anthropic-ai/claude-code@${CLAUDE_CODE_VERSION}" "@jdxcode/mise@${MISE_VERSION}" && \
    claude --version && \
    mise --version && \
    python --version && \
    python3 -m pip --version && \
    python3 -m venv /tmp/commitarium-python-smoke && \
    rm -rf /tmp/commitarium-python-smoke && \
    npm cache clean --force

# Helpers that test an app drive its throwaway preview in a headless
# browser (HELPERS_PLAN.md, H6): Playwright and its headless Chromium, pinned
# and baked in so a test never waits on a download. They sit outside
# Playwright's default paths, so a project keeps its own Playwright version;
# a helper runs its script with PLAYWRIGHT_BROWSERS_PATH and NODE_PATH set to
# these, as its brief says. Chromium runs without its own sandbox (Playwright's
# default): the container is the boundary, as for everything else here.
ARG PLAYWRIGHT_VERSION=1.64.1
RUN npm install --global --omit=dev "playwright@${PLAYWRIGHT_VERSION}" && \
    PLAYWRIGHT_BROWSERS_PATH=/opt/commitarium-browser playwright install --only-shell chromium && \
    chmod -R a+rX /opt/commitarium-browser && \
    npm cache clean --force

RUN groupadd --gid 65532 commitarium && \
    useradd --uid 65532 --gid 65532 --home-dir /var/lib/commitarium-provider \
        --no-create-home --shell /usr/sbin/nologin commitarium && \
    mkdir -p /var/lib/commitarium-provider /var/lib/commitarium-worker /var/lib/commitarium-toolchains /workspaces /run/commitarium-agent /opt/commitarium-cli && \
    chown -R commitarium:commitarium \
        /var/lib/commitarium-provider /var/lib/commitarium-worker /var/lib/commitarium-toolchains /workspaces /opt/commitarium-cli && \
    chmod 0700 /var/lib/commitarium-provider /var/lib/commitarium-worker

COPY --from=build-stage /worker /worker
COPY --from=build-stage /commitarium-toolchain /usr/local/bin/commitarium-toolchain
COPY --from=build-stage /commitarium-artifact /usr/local/bin/commitarium-artifact
COPY --from=build-stage /commitarium-act /usr/local/bin/commitarium-act
COPY --chmod=0755 docker/claude-api-key-helper.sh /usr/local/bin/commitarium-claude-api-key

ENV CLAUDE_CONFIG_DIR=/var/lib/commitarium-provider

EXPOSE 8081

HEALTHCHECK --interval=5s --timeout=3s --start-period=3s --retries=12 \
    CMD [ "/worker", "healthcheck" ]

USER commitarium:commitarium

ENTRYPOINT [ "/worker" ]
