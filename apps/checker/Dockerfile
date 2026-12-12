FROM rust:1.98.1-alpine3.24@sha256:7cc1c22d77d9432f7fe012a70e6d3e555af54c2a6832700ed7d553f1769ae89f AS builder
WORKDIR /src/apps/checker

# Dependency layer: manifest-only copies plus stub sources let Cargo cache
# the locked external dependency build across source-only changes.
COPY apps/checker/Cargo.toml apps/checker/Cargo.lock ./
COPY apps/checker/rust-toolchain.toml ./
COPY apps/checker/crates/checker/Cargo.toml crates/checker/Cargo.toml
COPY apps/checker/crates/checker-core/Cargo.toml crates/checker-core/Cargo.toml
COPY apps/checker/crates/control-plane-client/Cargo.toml crates/control-plane-client/Cargo.toml
COPY apps/checker/crates/probe-http/Cargo.toml crates/probe-http/Cargo.toml
RUN mkdir -p crates/checker/src/bin crates/checker-core/src crates/control-plane-client/src crates/probe-http/src \
    && printf '' > crates/checker/src/lib.rs \
    && printf 'fn main() {}\n' > crates/checker/src/main.rs \
    && printf 'fn main() {}\n' > crates/checker/src/bin/characterization-runner.rs \
    && printf '' > crates/checker-core/src/lib.rs \
    && printf '' > crates/control-plane-client/src/lib.rs \
    && printf '' > crates/probe-http/src/lib.rs \
    && cargo build --release --locked -p checker --bin checker

COPY apps/checker/ ./
# COPY preserves checkout mtimes, which can predate the stub-source build
# above; without touching, Cargo would mistake the stub binary for current.
RUN find . -path ./target -prune -o -type f -exec touch {} + \
    && cargo build --release --locked -p checker --bin checker

FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf

LABEL org.opencontainers.image.title="uptime-lab-checker" \
    org.opencontainers.image.description="Rust Checker for uptime-lab" \
    org.opencontainers.image.licenses="MIT"

RUN apk add --no-cache ca-certificates \
    && apk upgrade --no-cache \
    && addgroup -S -g 10001 uptime \
    && adduser -S -D -H -u 10001 -G uptime uptime \
    && mkdir -p /run/uptime-lab \
    && chown 10001:10001 /run/uptime-lab \
    && chmod 0700 /run/uptime-lab
COPY --from=builder /src/apps/checker/target/release/checker /usr/local/bin/uptime-lab-checker
RUN chmod 0555 /usr/local/bin/uptime-lab-checker
USER 10001:10001
# hadolint ignore=DL3025
HEALTHCHECK --interval=10s --timeout=3s --retries=3 --start-period=5s \
    CMD find /run/uptime-lab/ready -mmin -1 2>/dev/null | grep -q . || exit 1
ENTRYPOINT ["/usr/local/bin/uptime-lab-checker"]
