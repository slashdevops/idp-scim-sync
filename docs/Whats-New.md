# What's New

This document tracks notable changes, new features, and bug fixes across releases.

## v0.46.5

### The AWS SAM publish step retries throttling (targeting `v0.46.5`, patch)

The `v0.46.4` release published its AWS SAM application, then failed to make it public: the
Serverless Application Repository answered the next `ListApplications` call with
`TooManyRequestsException`. The step piped the AWS CLI into `jq` without `pipefail`, so the error
was hidden. The application ID came out empty, and the following step failed with `argument
--application-id: expected one argument`. Re-running the job completed the release.

The SAM workflow now retries throttled calls (`AWS_RETRY_MODE=adaptive`, `AWS_MAX_ATTEMPTS=10`),
runs every step with `pipefail`, and stops with a clear error if the application is not found. The
programs are unchanged.

## v0.46.4

### Release provenance moves to GitHub artifact attestations (targeting `v0.46.4`, patch)

**Why.** Release zips were attested with
[slsa-github-generator](https://github.com/slsa-framework/slsa-github-generator), and users verified
them with [slsa-verifier](https://github.com/slsa-framework/slsa-verifier). Both projects are now
archived. Their last releases run actions built for Node.js 20, which GitHub has deprecated, and
will not be updated
([#692](https://github.com/slashdevops/idp-scim-sync/issues/692)). Their archive notice recommends
GitHub artifact attestations.

**What changed.** The release zips are now built, attested and verified in a reusable workflow,
[`build-dist.yml`](../.github/workflows/build-dist.yml), with
[`actions/attest`](https://github.com/actions/attest). Building inside a reusable workflow keeps the
provenance at SLSA v1.0 Build Level 3. Each release ships one attestation covering every zip:

* stored in GitHub, and verified with `gh attestation verify`;
* also attached to the release as `idp-scim-sync.intoto.jsonl`, a Sigstore bundle, for offline
  verification. It replaces `multiple.intoto.jsonl`.

The release workflow verifies every zip against its attestation before it creates the release. A
new dry-run workflow runs the same build, attestation and verification on pull requests that change
the release build, without publishing anything.

**Impact on users.** How you verify a release zip changes from v0.46.4 on. See
[Verifying release artifacts](../SECURITY.md#verifying-release-artifacts):

```shell
gh attestation verify idpscim-linux-amd64.zip \
  --repo slashdevops/idp-scim-sync \
  --signer-workflow slashdevops/idp-scim-sync/.github/workflows/build-dist.yml \
  --source-ref refs/tags/v0.46.4 \
  --deny-self-hosted-runners
```

Releases up to v0.46.3 keep their `multiple.intoto.jsonl`, and the archived `slsa-verifier` v2.7.1
still verifies them. Container images are unchanged: still signed with Cosign keyless. The programs
themselves are unchanged.

## v0.46.3

### Removing a group no longer stops every sync with `404 GROUP does not exist` (targeting `v0.46.3`, patch)

**The bug.** Reported in
[#689](https://github.com/slashdevops/idp-scim-sync/issues/689). When a group left the sync,
because it was deleted in Google Workspace, renamed, or no longer matched `gws_groups_filter`, the
next run deleted it from AWS IAM Identity Center and then tried to remove its members from it, one
patch per group. AWS answers a patch on a group that does not exist with `404 GROUP does not
exist`, so the run stopped before it stored the new state:

```text
error removing groups members from SCIM provider: scim: error patching group: statusCode: 404, errCode: , errMsg: GROUP does not exist.
```

The group stayed in the state file, so every later run tried again and failed the same way. A run
that deleted the group and then failed for any other reason, such as throttling or a Lambda
timeout, ended in the same place. A user who left every synced group followed the same pattern:
the run deleted the user and then patched each group to remove them. AWS does not document what it
answers to that, so it is now skipped as a precaution too.

The first sync, which reads AWS instead of the state file, was not affected. Neither were groups
with no members.

**Impact.** Until the failure was cleared by editing the state file, membership removals that came
after the failing group, and every state update, were skipped. A member removed from a group in
Google could keep that access in AWS.

**The fix.** Members are removed one by one only while both the group and the user stay in the
sync. A group or user that leaves it is deleted from AWS as a whole, and AWS documents that this
removes the access it granted ([Delete groups](https://docs.aws.amazon.com/singlesignon/latest/userguide/deletegroups.html),
[Delete users](https://docs.aws.amazon.com/singlesignon/latest/userguide/deleteusers.html)), so the
sync no longer sends those patches. Members removed from a group
that stays, by users who stay, are still removed as before. This also saves one AWS call per
deleted group and per group of a deleted user.

**Upgrading.** No action is needed. Hash values and the state file format are unchanged. A
deployment that is failing with the error above recovers on its first run after the upgrade,
without editing the state file.

**Dependencies.** `aws-sdk-go-v2` v1.51.1, `aws-sdk-go-v2/config` v1.34.2,
`aws-sdk-go-v2/credentials` v1.22.2, `aws-sdk-go-v2/service/s3` v1.119.2,
`aws-sdk-go-v2/service/secretsmanager` v1.53.2, `go-viper/mapstructure/v2` v2.6.0, and their
indirect dependencies. CI uses `golangci/golangci-lint-action` v10.0.0 and
`softprops/action-gh-release` v3.1.0.

## v0.46.2

### Groups with no members no longer re-run the membership sync every time (targeting `v0.46.2`, patch)

**The bug.** Reported in
[#680](https://github.com/slashdevops/idp-scim-sync/issues/680). Every run after the first one
compares the Google Workspace groups-members with the copy in the state file. A group with no
members was written to the state only if the state already held it with zero members. Two cases
could therefore leave a group out of the state for good:

* a group lost its last member in Google after the first sync;
* an empty group joined the sync scope after the first sync, because it was newly created or newly
  matched by `gws_groups_filter`.

From then on, every run logged `provider groups-members and state groups-members are different`
and redid the full membership comparison. The groups-members `items` count in the state file stayed
below the groups `items` count.

**Impact.** The cost was a WARN log line and extra work on every run. AWS was always correct: no
SCIM calls were made while a run was stuck, and removing a group's last member in Google still
removed that member in AWS.

**The fix.** A group with no members in Google is now always written to the state with zero
members, whatever the state held before. Members to remove from AWS are still worked out from
the state, so access is still revoked when a group empties.

**Upgrading.** No action is needed. Hash values are unchanged. The state file now also lists empty
groups. A deployment affected by this bug writes them on its first run after the upgrade, and the
warning stops from the run after that.

**Dependencies.** `aws-sdk-go-v2/config` v1.33.27, `aws-sdk-go-v2/credentials` v1.21.8,
`aws-sdk-go-v2/service/sts` v1.55.0, and `smithy-go` v1.29.0.

## v0.46.1

### Container images for the credential fix, and a release that stays a draft until complete (targeting `v0.46.1`, patch)

**v0.46.0 published no container images.** GitHub's `ubuntu-latest` runner moved to Ubuntu 26.04,
which no longer has the `qemu-user-static` package, so the image job failed while installing its
tools. The binaries, the AWS SAM application and the provenance of v0.46.0 were published. **If
you run the container images, use v0.46.1**: it is the first image release with the fix for
[GHSA-5w7p-3h59-m3x5](https://github.com/slashdevops/idp-scim-sync/security/advisories/GHSA-5w7p-3h59-m3x5).
The program itself does not change from v0.46.0.

* **Cross-architecture builds on Ubuntu 26.04.** The workflow installs `qemu-user-binfmt`, which
  registers the now statically linked `qemu-user` with the fix-binary flag that container builds
  need, and checks the arm64 handler before building.
* **The GitHub release is created as a draft**, and a final job publishes it and marks it latest only
  after the container images, the SLSA provenance and the AWS SAM publish have all succeeded. A
  failed job now leaves a draft instead of a public release with missing parts. See
  [Release.md](Release.md).
* **Runners are pinned to `ubuntu-26.04`** instead of `ubuntu-latest`, so the next image change is a
  deliberate edit, not a surprise during a release.
* **Actions updated** to their latest releases, pinned by commit SHA:
  `aws-actions/configure-aws-credentials` v6.3.2 and `softprops/action-gh-release` v3.0.5. All other
  actions were already on their latest release.
* **`govulncheck` checks with the project's Go.** `golang/govulncheck-action` defaults its Go version
  to `stable`, which overrode `go.mod`, so the vulnerability scan ran on the newest Go release
  instead of the one the binaries are built with.
* **The AWS SAM job pins Python 3.14**, the version it was already using, instead of whatever the
  runner image has in `PATH`.

## v0.46.0

### 🔒 Security: credentials could reach the logs (`v0.46.0`, minor)

> [!IMPORTANT]
> **If you ever ran `idpscim` with debug logging** (`--debug`, `--log-level debug`, or
> `IDPSCIM_LOG_LEVEL=debug` in the Lambda function), its logs may hold your **AWS SSO SCIM access
> token** and, in Lambda, your **Google Workspace service-account key**. Upgrade to v0.46.0,
> **rotate both credentials**, and delete the affected log streams. See *What to do* below.
>
> Reported privately by **Rathnadeepan (HotWater) / HotWater-015** — thank you.
> Advisory: [GHSA-5w7p-3h59-m3x5](https://github.com/slashdevops/idp-scim-sync/security/advisories/GHSA-5w7p-3h59-m3x5).

#### What leaked, and when

* **At debug level, v0.30.0 through v0.45.1:** `idpscim` logged its whole configuration (`app config`)
  and every viper setting (`viper config`). The configuration carried the SCIM access token, and in
  Lambda the service-account key fetched from AWS Secrets Manager, private key included. Earlier
  releases logged the same values at trace level.
* **At the default level, CLI with `--use-secrets-manager`:** the key fetched from Secrets Manager
  was used as a *file path*, so the run failed with an error that printed the whole key
  (`cannot read google workspace service account file: open {"type":"service_account",…`).
* At info level and above, the Lambda function logged neither.

#### What to do

1. Upgrade to v0.46.0.
2. If any affected log could hold a credential, **rotate the SCIM access token** (IAM Identity
   Center → Settings → Automatic provisioning) and **the service-account key** (Google Cloud console →
   the service account → Keys), and update the secrets in AWS Secrets Manager.
3. Find and delete the affected log streams. For the Lambda function, this CloudWatch Logs Insights
   query over its log group lists them. It matches the configuration dump every affected version
   wrote at debug (trace before v0.30.0) and the Secrets Manager CLI error, and nothing v0.46.0
   writes, so a stream flagged by it predates the upgrade:

   ```text
   fields @timestamp, @logStream
   | filter @message like /viper config|service account file: open \{/
   | stats count(*) by @logStream
   ```

   Also check anywhere else the output went: CI logs, terminal recordings, log shippers.
4. Until you upgrade, do not run at debug level, and restrict who can read the log group.

#### What changed: credentials can no longer reach any output

The fix removes the two debug dumps, then makes a repeat structurally impossible:

* **Credentials are a type that cannot be printed.** The SCIM access token and the service-account
  key are held as `secret.String` from the moment they are read — from a flag, an environment
  variable, the config file, a key file or Secrets Manager. Every `fmt` verb, `slog`, JSON and YAML
  render it as `[REDACTED]`.
* **The configuration is logged through an allow-list.** The `app config` debug line remains,
  showing `aws_scim_access_token_set=true` and `gws_service_account_set=true` instead of the values.
* **Every byte the programs write passes a redacting writer.** Log records, cobra's usage and error output,
  the `log` package (which the Lambda runtime client uses to log a failed invocation), `idpscimcli`'s
  command output and the error returned to the Lambda Runtime API all go through it. It removes every
  registered credential, including its JSON-escaped and quoted forms and each line of the private key.
  A clean log line costs about 20 ns and no allocation.
* **The build enforces it.** Lint rules forbid writing around the redacting writer (direct
  `fmt.Print`, `os.Stdout`/`os.Stderr`, `log.Print`, `cobra.CheckErr`, `viper.AllSettings`, AWS SDK
  and HTTP client wire logging). A test keeps an exact inventory of the few places a credential is
  unwrapped to be used, and another fails if a credential is added to the configuration as a plain
  string. An end-to-end test runs both binaries, and the Lambda path against a fake Runtime API,
  across every credential source, log level and format, and fails if a credential appears anywhere
  in their output.

The redaction types come from a new dependency,
[`github.com/slashdevops/secret`](https://github.com/slashdevops/secret) v0.0.1: a
standard-library-only package, Apache-2.0, maintained alongside this project and usable by any Go
program that handles credentials.

Sync results, the state file and its hashes are unaffected (`internal/model/golden_hash_test.go`
passes unchanged), and so are the AWS and Google API calls made.

#### Behaviour changes you may notice

* **CLI with `--use-secrets-manager` now works.** The Secrets Manager value is used as the key itself.
  If it is not JSON it is still taken as a path to the key file, so a secret that stored a path keeps
  working. In Lambda the value is always the key, as before.
* **Errors are a log record.** A failed run now ends with one log record on stderr (`sync failed`
  or `command failed`, in your log format) instead of cobra's plain `Error: …` line, which was printed
  twice. Usage still follows it on stderr, and the exit status is still 1.
* **A key passed where its path belongs is refused** with an error that does not repeat it:
  `--gws-service-account-file` takes a path, never the key's content.
* **`--aws-scim-access-token` on the command line** is visible to other users in the process list and
  is kept in your shell history. Prefer `IDPSCIM_AWS_SCIM_ACCESS_TOKEN` or AWS Secrets Manager.

### Go 1.27.2 and a dependency refresh that clears five HTTP/2 advisories (`v0.46.0`, minor)

Maintenance only: no code changed, and sync results, the state file and its hashes are unaffected
(`internal/model/golden_hash_test.go` passes unchanged).

* **Go 1.27.2.** The `go` directive moves from `1.27.1` to `1.27.2`. Every CI job resolves the
  toolchain from `go.mod`, so the only workflow change is the linter below.
* **`golangci-lint` is no longer pinned in the `Build` workflow; it now runs the latest release.**
  The pinned v2.13.1 cannot read the export data Go 1.27.2 writes and fails every package with
  `export data version 5 is greater than maximum supported version 4`. Following the latest release
  stops the linter from going stale against the toolchain; the trade-off is that a new linter
  release can fail CI with no change in the repository. Use v2.14.0 or newer locally.
* **`golang.org/x/net` v0.59.0 → v0.61.0 (indirect).** `govulncheck` was failing the `Build`
  workflow on every dependency pull request because v0.59.0 carries five HTTP/2 advisories that
  `govulncheck` reports as reachable from this code (for example through `pkg/aws/scim.go`):
  [GO-2026-6603](https://pkg.go.dev/vuln/GO-2026-6603),
  [GO-2026-6610](https://pkg.go.dev/vuln/GO-2026-6610),
  [GO-2026-6611](https://pkg.go.dev/vuln/GO-2026-6611),
  [GO-2026-6612](https://pkg.go.dev/vuln/GO-2026-6612) and
  [GO-2026-6617](https://pkg.go.dev/vuln/GO-2026-6617), all fixed in v0.60.0. `make go-mod-update`
  only upgrades direct dependencies, so this one was raised explicitly.
* **Direct dependencies**, via `make go-mod-update`: `aws-sdk-go-v2` v1.47.3 (with `config` v1.33.9,
  `credentials` v1.20.9, `s3` v1.114.3, `secretsmanager` v1.50.4), `golang.org/x/sync` v0.24.0 and
  `google.golang.org/api` v0.301.0. No majors, no module-path changes.
* **`cloud.google.com/go/auth` v0.24.1 (indirect).** `google.golang.org/api` v0.301.0 asks for an
  untagged pre-release commit of this module; it is pinned to the tagged v0.24.1 release instead, so
  the Google authentication path does not run on an unreleased commit.

Verified with `go mod verify`, `govulncheck` (0 vulnerabilities called), `golangci-lint` (0 issues),
regenerated mocks (no diff) and the full `-race` suite.

### Go 1.27.1, dependency refresh, three crash fixes, and new architecture documentation (`v0.46.0`, minor)

> [!IMPORTANT]
> This release fixes three crash paths that could **permanently stall the sync**, and changes the
> element ordering inside the state file. Expect one larger-than-usual set of updates on the first run
> after deploying, then a return to normal. No configuration change is required.

#### 🐛 Crash fixes (the important part)

Three code paths panicked on data that Google Workspace and AWS IAM Identity Center legitimately
return. Because the state file is only written after a *successful* run, a panic meant the next
scheduled invocation re-read the same record and panicked again — so a single malformed directory
entry could block all synchronization indefinitely, with no self-recovery.

* **A SCIM user with no email address crashed membership resolution.**
  `internal/scim.GetGroupsMembers` indexed `user.Emails[0]` without a guard. `buildUser` only keeps
  addresses flagged primary, so an AWS SCIM user with `"emails": []` — or with addresses but none
  marked primary — produced a nil slice and `index out of range [0] with length 0`. AWS does return
  that shape for users created without an email. Now resolved through a helper that prefers the
  primary address and falls back to the first, so no address is ever silently dropped.

* **A Google user without a family name crashed hashing.**
  `idp.buildUser` and `scim.buildUser` return `nil` to reject a record that AWS SCIM would refuse
  (missing name, given name, family name, primary email, or SCIM id), logging the reason as they do.
  Three callers stored that `nil` instead of honouring it, and it then reached `SetHashCode`, whose
  sort comparator dereferences every element. All three now skip and warn, matching the behaviour
  `GetGroups` already had for duplicate group names — one unusable record can no longer stop every
  other user from syncing.

  As defence in depth, `SetHashCode` now also drops `nil` elements from its hash input. A nil-safe
  comparator alone would not have been enough: `gob` panics outright on a nil pointer, so the failure
  would simply have moved into `MarshalBinary`.

* **A persistent 409 Conflict could exhaust the stack.**
  `pkg/aws.CreateOrGetUser` and `CreateOrGetGroup` cleared `externalId` and called themselves with no
  attempt limit. If AWS kept answering 409 while the follow-up lookup kept returning nothing, the
  recursion was unbounded. Both now retry exactly once — which is what their comments always
  described — and return the new `ErrConflictUnresolved` afterwards.

#### ⬆️ Go 1.27.1

The `go` directive moves from `1.26.5` to `1.27.0`. No workflow changes were needed: every CI job
already resolves the toolchain from `go.mod`.

Applied the Go 1.27 modernizers via `go fix ./...`: dropped a redundant loop-variable
re-declaration, and adopted the new **struct-literal field selectors** language feature in two
composite literals.

Every Go 1.27 behavioural change was checked against this codebase, and none affects it:

| Change | Assessment |
| --- | --- |
| `encoding/json` now backed by v2 | The v1 API still sorts map keys (verified empirically). The state file contains no map fields, and hashing uses `gob`, not JSON. |
| Timer channels always unbuffered | No `time.After`, `time.NewTimer`, `time.NewTicker` or `time.Tick` anywhere. |
| `http.Response.Body` drains on `Close` | Beneficial — improves connection reuse in `pkg/aws`. Nothing aborts a body early. |
| Stricter `//go:linkname` validation | No `linkname` and no `unsafe` import. |
| HTTP/2 server priorities | Server-side only; this is a client. |
| `SSL_CERT_FILE` / `SSL_CERT_DIR` on macOS | Affects local development only; noted in [Development.md](Development.md). |

Free wins with no code change: Go 1.27's size-specialized allocator cuts the cost of objects under
80 bytes by up to 30 %, which suits a codebase that allocates very large numbers of small `Member`,
`Group` and `Email` values.

The `omitzero` modernizer was **deliberately not applied**: `omitempty` and `omitzero` differ for
`false`, `0` and empty-but-non-nil slices, and `internal/model` uses `omitempty` on around 40 fields
that are serialized into the state file.

#### 📦 Dependencies

All 8 direct dependencies with updates available moved forward; no majors, no module-path changes.
`aws-lambda-go` v1.55.0, `aws-sdk-go-v2` v1.45.1 (with `config` v1.33.1, `credentials` v1.20.1, `s3`
v1.109.1, `secretsmanager` v1.46.1), `testify` v1.12.1, `google.golang.org/api` v0.295.0. Verified
with `go mod verify`, `govulncheck` (0 vulnerabilities called), regenerated mocks, and the full
`-race` suite.

#### ⚡ Concurrency and cancellation

Three fan-outs used the same hand-rolled `sync.WaitGroup` + channel-semaphore + buffered-error-channel
shape. It had no cancellation — one failure left every sibling running, spending upstream API quota on
results that were then discarded — and it silently dropped every error after the first.

`pkg/google.ListGroupMembersBatch`, `internal/idp.GetUsersByGroupsMembers` and
`internal/setup.Secrets` now use `errgroup.WithContext` with explicit limits, matching the idiom
`internal/scim` already used. The first failure cancels the rest.

`internal/setup.Secrets` additionally takes a `context.Context` instead of calling
`context.Background()` internally, so the four Secrets Manager reads can actually be abandoned when a
Lambda approaches its deadline rather than running until the runtime freezes the environment.

#### 🔀 State-file element ordering (one-off diff)

`GetUsersByGroupsMembers` assembled its result by ranging a map, so the order changed on every run.
The hash was unaffected — container hashes sort a copy before hashing — but the state file preserves
slice order, so **every** sync wrote a large spurious diff against the previous S3 object. The result
is now sorted by primary email.

Relatedly, the six `sort.Slice` calls in `internal/model` became `slices.SortStableFunc`. `sort.Slice`
is unstable, and four of these sort by a key that is not guaranteed unique (`HashCode`, `IPID`), which
left the order of tied elements — and therefore the hash of a set containing ties — unspecified.

Both changes ship together so there is only one reordering diff, not two.

A new [`golden_hash_test.go`](../internal/model/golden_hash_test.go) pins ten hash values against a
fully-populated fixture and round-trips it through both `gob` and JSON. **All ten are unchanged by
this release** — the hashing scheme itself did not move, only the order elements appear in the file.

#### 🔧 Correctness and style

* `err.Error() != "EOF"` string comparisons in the state-file decode path (8 sites) became
  `errors.Is(err, io.EOF)`. `gob` can return both `io.EOF` and `io.ErrUnexpectedEOF`; the string
  comparison caught only the first, so a genuinely truncated state file could be reported as a decode
  failure while a wrapped EOF was mistaken for one.
* Errors wrapped with `%v` instead of `%w` in `pkg/google` and `pkg/aws/secretsmanager` (6 sites) —
  which severed the chain that `internal/core` relies on via `errors.AsType`.
* **Log levels `fatal` and `panic` now work.** `config.Validate` has always accepted them — `logrus`
  leftovers predating the move to `log/slog`, which has no equivalent — but the logger handled
  neither, so they fell through to `info` while emitting a misleading "unknown log level" warning.
  They now map to `slog.LevelError`. The `--log-level` help text also advertised a `trace` level that
  was never valid.
* `buildCreateUserRequest` and `buildPutUserRequest` were ~150 lines of near-identical mapping
  differing only in `ID`, so adding a synced attribute meant editing both and forgetting one would
  make creates and updates disagree. Now one shared mapping.
* `cmd/idpscimcli` carried a 35-line copy of the logger setup; it now shares `setup.Logger`.
* 22 sentinel errors declared with `fmt.Errorf` and no format verbs became `errors.New`; naked
  returns removed from `internal/core/reconciling.go` and `internal/model/operations.go`; a parameter
  shadowing the `max` builtin renamed; `pkg/aws`'s path constants now actually used at all 18 call
  sites, via `path.Join` (which also means an id containing a slash can no longer forge extra path
  segments).

#### 🧪 CI and tooling

* **Codecov has been receiving nothing — two causes, one still open.** `build.yml` uploaded
  `./coverage.out`, but the Makefile writes coverage to `build/coverage.txt`. That path never existed
  in CI, so codecov found zero files on every run. Fixed, and confirmed against a real CI run: it now
  reports `Found 1 coverage files to report`.

  The upload then fails for a **second** reason: `main` is a protected branch, and codecov requires a
  token for protected branches — `Token required because branch is protected`. The `CODECOV_TOKEN`
  repository secret does not exist. The workflow now passes `token: ${{ secrets.CODECOV_TOKEN }}`, so
  **adding that secret completes the fix**; until then the coverage badge stays stale.
  `fail_ci_if_error` is deliberately left false so a missing token cannot break the build — the
  trade-off being that the failure stays quiet, which is how the wrong path went unnoticed.
* Added a committed [`.golangci.yml`](../.golangci.yml) and a **Lint job** to CI. The contributor
  checklist already required `golangci-lint`, but with no config each runner used its own defaults, so
  results were not reproducible. **The lint baseline is now 0 issues**, down from 18, against a
  stricter configuration.
* Closed 21 missing doc comments on exported symbols, as the Google style guide requires.
* `internal/setup` had no tests at all despite wiring everything together; it now has four.
* Fixed two tests that called `os.Remove(os.TempDir())` — attempting to delete the shared system temp
  directory, failing silently only because `/tmp` is never empty — and three subtests in
  `pkg/aws/config_test.go` that passed only because `os.Setenv` leaked credentials between them. All
  now use `t.Setenv` / `t.TempDir()` and pass individually as well as in file order.

#### 📚 Documentation

Three new guides, with 10 mermaid diagrams so architecture is reviewable in a diff rather than as
binary exports:

* **[Architecture.md](Architecture.md)** — system context, package topology, the sync algorithm, the
  reconciliation model, the hashing scheme, state-file lifecycle, how SCIM membership is inferred,
  concurrency limits, and failure modes.
* **[Implementation-Guide.md](Implementation-Guide.md)** — the invariants that are easy to break, a
  step-by-step for adding a synced user attribute, testing conventions, and state-file compatibility
  rules.
* **[User-Manual.md](User-Manual.md)** — end-to-end deployment and operations, with troubleshooting.

Also: every package comment expanded (`internal/core`'s described `internal/deepcopy`);
[State-File-example.md](State-File-example.md) now explains what is hashed and why, and that deleting
the state file is safe; [Development.md](Development.md) updated for Go 1.27 and the lint gate;
[Configuration.md](Configuration.md) documents the log levels; and the README gains a Quick Start, an
architecture diagram, a Contributing section, and links to all 14 docs instead of 5.

#### 🔎 Panics now name the record that caused them

Go 1.27 prints `runtime/pprof` goroutine labels in traceback headers. Every bounded fan-out now tags
its goroutines, and so does the sync goroutine itself, so a panic in CloudWatch reads:

```
goroutine 42 [running] {sync: "users", user: "zoe@example.com"}:
```

instead of leaving you to bisect the directory. The crash fixes above were exactly this shape — an
`index out of range` inside a worker, with no indication of which record.

Labels: `sync=root` + `codeVersion` on the sync itself, `sync=users` + `user` on the user fan-out,
`sync=group-members` + `group` on the Google members fan-out, and `sync=scim-group-members` + `user`
on the SCIM membership inversion.

Purely additive instrumentation: no control flow, no API, no hashing, no state-file change. Cost is
~29 ns and 104 B per goroutine, which is noise against a network round-trip. Opt out with
`GODEBUG=tracebacklabels=0`.

> [!NOTE]
> Implemented with `pprof.SetGoroutineLabels`, **not** `pprof.Do`. `pprof.Do` defers restoring the
> previous label set, and on a panic those defers run during unwinding before the runtime prints the
> traceback, so the labels are gone exactly when they are needed. `runtime.Stack` shows them either
> way, so the broken version verifies fine by accident. A test guards the distinction.

#### 🧮 Canonical hash ordering (one-off membership reconciliation)

> [!IMPORTANT]
> This changes the `groupsMembers` container hash, which the sync **reads**. The first run after
> deploying performs one membership reconciliation pass; subsequent runs are stable. Group and user
> hashes are unchanged, so groups and users do **not** re-sync.

Every hash in `internal/model` is a `gob` encoding, and the hand-written `MarshalBinary` methods walk
their `Resources` slices in slice order. Arrival order is therefore part of the hash unless it is
normalised first — and it must be, because the identity-provider fan-outs and the SCIM membership
inversion all build their slices from maps, whose iteration order is randomised.

The normalisation was inlined per method, and two places had drifted:

* **`GroupsMembersResult` sorted its outer slice but not the members nested inside each entry.**
  `GroupMembers.MarshalBinary` walks its own members in slice order, so member order *within* a group
  reached the bytes of the enclosing hash — while `GroupMembers`' own hash stayed stable, because that
  method does sort its copy. Since `internal/core` compares `GroupsMembersResult` hashes to decide
  whether membership needs reconciling, an upstream reordering caused a spurious **full membership
  sync**. Two sources present members in an unstable order: the Google Directory API guarantees no
  member ordering, and `internal/scim`'s membership inversion appends members in goroutine completion
  order.

* **`State.SetHashCode` sorted nothing at all.** It rebuilt each `*Result` through a builder and then
  gob-encoded the result; the builder's own sorting only ever applied to its private copy, so it never
  reached the State hash bytes. Two runs over identical data could produce different
  `State.HashCode` values. Nothing reads that field — `internal/core` compares only the three
  container hashes — so this had no runtime effect, but it made the state file's top-level `hashCode`
  useless as an external change indicator.

Both are fixed by giving the hash input a canonical ordering at every level. The five orderings now
live in one place (`internal/model/sort.go`) and are called by every `SetHashCode`, so they cannot
drift apart again.

Care was taken that computing a hash never reorders the caller's live data: copying a `GroupMembers`
struct shares its `Resources` backing array, so each entry gets its own copied member slice before
sorting. A test pins this.

Golden hashes: `groupsMembers` and `state` updated deliberately; `groups`, `users` and every
individual resource hash unchanged.

#### 🧷 Also fixed

* **`idpscimcli aws users list --filter` never worked.** The flag was registered on the `aws users`
  grouping command, which has no run function, so Cobra advertised it under
  `idpscimcli aws users --help` where nothing consumed it and rejected it as
  `unknown flag: --filter` where it was actually needed. `aws groups list` had it right. Moved to the
  `list` subcommand, with a test asserting both leaf commands accept it and neither grouping command
  advertises it.

* **`.gitignore` was hiding the `cmd/` source trees.** The entries `idpscim` and `idpscimcli` were
  intended for stray binaries built into the repository root, but a gitignore pattern without a slash
  matches at *any* depth — so `cmd/idpscim/` and `cmd/idpscimcli/` were both ignored. Existing tracked
  files were unaffected, which is why nobody noticed, but any **new** file added under either
  directory was invisible to `git status` and silently omitted from commits, and every
  `.gitignore`-aware tool (ripgrep, editors, Docker build contexts) skipped both trees entirely. Both
  patterns are now anchored as `/idpscim` and `/idpscimcli`, verified to still ignore root binaries
  while making `cmd/` visible again.

* **Corrected a wrong note about the `unit` build tag.** An earlier commit in this branch claimed
  `-tags=unit` selected nothing. It does: `cmd/idpscimcli/cmd/*_test.go` carry `//go:build unit`, so a
  bare `go test ./...` reports "no test files" for that package while `make test` runs it. The
  Makefile comment now says so. (The original mistake came from a `.gitignore`-aware grep that could
  not see into `cmd/` — the same root cause as the entry above.)

#### 🔜 Known follow-up

`golang.org/x/oauth2/google.CredentialsFromJSONWithParams` is deprecated for a security reason — it
does not validate the credential configuration, and here the service-account JSON arrives from
Secrets Manager unvalidated. It carries a documented `TODO` and is deliberately deferred to its own
change: it is the Lambda's authentication path and needs separate tests plus a manual run against a
real Google Workspace tenant.

### Go 1.27.1 and httpx v0.0.5 (`v0.46.0`)

The module now declares `go 1.27.1` (from 1.26.5) and depends on `github.com/slashdevops/httpx` v0.0.5, the release in which httpx itself moved from Go 1.22 to 1.27. `go fix` applied its 1.27 rewrite in one test file; no runtime behaviour change. `google.golang.org/grpc` (indirect) moved to v1.84.0, which clears [GO-2026-6348](https://pkg.go.dev/vuln/GO-2026-6348) — `govulncheck` was failing CI on `main` for it. Building from source now requires Go 1.27 or later.

## Earlier releases (up to v0.45.1)

### Template housekeeping: remove dead/misleading IAM grants and standardize on `${AWS::Partition}`

Cleans up the Lambda execution role, the KMS key policy, and a few hardcoded partition strings in `template.yaml`. No runtime behavior change — every removal is a permission or grant that was never reached or never matched at runtime.

**Lambda role (`CustomLambdaPolicy`):**

* **Removed `s3:ListBucket` statement** (`S3ListBucketPolicy`). The runtime code only calls `s3:GetObject` and `s3:PutObject` on the single state object ([`internal/repository/s3.go`](../internal/repository/s3.go)) — `ListBucket` / `ListObjectsV2` / `HeadObject` are never issued, so the statement and its `s3:prefix` condition were unreachable.
* **Removed `kms:GenerateDataKeyPair` statement** (`KMSGetDataPolicy`). `GenerateDataKeyPair` is an asymmetric-key API; the state-bucket CMK is the default symmetric KMS key, so this action could never be called against it. The remaining symmetric action `kms:GenerateDataKey` (needed by S3 for SSE-KMS with bucket keys) is already granted by the renamed `KMSStateObjectPolicy` statement.
* **Removed `secretsmanager:GetResourcePolicy` action.** The code only calls `GetSecretValue` ([`pkg/aws/secretsmanager.go`](../pkg/aws/secretsmanager.go)). `GetResourcePolicy` reads the secret's resource-policy JSON — nothing in this Lambda needs it. Renamed the surviving statement to `SecretsManagerGetSecretValuePolicy` (the old name `SSMGetParameterPolicy` was a copy-paste from a different service).

**KMS key policy:**

* **Removed `AllowAWSLambdaToRetrieveKMSKey` statement.** Its principal was `Service: lambda.amazonaws.com`, but at runtime KMS sees the Lambda's **assumed-role** ARN (not the Lambda service) when S3 forwards the `kms:Decrypt` / `kms:GenerateDataKey` calls. The statement therefore granted nothing at runtime — the real grant comes from `AllowIAMThisAccount` (the standard "delegate to IAM" pattern), combined with the role's identity-based policy. Removing the dead statement makes the grant model unambiguous.

**Partition portability:**

* Replaced four hardcoded `arn:aws:…` ARNs with `arn:${AWS::Partition}:…`:
  * `KMSKey` key-policy principal (`AllowIAMThisAccount`)
  * `Bucket` `BucketEncryption.KMSMasterKeyID`
  * `BucketPolicy` `AllowAWSLambdaFunction` principal
* The rest of the template already used `${AWS::Partition}`; these were the last holdouts. The template is now deployable in non-commercial AWS partitions (GovCloud, China) without manual edits.

### CI fix: cosign now signs the published container manifest by tag (closes the v0.45.0 signing failure)

Fixes the `Cosign sign published container manifest (keyless / Sigstore)` step of the release workflow, which failed with **`MANIFEST_UNKNOWN: manifest unknown`** on every release attempt after the multi-arch build was restored (see ["CI fix: restore multi-arch container builds"](#ci-fix-restore-multi-arch-container-builds-in-the-release-workflow)).

**Root cause.** The step resolved the digest to sign by piping `podman manifest inspect` into `jq -r '.digest // .manifests[0].digest'`. Two compounding problems:

1. **A manifest list's own JSON has no top-level `.digest`** (its digest is computed by hashing the JSON, not stored inside it). So the `//` fallback always wins and returns `.manifests[0].digest` — the digest of the **first per-arch image** (arm64), not the manifest list.
2. **Podman re-serializes manifests when pushing** (media-type conversion between Docker `vnd.docker.distribution.manifest.v2+json` and OCI `vnd.oci.image.manifest.v1+json`). The locally computed digest therefore does not match what GHCR stores, so cosign's lookup of `ghcr.io/…@sha256:<local-digest>` returns 404.

Result: cosign was asked to sign a digest that exists nowhere on the registry.

**Fix.** Sign by tag (`cosign sign --recursive ghcr.io/…:TAG`). Cosign internally HEAD-resolves the tag to its authoritative on-registry digest and signs that digest — the signature is still stored *by digest*, so the resulting artifact is identical to what the previous (broken) code intended to produce. The classic "signing-by-tag races with concurrent pushes" caveat does not apply here: this job exclusively owns the `v<x.y.z>` and `latest` tags and has just pushed them sequentially in the previous step.

No code or release-artifact changes.

### CI fix: restore multi-arch container builds in the release workflow

Fixes the `Publish Container Images` job (failing since v0.44.1, surfaced again on the v0.45.0 release as ["Could not resolve digest for ghcr.io/slashdevops/idp-scim-sync:v0.45.0"](https://github.com/slashdevops/idp-scim-sync/actions/runs/26356807875/job/77585211704)).

**Root cause.** When the workflow was migrated from Docker to Podman in `ab22744`, the `docker/setup-qemu-action` step was removed on the assumption that pre-built binaries no longer required cross-compilation. They don't — but every `RUN` line in `Containerfile` (notably `apk add ca-certificates`) still has to execute under the target architecture. On the `amd64` runner, building the `arm64` variant therefore needs QEMU user-mode emulation registered with `binfmt_misc`. Without it, `podman build --platform linux/arm64` died with `exec /bin/sh: Exec format error`, the `arm64` image was never created, `podman manifest add` then failed, no manifest was pushed, and `cosign sign` finally failed with "Could not resolve digest". The two upstream `make` failures were not surfaced as red steps because `make ... | tee $GITHUB_STEP_SUMMARY` runs under bash without `pipefail`, so `tee`'s exit 0 masked the make exit 1.

**Changes in `.github/workflows/container-image.yml`:**

* Install `qemu-user-static` and `binfmt-support` alongside `podman` so the kernel can run arm64 binaries during the build.
* Set `defaults.run.shell: bash -eo pipefail {0}` at the job level so future `cmd | tee` failures fail the step instead of being silently swallowed.

No code changes; release artifacts and signing flow are unchanged.

### SCIM members sync — major security & performance improvement (closes [#520](https://github.com/slashdevops/idp-scim-sync/issues/520))

> [!IMPORTANT]
> This release replaces the brute-force algorithm that reconstructed group memberships on the AWS IAM Identity Center side. The change is **internal-only** (no CLI/config change) but materially improves both the **security posture** and the **runtime cost** of every sync.

#### Security improvements

* **Drastically smaller attack & failure surface per sync.** The number of authenticated SCIM requests issued per sync drops by ~2 orders of magnitude (see *Performance* below). Each request is a credential-bearing call to AWS IAM Identity Center — fewer requests means fewer opportunities for a credential leak, log capture, in-flight tampering, or partial-failure half-state to be observed.
* **Shorter sync window = smaller inconsistency window.** Previously, a sync of a few hundred users could run for many minutes while ~100k requests trickled out behind a hand-rolled 10–150 ms random sleep. During that window, group membership in AWS could be partially reconciled — an externally-observable inconsistent state. The new path completes in a fraction of the time, shrinking that window proportionally.
* **No more time-based throttling band-aid.** The previous `time.Sleep(rand.Intn(...))` jitter existed solely to avoid tripping AWS SCIM throttles under the brute-force call volume. It has been removed: the new call profile is light enough that artificial gapping is no longer required. This eliminates a source of non-determinism in the sync path and removes timing-dependent behavior from a security-sensitive code path.
* **Deterministic pagination.** Cursor-based pagination (`?cursor` + `nextCursor`) walks the full result set deterministically, so memberships can no longer be silently truncated by hitting an undocumented page cap mid-sync.

#### Performance improvements

* **Before:** `internal/scim.GetGroupsMembersBruteForce` issued one `ListGroups` call for *every* (group, user) combination — `O(N_groups × N_users)` requests per sync, throttled by a 10–150 ms random sleep and capped at concurrency 5. For an org with 200 groups and 500 users this is **~100,000 calls per sync run**.
* **Now:** `internal/scim.GetGroupsMembers(ctx, groups, users)` issues one cursor-paginated `?cursor&filter=members.value eq "<user-id>"` request per user (plus one extra request per additional page of memberships, when a single user belongs to more than 100 groups). The result is then inverted into the group → members map the rest of the pipeline expects. For the same 200-group / 500-user org this is **~500 calls per sync — roughly two orders of magnitude fewer requests**.
* **Lower Lambda execution time and cost.** Fewer requests + no random sleeps directly reduces billable Lambda duration on every scheduled invocation.

This is enabled by two AWS IAM Identity Center SCIM features documented at <https://docs.aws.amazon.com/singlesignon/latest/developerguide/listgroups.html>:

* The `members.value eq "<user-id>"` filter, which returns every group containing a given user.
* Cursor-based pagination (`?cursor` + `nextCursor`), which lifts the historical 50-result page cap to 100 results per page and supports walking the full result set deterministically.

**API changes (internal-only — no user-facing CLI/config change):**

* `pkg/aws.SCIMService` gained `ListGroupsWithCursor(ctx, filter, cursor) (*ListGroupsResponse, error)`. `ListGroups` is unchanged and remains the non-paginated single-page call.
* `pkg/aws.ListResponse` gained a `NextCursor string` field.
* `internal/core.SCIMService.GetGroupsMembers` now takes `(ctx, *model.GroupsResult, *model.UsersResult)`. The previous `GetGroupsMembers(ctx, gr)` and `GetGroupsMembersBruteForce(ctx, gr, ur)` methods, plus their AWS-side brute-force scaffolding, have been removed entirely — there is no compatibility shim.
* Memberships pointing at AWS-side groups that are *not* part of the in-scope `gr` (for example AWS-managed groups created outside the sync) are silently ignored, matching prior behavior.

**Tests:** the concurrency cap is now exercised under `testing/synctest` (graduated to the standard library in Go 1.26 — see <https://go.dev/blog/testing-time>) so the test asserts the true peak in-flight count using virtual time, instead of waiting on a wall-clock sleep race.

### IAM least-privilege hardening for the state-file Lambda role

Tightens the Lambda execution role in `template.yaml` so it can only touch the single state object via the single intended path. No behavior change for normal operation; the role is now strictly scoped.

**S3 statement (split in two):**

* `S3ObjectPolicy` — `s3:GetObject*` / `s3:PutObject*` are now scoped to the exact state object (`arn:${Partition}:s3:::<bucket>/<BucketKey>`) instead of `<bucket>/*`.
* `S3ListBucketPolicy` — `s3:ListBucket` stays on the bucket ARN (required by S3) but is now gated by a `s3:prefix` condition matching `BucketKey`.

**KMS statements (`KMSGetDataPolicy` and `KMSDecryptPolicy`):**

Both now carry the AWS-recommended SSE-KMS scoping conditions:

* `kms:ViaService = s3.<region>.amazonaws.com` — the CMK can only be used through requests S3 forwards on the role's behalf, not via direct `kms:Decrypt` / `kms:Encrypt` calls.
* `kms:EncryptionContext:aws:s3:arn = arn:${Partition}:s3:::<bucket>` — the KMS grant only applies when S3 passes that exact **bucket** ARN as encryption context. The bucket ARN (not the object ARN) is the correct value here because the state bucket has `BucketKeyEnabled: true`: S3 generates a short-lived bucket-level data key once and derives per-object keys locally from it, so the encryption context S3 forwards to KMS is the bucket ARN. The role can still only reach the single state object through the `S3ObjectPolicy` ARN scoping. See [AWS docs — S3 Bucket Keys](https://docs.aws.amazon.com/AmazonS3/latest/userguide/bucket-key.html).

These are belt-and-braces additions on top of the existing bucket policy, public-access block, `aws:SecureTransport` deny, and SSE-KMS-with-bucket-key configuration.

References: [AWS docs — kms:ViaService](https://docs.aws.amazon.com/kms/latest/developerguide/policy-conditions.html#conditions-kms-via-service), [AWS docs — SSE-KMS encryption context](https://docs.aws.amazon.com/AmazonS3/latest/userguide/specifying-kms-encryption.html), [AWS docs — S3 Bucket Keys](https://docs.aws.amazon.com/AmazonS3/latest/userguide/bucket-key.html).

### OpenSSF Scorecard Hardening (Phase 4) — Fuzzing

Closes the **Fuzzing** Scorecard check by adding native Go fuzz targets and a CI workflow that exercises them.

**Targets added:**

* `internal/repository.FuzzDiskRepositoryGetState` — fuzzes JSON state-file loading, the primary untrusted-input surface in the project (state files can be persisted to disk or S3 and re-read).
* `internal/model.FuzzGroupsResultUnmarshalBinary` — fuzzes gob deserialization, which loops `Items` times calling `dec.Decode`. An attacker who controls the encoded blob can request an enormous number of items; the fuzzer ensures this fails safely rather than panicking or hanging.

**Tooling:**

* New `make fuzz` target enumerates every `Fuzz*` function via `go test -list` and runs each one for `FUZZ_TIME` (default `60s`, override per-invocation).
* New `.github/workflows/fuzz.yml`:
  * Runs every PR with a **60s budget per target** (fast enough to not block merges).
  * Runs weekly on Wednesdays at 06:00 UTC with a **10-minute budget per target** to actually find bugs.
  * `workflow_dispatch` lets a maintainer pick any duration on demand.

When a fuzz target finds a crashing input, Go saves it under `testdata/fuzz/<FuzzName>/<hash>`. Commit those files: they become permanent regression tests that run as part of `go test ./...`.

### OpenSSF Scorecard Hardening (Phase 3) — Signed releases + SLSA provenance

Closes the **Signed-Releases** Scorecard check (0/10 → 10/10) by adopting two complementary supply-chain primitives:

* **SLSA Level 3 provenance for binary release zips.** A new `provenance` job in `.github/workflows/release.yml` calls the official `slsa-framework/slsa-github-generator/.github/workflows/generator_generic_slsa3.yml@v2.1.0` reusable workflow. It binds every release zip's `sha256` to a Sigstore-signed in-toto attestation (`multiple.intoto.jsonl`) and uploads it to the GitHub release. Anyone can verify the link between artifact ↔ source ↔ build with [`slsa-verifier`](https://github.com/slsa-framework/slsa-verifier).
* **Cosign keyless signing for container images.** After `podman manifest push`, `.github/workflows/container-image.yml` resolves the multi-arch manifest to its content digest and signs by digest with `cosign sign --recursive` (keyless via Sigstore Fulcio + Rekor). Both the tagged image and `latest` are signed.

Also added a `Verifying release artifacts` section to `SECURITY.md` with copy-pasteable verification commands. Fixed a stale `codeql-analysis.yml` reference in the same file.

> [!NOTE]
> The `slsa-github-generator` reusable workflow is intentionally pinned by tag (not by SHA). The SLSA verifier validates the workflow ref against its own allow-list of signed releases — SHA-pinning would break verification. This is the only documented exception to the project's SHA-pinning rule.

### OpenSSF Scorecard Hardening (Phase 2) — Vulnerability remediation

Closed the **Vulnerabilities** Scorecard check (0/10 → 10/10). The previous baseline reported 19 known vulnerabilities, all tracing to two indirect dependencies:

* `golang.org/x/crypto` v0.51.0 → v0.52.0 (closes 12 advisories)
* `golang.org/x/net` v0.54.0 → v0.55.0 (closes 7 advisories, including `GO-2026-5026` — the only one actually reachable from project code via `idna.ToASCII` in `pkg/aws/scim.go`)

Also added a **`govulncheck` step to the `Build` workflow** so future regressions block CI before merge. The step uses `golang/govulncheck-action@v1.0.4` (SHA-pinned).

### OpenSSF Scorecard Hardening (Phase 1)

Started hardening the project against the [OpenSSF Scorecard](https://github.com/ossf/scorecard) checks. This first phase targets the `Token-Permissions` and `Pinned-Dependencies` checks and adds continuous Scorecard analysis to CI. No behavior change — CI security posture only.

**What changed:**

* **Workflow tokens scoped to minimum.** All `.github/workflows/*.yml` now declare `permissions: contents: read` at the top level. Elevated permissions (`packages: write`, `id-token: write`, `contents: write`) are granted only to the specific jobs that need them — release publishing, container image push, AWS SAM OIDC auth.
* **Every GitHub Action pinned by full commit SHA**, with the human-readable tag preserved as a trailing comment. Covers `actions/checkout`, `actions/setup-go`, `actions/upload-artifact`, `actions/download-artifact`, `actions/setup-python`, `codecov/codecov-action`, `softprops/action-gh-release`, `github/codeql-action/*`, `aws-actions/setup-sam`, and `aws-actions/configure-aws-credentials`.
* **Container base image pinned by digest.** `Containerfile` now uses `alpine:3.21@sha256:…` instead of the floating `alpine` tag.
* **Dependabot now watches GitHub Actions and Docker** in addition to Go modules, so the SHA pins above stay current.
* **New `OpenSSF Scorecard` workflow** runs on push to `main` and weekly, publishing SARIF results to GitHub code scanning.
* **Dropped unused `security-events: write` permission** from the build workflow.

### Documentation Refresh

Refreshed the project documentation to align it with the current Go, AWS SAM, and AWS Serverless Application Repository workflows.

This update expands the README documentation map, clarifies how to deploy and update the serverless application, documents the two binaries built from `cmd/`, and modernizes the remaining docs in the `docs/` folder so they are linked and project-valid.

## v0.40.1

### Improved HTTP Retry Library

Replaced the `httpretrier` library with [httpx](https://github.com/slashdevops/httpx), a zero-dependency HTTP client with built-in retry support.

**Why:** The previous library did not properly handle HTTP `429 Too Many Requests` responses, which caused issues with AWS SSO SCIM API throttling under high load.

**What changed:**

* The `httpx` library automatically retries on `429` and `5xx` responses with configurable backoff strategies.
* AWS SCIM API calls now use **jitter backoff** instead of simple exponential backoff, reducing the chance of thundering herd effects during rate limiting.
* Google Workspace API calls use **exponential backoff** for reliable retries.
* The `httpx` library has zero external dependencies and integrates with Go's `slog` logging.

### AWS SCIM Client Improvements (`pkg/aws`)

Several code quality improvements and bug fixes in the AWS SCIM client:

* **Bug fix:** `CreateOrGetUser` used `reflect.DeepEqual` to compare a `*CreateUserRequest` with a `*GetUserResponse` — different types, so the comparison always returned `false`, causing unnecessary PUT updates on every 409 conflict. Replaced with a typed `usersEqual` function that compares only sync-relevant attributes.
* **Removed `pkg/errors` dependency:** Replaced with stdlib `errors` and `fmt` packages. Sentinel errors now use `errors.New` instead of `errors.Errorf`.
* **Go 1.26 `errors.AsType`:** Migrated all `errors.As` calls to the generic `errors.AsType[T]` for compile-time type safety and better performance.
* **Fixed `String()` methods:** `User.String()` and `Group.String()` no longer call `os.Exit(1)` on marshal failure. They return a safe fallback string instead.
* **Eliminated double JSON decode:** `GetUserByUserName` and `GetGroupByDisplayName` no longer marshal a resource to JSON and re-parse it. They use direct type conversion instead.
* **Fixed decode error fallback:** `CreateGroup` and `CreateOrGetGroup` no longer attempt to read an already-consumed response body on decode failure.
* **Removed redundant context set:** `do()` no longer calls `req.WithContext(ctx)` since the request is already created with `http.NewRequestWithContext`.
* **Simplified type conversions:** `CreateOrGetUser` and `CreateOrGetGroup` use type conversions instead of manual field-by-field struct copies.

### Go 1.26 Modernization

Applied Go 1.26 best practices across the codebase:

* **Removed `github.com/pkg/errors` dependency:** Replaced all `errors.Wrap` and `errors.Errorf` with stdlib `fmt.Errorf` (with `%w`) and `errors.New` in `internal/setup`, `internal/repository`, `pkg/aws`, and `cmd/idpscim`.
* **`errors.AsType[T]`:** Migrated `errors.As` calls to the generic `errors.AsType[T]` in `internal/core/sync.go` for type safety and performance.
* **Fixed `os.Exit` in `Hash()`:** `internal/model.Hash()` no longer calls `os.Exit(1)` on nil input or encoding failure. It panics instead (appropriate for programming errors, recoverable, produces stack trace).

### CLI Modernization (`idpscimcli`)

Improved the `idpscimcli` command-line tool for code quality and testability:

* **Fixed logger initialization bug:** Log handler options were applied after the handler was created, so log level and format from config had no effect. Fixed by configuring options before creating the handler.
* **Testable error handling:** `getGWSDirectoryService` now returns errors instead of calling `os.Exit(1)`, allowing proper error propagation and unit testing.
* **`show()` error handling:** The output function now returns errors instead of silently discarding marshal failures.
* **Reduced code duplication:** Extracted `newSCIMHTTPClient()`, `newGWSHTTPClient()`, and `newAWSSCIMService()` helpers, eliminating 6 duplicated builder blocks.
* **Added unit tests:** New tests for `show()` covering JSON, YAML, default format, marshal errors, and empty structs.
* **Fixed typos:** "usrs" → "users", "Servive" → "Service" in command help text.

## v0.44.0

### Configurable User Fields

You can now choose which optional user attributes are synced from Google Workspace to AWS SSO SCIM using the new `sync_user_fields` configuration option.

For example, sync only phone numbers and enterprise data while excluding addresses, locale, or timezone. When not configured, all fields are synced as before (fully backward compatible).

**Available fields:** `phoneNumbers`, `addresses`, `title`, `preferredLanguage`, `locale`, `timezone`, `nickName`, `profileURL`, `userType`, `enterpriseData`.

See [Configurable User Fields](../README.md#configurable-user-fields) for configuration examples and behavior notes.

### Bug Fix: Unnecessary member re-syncs

Fixed a bug where group members were re-synced on every Lambda execution even when nothing changed in Google Workspace.

**Root cause:** `MergeGroupsMembersResult` was not consolidating entries for the same group when merging "created" and "equal" member sets. This produced duplicate group entries in the state file, causing the groups-members hash to never match the IDP data on subsequent syncs.

**Impact:** After upgrading, the first sync will reconcile the state file automatically. Subsequent syncs will correctly skip member reconciliation when no changes are detected.

### Performance Improvements

* **Concurrent user fetching:** `GetUsersByGroupsMembers` now fetches user details from the Google Workspace API concurrently (up to 10 parallel requests) instead of sequentially. For deployments with 100+ users, this reduces the user retrieval phase from minutes to seconds.

* **Optimized member comparison:** Removed a redundant O(m) inner loop in `membersDataSets` that iterated over the entire SCIM member set to find an email already confirmed by a direct map lookup. Benchmarks show ~16-19% improvement for large groups.

* **Goroutine leak safety:** Concurrent operations are verified with `synctest.Test` (Go 1.26) to ensure no goroutine leaks in both success and error paths.
