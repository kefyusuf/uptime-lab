# Security Policy

## Project Status

`uptime-lab` is a local-evaluation system (single operator, loopback entry). It is not suitable for arbitrary public-internet exposure: the public API is protected by a single shared bearer credential (injected by the web gateway server-side, never held by the browser), which is an evaluation boundary rather than multi-operator identity, and ingress TLS remains the operator's reverse-proxy concern. The internal Checker listener is separate, requires a bearer token whenever it is not loopback-bound, and can additionally require TLS/mTLS via operator-supplied PEM files.

## Reporting a Vulnerability

Use GitHub's private vulnerability-reporting flow when it is available for this repository. Do not open a public issue containing exploit details, credentials, private target information, or proof-of-concept material that would increase risk.

If private vulnerability reporting is not available, do not publish exploit details before the maintainer has established a private channel for receiving them. Reports are acknowledged on a best-effort basis with a target of acknowledgement within 7 days; please allow time for a fix before any public disclosure.

## Secrets and Logging

- Never commit real credentials, access tokens, API keys, or production secrets.
- Local secret-bearing `.env` files must remain untracked.
- Logs must not intentionally expose credentials, tokens, authorization material, or sensitive URL components.
- Sanitized evidence should be used in issues and pull requests.

## Network-Probe Threat Model

The checker initiates outbound requests to user-provided targets. That capability makes the following first-class security concerns (implemented and tested in the Rust Checker destination policy, transport bounds, and internal bearer-authenticated listener):

- server-side request forgery (SSRF),
- DNS rebinding,
- redirect validation,
- private, loopback, link-local, and reserved-address blocking,
- cloud metadata endpoint access,
- explicit target-port policy,
- bounded response-body processing,
- bounded request duration,
- bounded redirect count,
- bounded concurrency and resource use.

These controls are necessary but not sufficient for safe public exposure. Multi-operator identity/authorization, TLS ingress, and operational quotas remain required before any non-loopback deployment claim.

## Security Fixes

Security fixes should include regression evidence at the cheapest meaningful layer: domain/unit tests for policy, adapter tests for network behavior, contract tests for exposed semantics, and integration tests only where cross-runtime behavior is required.
