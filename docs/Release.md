# Release

This document describes the maintainer release flow for this repository.

The release automation is driven by the GitHub Actions workflow in [../.github/workflows/release.yml](../.github/workflows/release.yml), which runs when a tag matching `v<major>.<minor>.<patch>` is pushed.

## What The Release Workflow Does

When you push a semantic version tag such as `v0.44.1`, the release workflow:

1. Runs the test job.
2. Builds the cross-platform binaries and their zip assets in the reusable
   [build-dist.yml](../.github/workflows/build-dist.yml), attests their build provenance with
   [GitHub artifact attestations](https://docs.github.com/en/actions/concepts/security/artifact-attestations)
   (SLSA v1.0 Build Level 3), and verifies the attestations. A zip whose provenance does not
   verify stops the release here.
3. Creates the GitHub Release **as a draft**, with the zip assets and the attestation bundle
   `idp-scim-sync.intoto.jsonl` attached.
4. In parallel: publishes the container images and the AWS SAM application.
5. **Publishes the GitHub Release and marks it latest**, only when every job above has succeeded
   and the draft holds the zip assets and the attestation bundle.

```mermaid
flowchart LR
    T["test"] --> B["build<br/>(build-dist.yml: build, attest, verify)"]
    B --> D["create-github-release<br/>(draft)"]
    B --> C["container_image"]
    D --> S["aws_sam"]
    D --> PUB["publish-github-release<br/>(draft → published, latest)"]
    C --> PUB
    S --> PUB
```

If any job fails, the release stays a draft: users never see a release with missing images,
provenance or SAM version.

The build, attestation and verification can be tried without releasing: the
[Build Distribution (dry run)](../.github/workflows/build-dist-dry-run.yml) workflow runs them on
every pull request that changes the release build, and on demand from the Actions tab. It
publishes nothing. Fix the cause and re-run the failed jobs, then the publish job runs.

## Before Tagging

Before creating the tag, make sure at least these items are done:

* The branch contains the final code you want to release.
* [Whats-New.md](Whats-New.md) includes the user-facing release notes.
* Relevant user documentation such as [README.md](../README.md), [AWS-SAM.md](AWS-SAM.md), and [Configuration.md](Configuration.md) reflects the release.
* Local verification has been performed.

Recommended checks:

```bash
make go-fmt
make build
make test
```

## Tag Format

Use semantic version tags in the form:

```text
v<major>.<minor>.<patch>
```

Examples:

* `v0.44.1`
* `v0.45.0`
* `v1.0.0`

## Create And Push The Tag

Annotated tag example:

```bash
git tag -a v0.44.1 -m "release v0.44.1"
git push origin v0.44.1
```

If your team requires signed tags, create the tag with `-s` instead of `-a`.

## After Pushing

After the tag is pushed, monitor these outcomes:

* The draft GitHub Release, with the assets uploaded from `dist/assets`
* Container image publish job completion
* The attestation bundle (`idp-scim-sync.intoto.jsonl`) uploaded to the draft; users verify
  the zips as described in [SECURITY.md](../SECURITY.md#verifying-release-artifacts)
* AWS SAM publish job completion
* The `Publish Github Release` job, which turns the draft into the latest release

**Never move or re-push a tag.** The Go module proxy and checksum database record a version the
first time it is fetched, so a moved tag breaks `go get` for that version. "Re-run failed jobs"
runs the workflow file as it was at the tag. If the failure is in the workflow itself, fix it on
`main` and release the next patch version.

If the release includes a public serverless update, verify the published application page in the AWS Serverless Application Repository after the workflow finishes.

## Related Documentation

* [Whats-New.md](Whats-New.md)
* [Development.md](Development.md)
* [AWS-SAM.md](AWS-SAM.md)
