// Package e2e holds end-to-end tests that build and run the real idpscim and
// idpscimcli binaries against local fakes of AWS Secrets Manager, the Google
// OAuth token endpoint, the AWS SCIM API and the AWS Lambda Runtime API.
//
// The package has no production code. Its tests pin properties that only hold
// for the whole program, such as "no credential is ever written to any output",
// which unit tests of individual packages cannot prove. They build binaries, so
// they are skipped under `go test -short`.
package e2e
