# Security Policy

This project participates in the [OpenSSF Scorecard](https://github.com/ossf/scorecard) program and ships with several security controls enabled by default:

* [![OpenSSF Scorecard](https://api.securityscorecards.dev/projects/github.com/slashdevops/idp-scim-sync/badge)](https://securityscorecards.dev/viewer/?uri=github.com/slashdevops/idp-scim-sync) — continuous Scorecard analysis (`.github/workflows/scorecard.yml`).
* [![CodeQL](https://github.com/slashdevops/idp-scim-sync/actions/workflows/codeql.yml/badge.svg)](https://github.com/slashdevops/idp-scim-sync/actions/workflows/codeql.yml) — CodeQL SAST on every push and PR (`.github/workflows/codeql.yml`).
* `govulncheck` runs in the `Build` workflow and blocks PRs that introduce known Go vulnerabilities.
* All GitHub Actions are pinned by full commit SHA; container base images are pinned by `@sha256` digest.
* Release binaries ship with SLSA v1.0 Build Level 3 provenance, as [GitHub artifact attestations](https://docs.github.com/en/actions/concepts/security/artifact-attestations) (see [Verifying release artifacts](#verifying-release-artifacts) below).
* Container images published to `ghcr.io/slashdevops/idp-scim-sync` are signed with Cosign keyless (Sigstore).

## Supported Versions

The project follows the latest Go release line and updates its dependencies on a continuous basis. Only the most recent minor version receives security fixes.

| Version | Supported          |
| ------- | ------------------ |
| 0.46.x  | :white_check_mark: |
| 0.45.x  | :x:                |
| 0.44.x  | :x:                |
| 0.43.x  | :x:                |
| 0.42.x  | :x:                |
| 0.32.x  | :x:                |
| 0.31.x  | :x:                |
| 0.30.x  | :x:                |
| 0.2.x   | :x:                |
| 0.1.x   | :x:                |
| 0.0.x   | :x:                |

## Security advisories

Published advisories, with the affected versions and what to do, are listed under
[Security advisories](https://github.com/slashdevops/idp-scim-sync/security/advisories). Each one
also has an entry in [What's New](docs/Whats-New.md) for the release that fixes it.

## How credentials are handled

The programs handle two credentials: the AWS SSO SCIM access token and the Google Workspace
service-account key. From v0.46.0:

* both are held in a type that never renders its value, whatever prints or logs it;
* every byte the programs' own code writes — logs, errors, command output, the Lambda error payload — passes
  a writer that removes any credential the process holds, in any encoding a log handler applies;
* lint rules and tests make bypassing either a build failure.

[docs/Architecture.md](docs/Architecture.md#-credential-handling-and-output-redaction) describes the
design and its limits. Debug logging is credential-safe, but it still records user and group data
from your directory, so keep it short-lived.

## Reporting a Vulnerability

Use the [Project Issues → Vulnerability template](https://github.com/slashdevops/idp-scim-sync/issues/new/choose) to report a security issue. For sensitive reports, please use [GitHub's private vulnerability reporting](https://github.com/slashdevops/idp-scim-sync/security/advisories/new) instead of a public issue.

## Verifying release artifacts

Every release ships build provenance for its binary zips, and its container images are signed with
Cosign keyless (Sigstore).

### Binary release zips (GitHub artifact attestations), from v0.46.4

The zips are built and attested by the reusable workflow
[`.github/workflows/build-dist.yml`](.github/workflows/build-dist.yml), which signs one
[SLSA v1 build provenance](https://slsa.dev/spec/v1.0/provenance) attestation covering every zip
with a short-lived Sigstore certificate. Running the build in a reusable workflow is what makes it
[SLSA v1.0 Build Level 3](https://docs.github.com/en/actions/how-tos/secure-your-work/use-artifact-attestations/increase-security-rating).

Verify a downloaded zip with the [GitHub CLI](https://cli.github.com/manual/gh_attestation_verify):

```shell
gh attestation verify idpscim-linux-amd64.zip \
  --repo slashdevops/idp-scim-sync \
  --signer-workflow slashdevops/idp-scim-sync/.github/workflows/build-dist.yml \
  --source-ref refs/tags/v0.46.4 \
  --deny-self-hosted-runners
```

* `--signer-workflow` requires the attestation to come from the release build workflow.
* `--source-ref` requires it to come from that release tag. Leave it out and an attestation from
  a test build of the same workflow on a branch or pull request is accepted too.

The command fetches the attestation from GitHub. To verify offline, download
`idp-scim-sync.intoto.jsonl` from the same release and add `--bundle idp-scim-sync.intoto.jsonl`.
With `--bundle`, `--repo` is compared only with the name recorded in the certificate, so it cannot
detect a renamed repository; prefer the online check when you can.

### Binary release zips up to v0.46.3 (SLSA provenance)

Releases up to v0.46.3 were attested with
[slsa-github-generator](https://github.com/slsa-framework/slsa-github-generator), now archived, and
ship `multiple.intoto.jsonl`. Verify them with the last release of the archived
[`slsa-verifier`](https://github.com/slsa-framework/slsa-verifier):

```shell
go install github.com/slsa-framework/slsa-verifier/v2/cli/slsa-verifier@v2.7.1

# From the directory where you downloaded the assets
slsa-verifier verify-artifact \
  --provenance-path multiple.intoto.jsonl \
  --source-uri github.com/slashdevops/idp-scim-sync \
  --source-tag v0.46.3 \
  idpscim-linux-amd64.zip
```

A successful run prints `PASSED: SLSA verification passed`. Its successor,
[slsa-framework/verifier](https://github.com/slsa-framework/verifier), reads these files too, with
a different command line.

### Container images (Cosign keyless)

Verify the signature on the published multi-arch manifest:

```shell
# Install cosign (one-time)
go install github.com/sigstore/cosign/v2/cmd/cosign@latest

cosign verify \
  --certificate-identity-regexp '^https://github\.com/slashdevops/idp-scim-sync/\.github/workflows/' \
  --certificate-oidc-issuer 'https://token.actions.githubusercontent.com' \
  ghcr.io/slashdevops/idp-scim-sync:v0.45.0
```

Cosign prints the verified signature, certificate, and transparency-log entry.
